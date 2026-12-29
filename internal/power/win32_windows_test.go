//go:build windows

package power

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(systemPowerStatus{}); got != 12 {
		t.Fatalf("systemPowerStatus size = %d, want 12", got)
	}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(jobObjectExtendedLimitInformationStruct{}); got != 144 {
			t.Fatalf("jobObjectExtendedLimitInformationStruct size = %d, want 144 on 64-bit", got)
		}
	}
}

func TestWin32LiveSmoke(t *testing.T) {
	b := NewBackend()

	st, err := b.GetPowerStatus()
	if err != nil {
		t.Fatalf("GetPowerStatus: %v", err)
	}
	if st.ACLineLabel == "" {
		t.Fatalf("expected non-empty ACLineLabel")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	alive, err := b.IsProcessAlive(filepath.Base(exe))
	if err != nil {
		t.Fatalf("IsProcessAlive(self): %v", err)
	}
	if !alive {
		t.Fatalf("expected current test binary %q to be alive", filepath.Base(exe))
	}

	job, err := b.NewJob()
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("job.Close: %v", err)
	}
}

func TestKeeperAcquiresRefreshesAndReleases(t *testing.T) {
	rec := &keeperMock{}
	k, err := StartKeeper(rec, ESSystemRequired|ESDisplayRequired, 15*time.Millisecond)
	if err != nil {
		t.Fatalf("StartKeeper: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	k.Stop()

	rec.mu.Lock()
	calls := append([]ExecutionState(nil), rec.calls...)
	rec.mu.Unlock()

	if len(calls) < 2 {
		t.Fatalf("expected at least acquire + release calls, got %d (%v)", len(calls), calls)
	}
	wantAcquire := ESSystemRequired | ESDisplayRequired | ESContinuous
	if calls[0] != wantAcquire {
		t.Fatalf("first call = 0x%08x, want 0x%08x", uint32(calls[0]), uint32(wantAcquire))
	}
	if last := calls[len(calls)-1]; last != ESContinuous {
		t.Fatalf("last call = 0x%08x, want ES_CONTINUOUS (0x%08x)", uint32(last), uint32(ESContinuous))
	}
}

type keeperMock struct {
	mu    sync.Mutex
	calls []ExecutionState
}

func (m *keeperMock) SetExecutionState(flags ExecutionState) error {
	m.mu.Lock()
	m.calls = append(m.calls, flags)
	m.mu.Unlock()
	return nil
}

func (m *keeperMock) GetPowerStatus() (PowerStatus, error) {
	return PowerStatus{ACLine: ACOnline, ACLineLabel: "ac"}, nil
}

func (m *keeperMock) IsProcessAlive(string) (bool, error) { return true, nil }
func (m *keeperMock) WaitPID(context.Context, uint32, time.Duration) error {
	return nil
}
func (m *keeperMock) NewJob() (Job, error) { return nil, nil }
