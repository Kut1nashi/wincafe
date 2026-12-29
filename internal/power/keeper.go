package power

import (
	"runtime"
	"sync"
	"time"
)

// DefaultRefreshInterval is how often the locked OS thread refreshes its execution state.
const DefaultRefreshInterval = 30 * time.Second

// Keeper holds a Win32 execution state on a single locked OS thread and releases it
// on the exact same OS thread when Stop is called.
type Keeper struct {
	backend  PowerBackend
	flags    ExecutionState
	interval time.Duration

	stopCh chan struct{}
	doneCh chan struct{}
	once   sync.Once
}

// StartKeeper launches a dedicated goroutine locked to an OS thread, applies flags
// immediately, refreshes periodically, and returns once the initial call completes.
func StartKeeper(backend PowerBackend, flags ExecutionState, interval time.Duration) (*Keeper, error) {
	if interval <= 0 {
		interval = DefaultRefreshInterval
	}
	k := &Keeper{
		backend:  backend,
		flags:    flags | ESContinuous,
		interval: interval,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}

	initErrCh := make(chan error, 1)
	go k.loop(initErrCh)

	if err := <-initErrCh; err != nil {
		<-k.doneCh
		return nil, err
	}
	return k, nil
}

func (k *Keeper) loop(initErrCh chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(k.doneCh)

	if err := k.backend.SetExecutionState(k.flags); err != nil {
		initErrCh <- err
		return
	}
	initErrCh <- nil

	// Always release on the exact same OS thread before exiting.
	defer func() {
		_ = k.backend.SetExecutionState(ESContinuous)
	}()

	ticker := time.NewTicker(k.interval)
	defer ticker.Stop()

	for {
		select {
		case <-k.stopCh:
			return
		case <-ticker.C:
			_ = k.backend.SetExecutionState(k.flags)
		}
	}
}

// Stop releases the execution state on the locked OS thread and waits for completion.
func (k *Keeper) Stop() {
	if k == nil {
		return
	}
	k.once.Do(func() {
		close(k.stopCh)
	})
	<-k.doneCh
}
