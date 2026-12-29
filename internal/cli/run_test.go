package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Kut1nashi/wincafe/internal/power"
)

type mockJob struct {
	mu     sync.Mutex
	closed bool
	pids   []uint32
}

func (j *mockJob) AssignPID(pid uint32) error {
	j.mu.Lock()
	j.pids = append(j.pids, pid)
	j.mu.Unlock()
	return nil
}

func (j *mockJob) Close() error {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	return nil
}

type mockBackend struct {
	mu        sync.Mutex
	stateLog  []power.ExecutionState
	status    power.PowerStatus
	statusFn  func() power.PowerStatus
	procFn    func(name string) (bool, error)
	waitPIDFn func(ctx context.Context, pid uint32, poll time.Duration) error
	jobs      []*mockJob
}

func newMockBackend() *mockBackend {
	return &mockBackend{
		status: power.PowerStatus{
			ACLine:           power.ACOnline,
			ACLineLabel:      "ac",
			BatteryPercent:   100,
			BatteryPercentOK: true,
		},
	}
}

func (m *mockBackend) SetExecutionState(flags power.ExecutionState) error {
	m.mu.Lock()
	m.stateLog = append(m.stateLog, flags)
	m.mu.Unlock()
	return nil
}

func (m *mockBackend) GetPowerStatus() (power.PowerStatus, error) {
	m.mu.Lock()
	fn := m.statusFn
	st := m.status
	m.mu.Unlock()
	if fn != nil {
		return fn(), nil
	}
	return st, nil
}

func (m *mockBackend) IsProcessAlive(name string) (bool, error) {
	m.mu.Lock()
	fn := m.procFn
	m.mu.Unlock()
	if fn != nil {
		return fn(name)
	}
	return false, nil
}

func (m *mockBackend) WaitPID(ctx context.Context, pid uint32, poll time.Duration) error {
	m.mu.Lock()
	fn := m.waitPIDFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, pid, poll)
	}
	return nil
}

func (m *mockBackend) NewJob() (power.Job, error) {
	j := &mockJob{}
	m.mu.Lock()
	m.jobs = append(m.jobs, j)
	m.mu.Unlock()
	return j, nil
}

func (m *mockBackend) lastState() power.ExecutionState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.stateLog) == 0 {
		return 0
	}
	return m.stateLog[len(m.stateLog)-1]
}

func TestRunDurationAndRelease(t *testing.T) {
	b := newMockBackend()
	var stdout, stderr bytes.Buffer

	code := Run(context.Background(), RunOptions{
		Idle:     true,
		Duration: 30 * time.Millisecond,
		HasDur:   true,
		JSON:     true,
	}, RunConfig{
		Backend:         b,
		Stdout:          &stdout,
		Stderr:          &stderr,
		RefreshInterval: 100 * time.Millisecond,
		PollInterval:    10 * time.Millisecond,
	})
	if code != ExitOK {
		t.Fatalf("exit code = %d, want 0", code)
	}
	var res RunResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal json: %v (%s)", err, stdout.String())
	}
	if res.Reason != "duration_elapsed" {
		t.Fatalf("reason = %q, want duration_elapsed", res.Reason)
	}
	if got := b.lastState(); got != power.ESContinuous {
		t.Fatalf("last state = 0x%08x, want ES_CONTINUOUS", uint32(got))
	}
}

func TestRunMinBatteryMidRunCutoff(t *testing.T) {
	b := newMockBackend()
	checks := 0
	b.statusFn = func() power.PowerStatus {
		checks++
		if checks <= 1 {
			return power.PowerStatus{ACLine: power.ACOffline, ACLineLabel: "battery", BatteryPercent: 35, BatteryPercentOK: true}
		}
		return power.PowerStatus{ACLine: power.ACOffline, ACLineLabel: "battery", BatteryPercent: 18, BatteryPercentOK: true}
	}

	var stdout bytes.Buffer
	code := Run(context.Background(), RunOptions{
		Idle:       true,
		MinBattery: 20,
		JSON:       true,
	}, RunConfig{
		Backend:      b,
		Stdout:       &stdout,
		PollInterval: 10 * time.Millisecond,
	})
	if code != ExitBatteryCutoff {
		t.Fatalf("exit code = %d, want %d", code, ExitBatteryCutoff)
	}
	var res RunResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.Reason != "low_battery" {
		t.Fatalf("reason = %q, want low_battery", res.Reason)
	}
	if got := b.lastState(); got != power.ESContinuous {
		t.Fatalf("expected ES_CONTINUOUS release, got 0x%08x", uint32(got))
	}
}

func TestRunACOnlyUnplugCutoff(t *testing.T) {
	b := newMockBackend()
	checks := 0
	b.statusFn = func() power.PowerStatus {
		checks++
		if checks <= 1 {
			return power.PowerStatus{ACLine: power.ACOnline, ACLineLabel: "ac", BatteryPercent: 80, BatteryPercentOK: true}
		}
		return power.PowerStatus{ACLine: power.ACOffline, ACLineLabel: "battery", BatteryPercent: 80, BatteryPercentOK: true}
	}

	var stdout bytes.Buffer
	code := Run(context.Background(), RunOptions{
		ACSystem: true,
		JSON:     true,
	}, RunConfig{
		Backend:      b,
		Stdout:       &stdout,
		PollInterval: 10 * time.Millisecond,
	})
	if code != ExitBatteryCutoff {
		t.Fatalf("exit code = %d, want %d", code, ExitBatteryCutoff)
	}
	var res RunResult
	_ = json.Unmarshal(stdout.Bytes(), &res)
	if res.Reason != "ac_unplugged" {
		t.Fatalf("reason = %q, want ac_unplugged", res.Reason)
	}
}

func TestRunWaitPID(t *testing.T) {
	b := newMockBackend()
	b.waitPIDFn = func(ctx context.Context, pid uint32, poll time.Duration) error {
		time.Sleep(15 * time.Millisecond)
		return nil
	}

	var stdout bytes.Buffer
	code := Run(context.Background(), RunOptions{
		Idle:     true,
		WatchPID: 1234,
		JSON:     true,
	}, RunConfig{
		Backend:      b,
		Stdout:       &stdout,
		PollInterval: 10 * time.Millisecond,
	})
	if code != ExitOK {
		t.Fatalf("exit code = %d, want 0", code)
	}
	var res RunResult
	_ = json.Unmarshal(stdout.Bytes(), &res)
	if res.Reason != "pid_exited" {
		t.Fatalf("reason = %q, want pid_exited", res.Reason)
	}
}

func TestRunWhileProcWithGrace(t *testing.T) {
	b := newMockBackend()
	var mu sync.Mutex
	calls := 0
	b.procFn = func(name string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		// Alive for first 2 checks, then exits.
		return calls <= 2, nil
	}

	start := time.Now()
	var stdout bytes.Buffer
	code := Run(context.Background(), RunOptions{
		Idle:      true,
		WhileProc: "ffmpeg.exe",
		Grace:     40 * time.Millisecond,
		JSON:      true,
	}, RunConfig{
		Backend:      b,
		Stdout:       &stdout,
		PollInterval: 10 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if elapsed < 35*time.Millisecond {
		t.Fatalf("expected grace period to delay exit, elapsed=%v", elapsed)
	}
	var res RunResult
	_ = json.Unmarshal(stdout.Bytes(), &res)
	if res.Reason != "proc_exited" {
		t.Fatalf("reason = %q, want proc_exited", res.Reason)
	}
}

func TestRunSignalRelease(t *testing.T) {
	b := newMockBackend()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()

	var stdout bytes.Buffer
	code := Run(ctx, RunOptions{
		Display: true,
		JSON:    true,
	}, RunConfig{
		Backend:      b,
		Stdout:       &stdout,
		PollInterval: 10 * time.Millisecond,
	})
	if code != ExitSignalCanceled {
		t.Fatalf("exit code = %d, want %d", code, ExitSignalCanceled)
	}
	if got := b.lastState(); got != power.ESContinuous {
		t.Fatalf("expected ES_CONTINUOUS release on signal, got 0x%08x", uint32(got))
	}
}
