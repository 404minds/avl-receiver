package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/404minds/avl-receiver/internal/types"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// scriptedConn answers InsertAVL with the next scripted code.
type scriptedConn struct {
	codes []codes.Code
	calls int
}

func (c *scriptedConn) Invoke(_ context.Context, _ string, _, _ any, _ ...grpc.CallOption) error {
	code := c.codes[min(c.calls, len(c.codes)-1)]
	c.calls++
	return status.Error(code, code.String())
}

func (c *scriptedConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	panic("unused")
}

func noRetryWaits(t *testing.T) {
	old := saveRetryWaits
	saveRetryWaits = []time.Duration{0, 0, 0}
	t.Cleanup(func() { saveRetryWaits = old })
}

// freshValve gives a test no retry pauses, an empty poison valve and no remembered records (that state is global).
func freshValve(t *testing.T) {
	noRetryWaits(t)
	failing.Range(func(k, _ any) bool { failing.Delete(k); return true })
	stored.Range(func(k, _ any) bool { stored.Delete(k); return true })
}

func TestRemoteRpcStore_Save(t *testing.T) {
	freshValve(t)
	for _, tc := range []struct {
		name    string
		script  []codes.Code
		calls   int
		wantErr bool
	}{
		{"stored", []codes.Code{codes.OK}, 1, false},
		{"consumer restarting, then stored", []codes.Code{codes.Unavailable, codes.Unavailable, codes.OK}, 3, false},
		{"still down: not stored, so not acknowledged", []codes.Code{codes.Unavailable}, 3, true},
		{"slow, then stored", []codes.Code{codes.DeadlineExceeded, codes.OK}, 2, false},
		{"unknown vehicle: dropped, not retried", []codes.Code{codes.NotFound}, 1, false},
		{"bug in the consumer: dropped, not retried", []codes.Code{codes.Internal}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &scriptedConn{codes: tc.script}
			s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(conn, "/data.StreamService")}
			err := s.Save(context.Background(), &types.DeviceStatus{Imei: tc.name})
			assert.Equal(t, tc.wantErr, err != nil, "err: %v", err)
			assert.Equal(t, tc.calls, conn.calls)
		})
	}
}

func record(imei string, sec int64) *types.DeviceStatus {
	return &types.DeviceStatus{Imei: imei, Timestamp: timestamppb.New(time.Unix(sec, 0))}
}

// A record that keeps failing for poisonWait is dropped, so its device is not stuck resending it forever; before that
// it is kept, even while the consumer stores other records (a database outage answers OK for records that skip the
// database). Once dropped it is skipped on every later resend of its packet.
func TestRemoteRpcStore_PoisonRecordDropped(t *testing.T) {
	freshValve(t)
	downConn := &scriptedConn{codes: []codes.Code{codes.Unavailable}}
	down := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(downConn, "/s")}
	up := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(&scriptedConn{codes: []codes.Code{codes.OK}}, "/s")}
	poison := record("poison-imei", 1)

	for i := 0; i < poisonAfter+2; i++ {
		assert.Error(t, down.Save(context.Background(), poison), "save %d: keep it", i+1)
	}
	v, _ := failing.Load(recordKey(poison))
	v.(*failure).since = time.Now().Add(-poisonWait + time.Minute).UnixNano() // failing for just under poisonWait
	assert.NoError(t, up.Save(context.Background(), record("other-imei", 2)))
	assert.Error(t, down.Save(context.Background(), poison), "others are stored, but not failing for poisonWait yet: keep it")

	v.(*failure).since = time.Now().Add(-poisonWait).UnixNano() // it has been failing for poisonWait
	assert.NoError(t, down.Save(context.Background(), poison), "failing for poisonWait: drop it")
	calls := downConn.calls
	assert.NoError(t, down.Save(context.Background(), poison), "resent packet: the dropped record is skipped")
	assert.Equal(t, calls, downConn.calls, "skipped without calling the consumer")
	assert.Error(t, down.Save(context.Background(), record("poison-imei", 4)), "the next record starts its own count")
}

// cancelingConn: the caller gives up while the call is in flight.
type cancelingConn struct {
	scriptedConn
	cancel func()
}

func (c *cancelingConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error {
	c.cancel()
	return status.Error(codes.Canceled, "context canceled")
}

// A Save whose caller gave up mid-call (the packet deadline) is not stored: "canceled" is not a rejection to drop.
func TestRemoteRpcStore_CallerGaveUpIsNotStored(t *testing.T) {
	freshValve(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(&cancelingConn{cancel: cancel}, "/s")}
	assert.ErrorIs(t, s.Save(ctx, record("cancel-imei", 1)), context.Canceled)
}

// Saves cut short by the packet deadline are not strikes: the consumer never refused the record.
func TestRemoteRpcStore_DeadlineIsNotAStrike(t *testing.T) {
	freshValve(t)
	down := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(&scriptedConn{codes: []codes.Code{codes.Unavailable}}, "/s")}
	slow := record("slow-imei", 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < poisonAfter+2; i++ {
		assert.Error(t, down.Save(ctx, slow), "deadline %d: not stored", i+1)
	}
	_, counted := failing.Load(recordKey(slow))
	assert.False(t, counted, "no strikes recorded")
}

// deadlineConn notes each call's deadline (0: none) and whether it waits for a reconnecting consumer.
type deadlineConn struct {
	scriptedConn
	deadlines    []time.Duration
	waitForReady []bool
}

func (c *deadlineConn) Invoke(ctx context.Context, m string, a, r any, o ...grpc.CallOption) error {
	var d time.Duration
	if dl, ok := ctx.Deadline(); ok {
		d = time.Until(dl)
	}
	c.deadlines = append(c.deadlines, d)
	wait := false
	for _, opt := range o {
		if f, ok := opt.(grpc.FailFastCallOption); ok && !f.FailFast {
			wait = true
		}
	}
	c.waitForReady = append(c.waitForReady, wait)
	return c.scriptedConn.Invoke(ctx, m, a, r, o...)
}

// The async path (non-Teltonika protocols, Teltonika without -ackAfterStore) is unchanged: one call per record, no
// deadline, no waiting, nothing remembered (a duplicate is sent again, as before).
func TestRemoteRpcStore_AsyncSaveUnchanged(t *testing.T) {
	freshValve(t)
	conn := &deadlineConn{scriptedConn: scriptedConn{codes: []codes.Code{codes.Unavailable, codes.OK}}}
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(conn, "/s")}
	s.save(record("async-imei", 1))
	s.save(record("async-imei", 2))
	s.save(record("async-imei", 2))
	assert.Equal(t, []time.Duration{0, 0, 0}, conn.deadlines)
	assert.Equal(t, []bool{false, false, false}, conn.waitForReady)
	_, kept := stored.Load(recordKey(record("async-imei", 2)))
	assert.False(t, kept)
}

// A packet resent because its ACK came too late skips the records an earlier attempt stored. Only an identical record
// is skipped: a different record with the same timestamp (real devices send those) is stored.
func TestRemoteRpcStore_ResendSkipsStored(t *testing.T) {
	freshValve(t)
	conn := &scriptedConn{codes: []codes.Code{codes.OK}}
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(conn, "/s")}
	a := record("resend-imei", 1)
	assert.NoError(t, s.Save(context.Background(), a))
	assert.NoError(t, s.Save(context.Background(), record("resend-imei", 1)), "resend of a")
	assert.Equal(t, 1, conn.calls, "resend skipped")

	sameSecond := record("resend-imei", 1)
	sameSecond.Position = &types.GPSPosition{Latitude: 23.5, Longitude: 58.3}
	assert.NoError(t, s.Save(context.Background(), sameSecond))
	assert.Equal(t, 2, conn.calls, "different record, same timestamp: stored")
}

// Remembered records are forgotten after storedFor, on a later store.
func TestRemoteRpcStore_StoredExpires(t *testing.T) {
	freshValve(t)
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(&scriptedConn{codes: []codes.Code{codes.OK}}, "/s")}
	old := recordKey(record("expire-imei", 1))
	stored.Store(old, time.Now().Add(-storedFor-time.Second).UnixNano())
	lastSweep.Store(0)
	assert.NoError(t, s.Save(context.Background(), record("expire-imei", 2)))
	_, kept := stored.Load(old)
	assert.False(t, kept, "expired entry swept")
	_, kept = stored.Load(recordKey(record("expire-imei", 2)))
	assert.True(t, kept)
}

// Each synchronous InsertAVL call waits for a reconnecting consumer, but no longer than saveTimeout.
func TestRemoteRpcStore_SaveCallOptions(t *testing.T) {
	freshValve(t)
	conn := &deadlineConn{scriptedConn: scriptedConn{codes: []codes.Code{codes.OK}}}
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(conn, "/s")}
	assert.NoError(t, s.Save(context.Background(), record("opts-imei", 1)))
	assert.InDelta(t, saveTimeout, conn.deadlines[0], float64(time.Second))
	assert.Equal(t, []bool{true}, conn.waitForReady)
}

// slowConn stores after a pause, like a consumer waiting on a slow lookup.
type slowConn struct{ calls atomic.Int32 }

func (c *slowConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error {
	c.calls.Add(1)
	time.Sleep(200 * time.Millisecond)
	return nil
}

func (c *slowConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	panic("unused")
}

// A device that gave up on a slow ACK resends from a new connection while the old one is still storing the packet:
// the record goes to the consumer once, and the second connection skips it.
func TestRemoteRpcStore_ResendWhileStoringSentOnce(t *testing.T) {
	freshValve(t)
	conn := &slowConn{}
	s := &RemoteRpcStore{RemoteStoreClient: *NewCustomAvlDataStoreClient(conn, "/s")}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, s.Save(context.Background(), record("slow-imei", 1)))
		}()
	}
	wg.Wait()
	assert.EqualValues(t, 1, conn.calls.Load())
}
