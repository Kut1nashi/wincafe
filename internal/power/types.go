package power

import (
	"context"
	"errors"
	"time"
)

// ExecutionState mirrors Win32 EXECUTION_STATE flags for SetThreadExecutionState.
type ExecutionState uint32

const (
	ESSystemRequired  ExecutionState = 0x00000001
	ESDisplayRequired ExecutionState = 0x00000002
	ESAwayModeReq     ExecutionState = 0x00000040
	ESContinuous      ExecutionState = 0x80000000
)

// ACLineState represents the AC power line status from Win32 SYSTEM_POWER_STATUS.
type ACLineState uint8

const (
	ACOffline ACLineState = 0
	ACOnline  ACLineState = 1
	ACUnknown ACLineState = 255
)

func (a ACLineState) String() string {
	switch a {
	case ACOffline:
		return "battery"
	case ACOnline:
		return "ac"
	default:
		return "unknown"
	}
}

// PowerStatus is a decoded view of Win32 SYSTEM_POWER_STATUS.
type PowerStatus struct {
	ACLine             ACLineState `json:"ac_line"`
	ACLineLabel        string      `json:"ac_line_label"`
	BatteryFlag        uint8       `json:"battery_flag"`
	BatteryPercent     uint8       `json:"battery_percent"`
	BatteryPercentOK   bool        `json:"battery_percent_known"`
	NoSystemBattery    bool        `json:"no_system_battery"`
	BatteryCharging    bool        `json:"charging"`
	BatterySaverOn     bool        `json:"battery_saver"`
	BatteryLifeSeconds uint32      `json:"battery_life_seconds"`
	BatteryLifeKnown   bool        `json:"battery_life_known"`
	BatteryFullSeconds uint32      `json:"battery_full_seconds"`
	BatteryFullKnown   bool        `json:"battery_full_known"`
}

const (
	// BatteryFlagNoSystemBattery is Win32 BATTERY_FLAG_NO_SYSTEM_BATTERY.
	BatteryFlagNoSystemBattery uint8 = 128
	// BatteryFlagCharging is Win32 BATTERY_FLAG_CHARGING.
	BatteryFlagCharging uint8 = 8
	// UnknownBatteryPercent is Win32 BATTERY_PERCENTAGE_UNKNOWN.
	UnknownBatteryPercent uint8 = 255
	// UnknownBatteryTime is Win32 BATTERY_LIFE_UNKNOWN.
	UnknownBatteryTime uint32 = 0xFFFFFFFF
)

// ErrUnsupported is returned on non-Windows platforms.
var ErrUnsupported = errors.New("wincafe requires Windows")

// ErrProcessNotFound is returned when a watched PID cannot be opened.
var ErrProcessNotFound = errors.New("process not found")

// PowerBackend abstracts Win32 power and process operations for deterministic testing.
type PowerBackend interface {
	SetExecutionState(flags ExecutionState) error
	GetPowerStatus() (PowerStatus, error)
	IsProcessAlive(name string) (bool, error)
	WaitPID(ctx context.Context, pid uint32, pollInterval time.Duration) error
	NewJob() (Job, error)
}

// Job represents a Win32 Job Object configured with KILL_ON_JOB_CLOSE.
type Job interface {
	AssignPID(pid uint32) error
	Close() error
}

// HasFlags reports whether flags contains all bits in target.
func (s ExecutionState) HasFlags(target ExecutionState) bool {
	return s&target == target
}
