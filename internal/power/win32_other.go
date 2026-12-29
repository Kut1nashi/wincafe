//go:build !windows

package power

import (
	"context"
	"time"
)

type stubBackend struct{}

// NewBackend returns a stub PowerBackend on non-Windows platforms.
func NewBackend() PowerBackend {
	return &stubBackend{}
}

func (b *stubBackend) SetExecutionState(flags ExecutionState) error {
	return ErrUnsupported
}

func (b *stubBackend) GetPowerStatus() (PowerStatus, error) {
	return PowerStatus{}, ErrUnsupported
}

func (b *stubBackend) IsProcessAlive(name string) (bool, error) {
	return false, ErrUnsupported
}

func (b *stubBackend) WaitPID(ctx context.Context, pid uint32, pollInterval time.Duration) error {
	return ErrUnsupported
}

func (b *stubBackend) NewJob() (Job, error) {
	return nil, ErrUnsupported
}
