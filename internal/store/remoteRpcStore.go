package store

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"time"

	"github.com/404minds/avl-receiver/internal/types"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// saveTimeout bounds one InsertAVL call; saveRetryWaits are the pauses before each attempt.
const saveTimeout = 10 * time.Second

var saveRetryWaits = []time.Duration{0, 500 * time.Millisecond, time.Second}

// A record the consumer keeps answering "retry later" blocks its device for good if it never succeeds: the device
// resends the unacknowledged packet and sends nothing newer. It is dropped once poisonAfter Saves have failed over at
// least poisonWait, longer than a routine outage. Other records being stored is no evidence that this one is the
// problem: the consumer answers OK without its database for some (no GPS fix, alarms). A dropped record stays marked,
// so the next resend of its packet skips it instead of starting over.
const (
	poisonAfter = 3
	poisonWait  = time.Hour
)

// storedFor: how long a stored record is remembered, so a packet the device resends because our ACK came too late
// skips what the last attempt stored and gets further each time, instead of storing it all again forever.
const storedFor = 10 * time.Minute

var (
	// ponytail: entries of dropped records live as long as the process (one per poison record); prune if that grows
	failing   sync.Map // recordKey → *failure
	stored    sync.Map // recordKey → unix nanos it was stored
	lastSweep atomic.Int64
	// ponytail: one mutex per IMEI that ever sent, for the life of the process (bounded by the fleet)
	deviceLocks sync.Map // imei → *sync.Mutex
)

type failure struct {
	since   int64 // unix nanos of the first failed Save
	saves   atomic.Int32
	dropped atomic.Bool
}

// recordKey identifies a record by its content: devices send different records with the same timestamp (22 pairs in
// one day of cheetah data), and only a resend is the same record. A record that cannot be marshalled cannot be sent
// either (the consumer call fails and drops it), so those sharing the empty key changes nothing.
func recordKey(d *types.DeviceStatus) string {
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(d)
	sum := sha256.Sum256(b)
	return string(sum[:])
}

func remember(key string) {
	now := time.Now().UnixNano()
	stored.Store(key, now)
	if last := lastSweep.Load(); now-last > int64(storedFor) && lastSweep.CompareAndSwap(last, now) {
		stored.Range(func(k, v any) bool {
			if now-v.(int64) > int64(storedFor) {
				stored.Delete(k)
			}
			return true
		})
	}
}

type RemoteRpcStore struct {
	ProcessChan       chan *types.DeviceStatus // TODO: change to a more specific type
	ResponseChan      chan *types.DeviceResponse
	CloseChan         chan bool
	CloseResponseChan chan bool
	RemoteStoreClient CustomAvlDataStoreClient
	DeviceIdentifier  string
}

func (s *RemoteRpcStore) GetProcessChan() chan *types.DeviceStatus {
	return s.ProcessChan
}

func (s *RemoteRpcStore) GetResponseChan() chan *types.DeviceResponse {
	return s.ResponseChan
}

func (s *RemoteRpcStore) GetCloseChan() chan bool {
	return s.CloseChan
}

func (s *RemoteRpcStore) GetCloseResponseChan() chan bool {
	return s.CloseResponseChan
}

func (s *RemoteRpcStore) Process(ctx context.Context) {
	for {
		select {
		case deviceStatus := <-s.ProcessChan:
			s.save(deviceStatus)
		case <-s.CloseChan:
			logger.Sugar().Info("async remote rpc store shutting down for device")
			s.drain()
			return
		case <-ctx.Done():
			logger.Sugar().Info("context canceled, shutting down process goroutine")
			s.drain()
			return

		}
	}
}

// Save retries what can succeed on retry (consumer restarting, database briefly down) and returns that error once
// the attempts are spent. A record the consumer rejects for good (unknown vehicle, bad data) is logged and dropped:
// left unacknowledged, the device would resend it forever and send nothing newer.
func (s *RemoteRpcStore) Save(ctx context.Context, deviceStatus *types.DeviceStatus) error {
	logger.Sugar().Infoln(deviceStatus.String())
	// One save per device at a time. A device whose ACK timeout is shorter than our packet deadline resends from a
	// new connection while the old one is still storing the packet; without this both send the same record, and on a
	// slow consumer the copies queue behind each other until none answers in time and the packet is never ACKed
	// (real-data replay, geocoding down). Waiting here, the second finds the record stored and skips it.
	m, _ := deviceLocks.LoadOrStore(deviceStatus.Imei, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	defer m.(*sync.Mutex).Unlock()
	key := recordKey(deviceStatus)
	if _, ok := stored.Load(key); ok {
		return nil // stored by an earlier send of its packet
	}
	if v, ok := failing.Load(key); ok && v.(*failure).dropped.Load() {
		return nil // dropped on an earlier resend of its packet
	}
	err := s.saveWithRetry(ctx, deviceStatus)
	if err == nil {
		failing.Delete(key)
		remember(key)
		return nil
	}
	if ctx.Err() != nil {
		return err // the caller gave up (packet deadline), the consumer did not refuse it: not a strike
	}
	v, _ := failing.LoadOrStore(key, &failure{since: time.Now().UnixNano()})
	f := v.(*failure)
	if f.saves.Add(1) >= poisonAfter && time.Since(time.Unix(0, f.since)) >= poisonWait {
		f.dropped.Store(true)
		logger.Error("record keeps failing, dropped", zap.String("imei", deviceStatus.Imei), zap.Error(err))
		return nil
	}
	return err
}

func (s *RemoteRpcStore) saveWithRetry(ctx context.Context, deviceStatus *types.DeviceStatus) error {
	var err error
	for _, wait := range saveRetryWaits {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		callCtx, cancel := context.WithTimeout(ctx, saveTimeout)
		// WaitForReady: right after a consumer restart the connection is still reconnecting; wait for it (within
		// the timeout) instead of failing at once
		_, err = s.RemoteStoreClient.SaveDeviceStatus(callCtx, deviceStatus, grpc.WaitForReady(true))
		cancel()
		if ctx.Err() != nil {
			return ctx.Err() // the caller gave up: not stored, whatever the call said
		}
		switch status.Code(err) {
		case codes.OK:
			return nil
		case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted:
			logger.Warn("save failed, retrying", zap.String("imei", deviceStatus.Imei), zap.Error(err))
		default:
			logger.Error("record rejected by the store, dropped", zap.String("imei", deviceStatus.Imei), zap.Error(err))
			return nil
		}
	}
	return err
}

// save is the async path of protocols that acknowledge before storing, unchanged: no deadline and no retry, which
// against a slow consumer (findnsecure's) would resend records it is still processing and duplicate their events.
// Keep it without a deadline: vialoop's consumer skips a call whose deadline ran out while it queued, as one the
// device will resend — true for Save, but these records are already acknowledged and would be lost.
func (s *RemoteRpcStore) save(deviceStatus *types.DeviceStatus) {
	logger.Sugar().Infoln(deviceStatus.String())
	_, err := s.RemoteStoreClient.SaveDeviceStatus(context.Background(), deviceStatus)
	if err != nil {
		logger.Error("failed to save device status", zap.String("imei", deviceStatus.Imei), zap.Error(err))
	}
}

// drain flushes records the connection produced just before it closed.
func (s *RemoteRpcStore) drain() {
	for {
		select {
		case deviceStatus := <-s.ProcessChan:
			s.save(deviceStatus)
		default:
			return
		}
	}
}

func (s *RemoteRpcStore) Response(ctx context.Context) {
	for {
		select {
		case deviceResponse := <-s.ResponseChan:
			logger.Sugar().Info(deviceResponse.String())

			_, err := s.RemoteStoreClient.SaveDeviceResponse(ctx, deviceResponse)
			if err != nil {
				logger.Error("failed to save device status", zap.String("imei", deviceResponse.Imei), zap.Error(err))
			}

		case <-s.CloseResponseChan:
			logger.Sugar().Info("async remote rpc store shutting down for device")
			return
		case <-ctx.Done():
			logger.Sugar().Info("context canceled, shutting down response goroutine")
			return

		}

	}
}
