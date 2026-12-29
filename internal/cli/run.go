package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/Kut1nashi/wincafe/internal/power"
)

// RunConfig configures timing and I/O for Run (injectable for unit tests).
type RunConfig struct {
	Backend         power.PowerBackend
	Stdout          io.Writer
	Stderr          io.Writer
	Stdin           io.Reader
	Now             func() time.Time
	RefreshInterval time.Duration
	PollInterval    time.Duration
}

// RunResult is emitted in JSON mode when a run finishes.
type RunResult struct {
	Reason         string `json:"reason"`
	ExitCode       int    `json:"exit_code"`
	ElapsedSeconds int64  `json:"elapsed_seconds"`
	FlagsHex       string `json:"flags"`
	BatteryPercent *uint8 `json:"battery_percent,omitempty"`
	ACLine         string `json:"ac_line,omitempty"`
	ChildExitCode  *int   `json:"child_exit_code,omitempty"`
	Error          string `json:"error,omitempty"`
}

func (c *RunConfig) defaults() {
	if c.Stdout == nil {
		c.Stdout = os.Stdout
	}
	if c.Stderr == nil {
		c.Stderr = os.Stderr
	}
	if c.Stdin == nil {
		c.Stdin = os.Stdin
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.RefreshInterval <= 0 {
		c.RefreshInterval = power.DefaultRefreshInterval
	}
	if c.PollInterval <= 0 {
		c.PollInterval = time.Second
	}
}

type stopEvent struct {
	reason        string
	exitCode      int
	childExitCode *int
	status        *power.PowerStatus
	err           error
}

// Run executes the keep-awake session with all configured guards and triggers.
func Run(ctx context.Context, opts RunOptions, cfg RunConfig) int {
	cfg.defaults()
	start := cfg.Now()
	flags := opts.EffectiveFlags()
	acOnly := opts.EffectiveACOnly()

	emit := func(res RunResult) int {
		res.ElapsedSeconds = int64(cfg.Now().Sub(start).Round(time.Second) / time.Second)
		if res.ElapsedSeconds < 0 {
			res.ElapsedSeconds = 0
		}
		res.FlagsHex = fmt.Sprintf("0x%08x", uint32(flags))
		if opts.JSON {
			_ = json.NewEncoder(cfg.Stdout).Encode(res)
		} else if !opts.Quiet {
			if res.Error != "" {
				fmt.Fprintf(cfg.Stderr, "wincafe: %s\n", res.Error)
			} else {
				fmt.Fprintf(cfg.Stderr, "wincafe: stopped (%s)\n", res.Reason)
			}
		}
		return res.ExitCode
	}

	// Pre-flight power guard check before acquiring wake lock.
	if acOnly || opts.MinBattery > 0 {
		st, err := cfg.Backend.GetPowerStatus()
		if err != nil {
			return emit(RunResult{
				Reason:   "power_status_error",
				ExitCode: ExitRuntimeError,
				Error:    err.Error(),
			})
		}
		if reason, code, blocked := checkPowerGuard(st, acOnly, opts.MinBattery); blocked {
			return emit(withStatus(RunResult{Reason: reason, ExitCode: code}, st))
		}
	}

	keeper, err := power.StartKeeper(cfg.Backend, flags, cfg.RefreshInterval)
	if err != nil {
		return emit(RunResult{
			Reason:   "acquire_failed",
			ExitCode: ExitRuntimeError,
			Error:    err.Error(),
		})
	}
	defer keeper.Stop()

	if !opts.Quiet && !opts.JSON {
		fmt.Fprintf(cfg.Stderr, "wincafe: active (flags=0x%08x)\n", uint32(flags))
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stopCh := make(chan stopEvent, 8)
	sendStop := func(ev stopEvent) {
		select {
		case stopCh <- ev:
		default:
		}
	}

	// Duration / --until timer (if both are set, honor whichever comes first).
	var targetDur time.Duration
	var durReason string
	if opts.HasDur {
		targetDur = opts.Duration
		durReason = "duration_elapsed"
	}
	if opts.HasUntil {
		untilDur := opts.Until.Sub(start)
		if untilDur <= 0 {
			return emit(RunResult{Reason: "until_reached", ExitCode: ExitOK})
		}
		if !opts.HasDur || untilDur < targetDur {
			targetDur = untilDur
			durReason = "until_reached"
		}
	}
	if targetDur > 0 {
		timer := time.NewTimer(targetDur)
		defer timer.Stop()
		go func() {
			select {
			case <-runCtx.Done():
			case <-timer.C:
				sendStop(stopEvent{reason: durReason, exitCode: ExitOK})
			}
		}()
	}

	// External PID watcher (-w).
	if opts.WatchPID > 0 {
		go func() {
			err := cfg.Backend.WaitPID(runCtx, opts.WatchPID, cfg.PollInterval)
			if err == nil {
				sendStop(stopEvent{reason: "pid_exited", exitCode: ExitOK})
				return
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			if errors.Is(err, power.ErrProcessNotFound) {
				sendStop(stopEvent{reason: "pid_not_found", exitCode: ExitOK})
				return
			}
			sendStop(stopEvent{reason: "pid_watch_error", exitCode: ExitRuntimeError, err: err})
		}()
	}

	// Process-name watcher (--while-proc + optional --grace).
	if opts.WhileProc != "" {
		go watchProcessName(runCtx, cfg.Backend, opts.WhileProc, opts.Grace, cfg.PollInterval, func(ev stopEvent) {
			sendStop(ev)
		})
	}

	// Battery / AC-only monitor.
	if acOnly || opts.MinBattery > 0 {
		go func() {
			ticker := time.NewTicker(cfg.PollInterval)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					st, err := cfg.Backend.GetPowerStatus()
					if err != nil {
						continue
					}
					if reason, code, blocked := checkPowerGuard(st, acOnly, opts.MinBattery); blocked {
						stCopy := st
						sendStop(stopEvent{reason: reason, exitCode: code, status: &stCopy})
						return
					}
				}
			}
		}()
	}

	// Child command execution inside a Win32 Job Object.
	var job power.Job
	if len(opts.Command) > 0 {
		var startErr error
		job, startErr = cfg.Backend.NewJob()
		if startErr != nil {
			return emit(RunResult{
				Reason:   "job_create_failed",
				ExitCode: ExitRuntimeError,
				Error:    startErr.Error(),
			})
		}
		defer func() {
			if job != nil {
				_ = job.Close()
			}
		}()

		cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
		cmd.Stdin = cfg.Stdin
		cmd.Stdout = cfg.Stdout
		cmd.Stderr = cfg.Stderr
		if err := cmd.Start(); err != nil {
			return emit(RunResult{
				Reason:   "child_start_failed",
				ExitCode: ExitRuntimeError,
				Error:    err.Error(),
			})
		}
		if err := job.AssignPID(uint32(cmd.Process.Pid)); err != nil {
			// Best effort: kill child if job assignment fails so we don't leak it.
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			return emit(RunResult{
				Reason:   "job_assign_failed",
				ExitCode: ExitRuntimeError,
				Error:    err.Error(),
			})
		}

		go func() {
			waitErr := cmd.Wait()
			code := 0
			if waitErr != nil {
				var exitErr *exec.ExitError
				if errors.As(waitErr, &exitErr) {
					code = exitErr.ExitCode()
				} else {
					code = ExitRuntimeError
				}
			}
			sendStop(stopEvent{
				reason:        "child_exited",
				exitCode:      code,
				childExitCode: &code,
			})
		}()
	}

	// Wait for the first termination trigger or context cancellation.
	var ev stopEvent
	select {
	case ev = <-stopCh:
		cancel()
	case <-ctx.Done():
		cancel()
		ev = stopEvent{reason: "signal", exitCode: ExitSignalCanceled}
	}

	if job != nil {
		// Closing the Job Object terminates the child process tree immediately.
		_ = job.Close()
		job = nil
	}

	res := RunResult{
		Reason:        ev.reason,
		ExitCode:      ev.exitCode,
		ChildExitCode: ev.childExitCode,
	}
	if ev.err != nil {
		res.Error = ev.err.Error()
	}
	if ev.status != nil {
		res = withStatus(res, *ev.status)
	}
	return emit(res)
}

func watchProcessName(
	ctx context.Context,
	backend power.PowerBackend,
	name string,
	grace time.Duration,
	pollInterval time.Duration,
	onStop func(ev stopEvent),
) {
	seenOnce := false
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	check := func() (done bool) {
		alive, err := backend.IsProcessAlive(name)
		if err != nil {
			onStop(stopEvent{reason: "proc_watch_error", exitCode: ExitRuntimeError, err: err})
			return true
		}
		if alive {
			seenOnce = true
			return false
		}
		// If the process wasn't running at all or has exited after being seen,
		// apply optional grace period before stopping.
		if grace > 0 {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return true
			case <-timer.C:
			}
			// Re-check once after grace period in case it restarted.
			aliveAfter, err := backend.IsProcessAlive(name)
			if err == nil && aliveAfter {
				seenOnce = true
				return false
			}
		}
		reason := "proc_exited"
		if !seenOnce {
			reason = "proc_not_running"
		}
		onStop(stopEvent{reason: reason, exitCode: ExitOK})
		return true
	}

	if check() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if check() {
				return
			}
		}
	}
}

func checkPowerGuard(st power.PowerStatus, acOnly bool, minBattery int) (string, int, bool) {
	if acOnly && st.ACLine == power.ACOffline {
		return "ac_unplugged", ExitBatteryCutoff, true
	}
	if minBattery > 0 && st.ACLine == power.ACOffline && !st.NoSystemBattery && st.BatteryPercentOK {
		if int(st.BatteryPercent) < minBattery {
			return "low_battery", ExitBatteryCutoff, true
		}
	}
	return "", 0, false
}

func withStatus(res RunResult, st power.PowerStatus) RunResult {
	res.ACLine = st.ACLineLabel
	if st.BatteryPercentOK {
		pct := st.BatteryPercent
		res.BatteryPercent = &pct
	}
	return res
}
