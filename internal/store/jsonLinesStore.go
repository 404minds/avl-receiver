package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	configuredLogger "github.com/404minds/avl-receiver/internal/logger"
	"github.com/404minds/avl-receiver/internal/types"
	"go.uber.org/zap"
)

var logger = configuredLogger.Logger

type JsonLinesStore struct {
	File              *os.File
	ProcessChan       chan *types.DeviceStatus
	ResponseChan      chan *types.DeviceResponse
	CloseChan         chan bool
	CloseResponseChan chan bool
	DeviceID          string
}

func (s *JsonLinesStore) GetResponseChan() chan *types.DeviceResponse {
	return s.ResponseChan
}

func (s *JsonLinesStore) GetProcessChan() chan *types.DeviceStatus {
	return s.ProcessChan
}

func (s *JsonLinesStore) GetCloseChan() chan bool {
	return s.CloseChan
}

func (s *JsonLinesStore) GetCloseResponseChan() chan bool { return s.CloseResponseChan }

func (s *JsonLinesStore) Process(ctx context.Context) {
	for {
		select {
		case data := <-s.ProcessChan:
			s.write(data)
		case <-s.CloseChan:
			// the connection is gone but records it produced may still be queued; flush them
			for {
				select {
				case data := <-s.ProcessChan:
					s.write(data)
				default:
					return
				}
			}
		}
	}
}

func (s *JsonLinesStore) Save(_ context.Context, data *types.DeviceStatus) error {
	b, err := json.Marshal(data)
	if err == nil {
		_, err = fmt.Fprintln(s.File, string(b))
	}
	if err == nil {
		err = s.File.Sync()
	}
	return err
}

func (s *JsonLinesStore) write(data *types.DeviceStatus) {
	if err := s.Save(context.Background(), data); err != nil {
		logger.Error("failed to write record to file", zap.String("deviceId", s.DeviceID), zap.Error(err))
	}
}

func (s *JsonLinesStore) Response(ctx context.Context) {
	for {
		select {
		case data := <-s.ResponseChan:
			b, err := json.Marshal(data)
			if err != nil {
				logger.Error("failed to write record to file", zap.String("deviceId", s.DeviceID), zap.Error(err))
			}
			fmt.Fprintln(s.File, string(b))
			s.File.Sync()
		case <-s.CloseChan:
			return
		}
	}
}
