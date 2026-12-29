package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Kut1nashi/wincafe/internal/power"
)

// Exit codes returned by wincafe.
const (
	ExitOK             = 0
	ExitRuntimeError   = 1
	ExitUsageError     = 2
	ExitBatteryCutoff  = 3
	ExitSignalCanceled = 130
)

// CommandType identifies the top-level subcommand.
type CommandType int

const (
	CmdRun CommandType = iota
	CmdStatus
	CmdVersion
	CmdHelp
)

// RunOptions holds parsed options for `wincafe` / `wincafe run`.
type RunOptions struct {
	Display    bool
	Idle       bool
	ACSystem   bool
	AwayMode   bool
	Duration   time.Duration
	HasDur     bool
	Until      time.Time
	HasUntil   bool
	WatchPID   uint32
	WhileProc  string
	Grace      time.Duration
	MinBattery int
	ACOnly     bool
	Quiet      bool
	JSON       bool
	Command    []string
}

// StatusOptions holds parsed options for `wincafe status`.
type StatusOptions struct {
	JSON     bool
	Requests bool
}

// ParsedArgs represents the parsed CLI invocation.
type ParsedArgs struct {
	Cmd    CommandType
	Run    RunOptions
	Status StatusOptions
}

// EffectiveFlags returns the Win32 ExecutionState flags requested by RunOptions.
// Defaults to ES_SYSTEM_REQUIRED if none of -d/-i/-s/-a are specified.
func (o RunOptions) EffectiveFlags() power.ExecutionState {
	var flags power.ExecutionState
	if o.Display {
		flags |= power.ESDisplayRequired | power.ESSystemRequired
	}
	if o.Idle || o.ACSystem {
		flags |= power.ESSystemRequired
	}
	if o.AwayMode {
		flags |= power.ESAwayModeReq | power.ESSystemRequired
	}
	if flags == 0 {
		flags = power.ESSystemRequired
	}
	return flags
}

// EffectiveACOnly reports whether the session should exit cleanly if unplugged to battery.
func (o RunOptions) EffectiveACOnly() bool {
	return o.ACOnly || o.ACSystem
}

// ParseArgs parses CLI arguments relative to now.
func ParseArgs(args []string, now time.Time, stderr io.Writer) (ParsedArgs, error) {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			return ParsedArgs{Cmd: CmdHelp}, nil
		case "version", "-v", "--version":
			return ParsedArgs{Cmd: CmdVersion}, nil
		case "status":
			opts, err := parseStatusArgs(args[1:], stderr)
			if err != nil {
				return ParsedArgs{}, err
			}
			return ParsedArgs{Cmd: CmdStatus, Status: opts}, nil
		case "run":
			opts, err := parseRunArgs(args[1:], now, stderr)
			if err != nil {
				return ParsedArgs{}, err
			}
			return ParsedArgs{Cmd: CmdRun, Run: opts}, nil
		}
	}

	opts, err := parseRunArgs(args, now, stderr)
	if err != nil {
		return ParsedArgs{}, err
	}
	return ParsedArgs{Cmd: CmdRun, Run: opts}, nil
}

func parseStatusArgs(args []string, stderr io.Writer) (StatusOptions, error) {
	fs := flag.NewFlagSet("wincafe status", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var opts StatusOptions
	fs.BoolVar(&opts.JSON, "json", false, "output JSON")
	fs.BoolVar(&opts.Requests, "requests", true, "include powercfg /requests summary")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, flag.ErrHelp
		}
		return opts, err
	}
	if fs.NArg() > 0 {
		return opts, fmt.Errorf("unexpected arguments for status: %s", strings.Join(fs.Args(), " "))
	}
	return opts, nil
}

func parseRunArgs(rawArgs []string, now time.Time, stderr io.Writer) (RunOptions, error) {
	args := expandShortBoolFlags(rawArgs)

	fs := flag.NewFlagSet("wincafe", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		opts       RunOptions
		durStr     string
		untilStr   string
		watchPID   uint64
		graceStr   string
		quietShort bool
		quietLong  bool
	)

	fs.BoolVar(&opts.Display, "d", false, "prevent display from sleeping")
	fs.BoolVar(&opts.Idle, "i", false, "prevent system from idle sleeping")
	fs.BoolVar(&opts.ACSystem, "s", false, "prevent system sleep on AC power only (releases if unplugged)")
	fs.BoolVar(&opts.AwayMode, "a", false, "enable away mode (ES_AWAYMODE_REQUIRED)")
	fs.StringVar(&durStr, "t", "", "duration: integer seconds (3600) or Go duration (2h30m, 45s)")
	fs.StringVar(&untilStr, "until", "", "keep awake until HH:MM, YYYY-MM-DD HH:MM, or RFC3339")
	fs.Uint64Var(&watchPID, "w", 0, "wait for process with PID to exit")
	fs.StringVar(&opts.WhileProc, "while-proc", "", "keep awake while process name is running")
	fs.StringVar(&graceStr, "grace", "", "extra grace duration after --while-proc exits (e.g. 30s)")
	fs.IntVar(&opts.MinBattery, "min-battery", 0, "stop cleanly when on battery below this percentage (1-100)")
	fs.BoolVar(&opts.ACOnly, "ac-only", false, "stop cleanly if AC power is unplugged")
	fs.BoolVar(&quietShort, "q", false, "quiet mode")
	fs.BoolVar(&quietLong, "quiet", false, "quiet mode")
	fs.BoolVar(&opts.JSON, "json", false, "output structured JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, flag.ErrHelp
		}
		return opts, err
	}

	opts.Quiet = quietShort || quietLong
	opts.Command = fs.Args()

	if durStr != "" {
		d, err := ParseDurationFlex(durStr)
		if err != nil {
			return opts, fmt.Errorf("invalid -t value %q: %w", durStr, err)
		}
		if d <= 0 {
			return opts, fmt.Errorf("-t duration must be greater than zero")
		}
		opts.Duration = d
		opts.HasDur = true
	}

	if untilStr != "" {
		target, err := ParseUntil(untilStr, now)
		if err != nil {
			return opts, fmt.Errorf("invalid --until value %q: %w", untilStr, err)
		}
		opts.Until = target
		opts.HasUntil = true
	}

	if opts.HasDur && opts.HasUntil {
		return opts, fmt.Errorf("cannot combine -t and --until")
	}

	if watchPID > 0xFFFFFFFF {
		return opts, fmt.Errorf("invalid -w PID %d: exceeds uint32 range", watchPID)
	}
	opts.WatchPID = uint32(watchPID)

	if graceStr != "" {
		g, err := ParseDurationFlex(graceStr)
		if err != nil {
			return opts, fmt.Errorf("invalid --grace value %q: %w", graceStr, err)
		}
		if g < 0 {
			return opts, fmt.Errorf("--grace cannot be negative")
		}
		opts.Grace = g
	}

	if opts.MinBattery < 0 || opts.MinBattery > 100 {
		return opts, fmt.Errorf("--min-battery must be between 0 and 100")
	}

	return opts, nil
}

// ParseDurationFlex accepts either integer seconds ("3600") or Go duration strings ("2h30m", "45s").
func ParseDurationFlex(s string) (time.Duration, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if secs, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, err
	}
	return d, nil
}

// ParseUntil parses "HH:MM" (today if in future, else tomorrow), "YYYY-MM-DD HH:MM", or RFC3339.
func ParseUntil(s string, now time.Time) (time.Time, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}

	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t, nil
	}

	loc := now.Location()
	if t, err := time.ParseInLocation("2006-01-02 15:04", trimmed, loc); err == nil {
		if !t.After(now) {
			return time.Time{}, fmt.Errorf("target time %s is not in the future", t.Format("2006-01-02 15:04"))
		}
		return t, nil
	}

	if t, err := time.ParseInLocation("2006-01-02 15:04:05", trimmed, loc); err == nil {
		if !t.After(now) {
			return time.Time{}, fmt.Errorf("target time %s is not in the future", t.Format("2006-01-02 15:04:05"))
		}
		return t, nil
	}

	if clock, err := time.Parse("15:04", trimmed); err == nil {
		target := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
		if !target.After(now) {
			target = target.Add(24 * time.Hour)
		}
		return target, nil
	}

	return time.Time{}, fmt.Errorf("expected HH:MM, YYYY-MM-DD HH:MM, or RFC3339")
}

// expandShortBoolFlags splits combined single-dash boolean flags like "-di" into "-d", "-i".
// Stops expanding at "--" or the first non-flag positional argument.
func expandShortBoolFlags(args []string) []string {
	out := make([]string, 0, len(args))
	valueFlags := map[string]bool{
		"-t":           true,
		"-w":           true,
		"--until":      true,
		"--while-proc": true,
		"--grace":      true,
		"--min-battery": true,
	}
	boolShort := map[byte]bool{
		'd': true,
		'i': true,
		's': true,
		'a': true,
		'q': true,
	}

	expectValue := false
	for i, arg := range args {
		if expectValue {
			out = append(out, arg)
			expectValue = false
			continue
		}
		if arg == "--" {
			out = append(out, args[i:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			// Positional command starts here; leave remaining args untouched.
			out = append(out, args[i:]...)
			break
		}
		if valueFlags[arg] {
			out = append(out, arg)
			expectValue = true
			continue
		}
		if strings.HasPrefix(arg, "--") || len(arg) <= 2 || strings.Contains(arg, "=") {
			out = append(out, arg)
			continue
		}
		// Expand cluster only if every char is a known short bool flag.
		allBool := true
		for j := 1; j < len(arg); j++ {
			if !boolShort[arg[j]] {
				allBool = false
				break
			}
		}
		if !allBool {
			out = append(out, arg)
			continue
		}
		for j := 1; j < len(arg); j++ {
			out = append(out, "-"+string(arg[j]))
		}
	}
	return out
}

// Usage returns the CLI help text.
func Usage() string {
	return `wincafe - native Windows caffeinate & power-inhibit CLI

Usage:
  wincafe [options] [-- <command> [args...]]
  wincafe run [options] [-- <command> [args...]]
  wincafe status [--json] [--requests=true|false]
  wincafe version

Options:
  -d                  Prevent display from sleeping (implies -i)
  -i                  Prevent system from idle sleeping (default)
  -s                  Prevent system sleep on AC power only (stops if unplugged)
  -a                  Enable away mode (ES_AWAYMODE_REQUIRED | ES_SYSTEM_REQUIRED)
  -t <secs|duration>  Duration as integer seconds (3600) or Go duration (2h30m, 45s)
  --until <time>      Keep awake until HH:MM, YYYY-MM-DD HH:MM, or RFC3339
  -w <pid>            Wait for external process ID to exit
  --while-proc <name> Keep awake while process name is running (case-insensitive)
  --grace <duration>  Extra grace duration after --while-proc exits (e.g. 30s)
  --min-battery <pct> Stop cleanly when on battery below percentage (1-100)
  --ac-only           Stop cleanly if AC power is unplugged
  -q, --quiet         Suppress informational output
  --json              Emit structured JSON result
  -- <cmd> [args...]  Run command in a Win32 Job Object and propagate its exit code

Exit codes:
  0    Completed normally
  1    Runtime error
  2    Invalid usage or flags
  3    Stopped by battery guard (--min-battery or --ac-only/-s)
  130  Interrupted by signal (SIGINT/SIGTERM)
`
}
