package store

import (
	"context"
	"github.com/404minds/avl-receiver/internal/types"
)

type Store interface {
	// Save stores one record synchronously. An error means it was not stored: the caller must not acknowledge it
	// to the device, which then keeps and resends it.
	Save(ctx context.Context, d *types.DeviceStatus) error
	Process(ctx context.Context)
	Response(ctx context.Context)
	GetProcessChan() chan *types.DeviceStatus
	GetResponseChan() chan *types.DeviceResponse
	GetCloseChan() chan bool
	GetCloseResponseChan() chan bool
}
