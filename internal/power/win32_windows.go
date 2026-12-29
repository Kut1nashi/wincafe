//go:build windows

package power

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	th32csSnapProcess = 0x00000002
	maxPath           = 260

	processSynchronize = 0x00100000
	processSetQuota    = 0x0100
	processTerminate   = 0x0001

	waitObject0  = 0x00000000
	waitTimeout  = 0x00000102
	waitFailed   = 0xFFFFFFFF
	errInvalidFn = syscall.Errno(87) // ERROR_INVALID_PARAMETER

	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x00002000
)

var (
	modKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procSetThreadExecutionState  = modKernel32.NewProc("SetThreadExecutionState")
	procGetSystemPowerStatus     = modKernel32.NewProc("GetSystemPowerStatus")
	procOpenProcess              = modKernel32.NewProc("OpenProcess")
	procWaitForSingleObject      = modKernel32.NewProc("WaitForSingleObject")
	procCloseHandle              = modKernel32.NewProc("CloseHandle")
	procCreateToolhelp32Snapshot = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW           = modKernel32.NewProc("Process32NextW")
	procCreateJobObjectW         = modKernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = modKernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = modKernel32.NewProc("AssignProcessToJobObject")
)

// systemPowerStatus matches Win32 SYSTEM_POWER_STATUS (12 bytes exact).
type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

// processEntry32W matches Win32 PROCESSENTRY32W.
type processEntry32W struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [maxPath]uint16
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

// jobObjectExtendedLimitInformationStruct matches Win32 JOBOBJECT_EXTENDED_LIMIT_INFORMATION (144 bytes on 64-bit).
type jobObjectExtendedLimitInformationStruct struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// Win32Backend implements PowerBackend using direct kernel32.dll calls.
type Win32Backend struct{}

// NewBackend returns the platform PowerBackend implementation.
func NewBackend() PowerBackend {
	return &Win32Backend{}
}

// SetExecutionState invokes Win32 SetThreadExecutionState on the calling OS thread.
// Callers using ES_CONTINUOUS MUST lock the goroutine to its OS thread with runtime.LockOSThread().
func (b *Win32Backend) SetExecutionState(flags ExecutionState) error {
	ret, _, callErr := procSetThreadExecutionState.Call(uintptr(flags))
	if ret == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("SetThreadExecutionState(0x%08x): %w", uint32(flags), callErr)
		}
		return fmt.Errorf("SetThreadExecutionState(0x%08x) failed", uint32(flags))
	}
	return nil
}

// GetPowerStatus retrieves and decodes Win32 SYSTEM_POWER_STATUS.
func (b *Win32Backend) GetPowerStatus() (PowerStatus, error) {
	var raw systemPowerStatus
	ret, _, callErr := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&raw)))
	runtime.KeepAlive(&raw)
	if ret == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return PowerStatus{}, fmt.Errorf("GetSystemPowerStatus: %w", callErr)
		}
		return PowerStatus{}, fmt.Errorf("GetSystemPowerStatus failed")
	}

	ac := ACLineState(raw.ACLineStatus)
	return PowerStatus{
		ACLine:             ac,
		ACLineLabel:        ac.String(),
		BatteryFlag:        raw.BatteryFlag,
		BatteryPercent:     raw.BatteryLifePercent,
		BatteryPercentOK:   raw.BatteryLifePercent != UnknownBatteryPercent && raw.BatteryLifePercent <= 100,
		NoSystemBattery:    raw.BatteryFlag&BatteryFlagNoSystemBattery != 0,
		BatteryCharging:    raw.BatteryFlag&BatteryFlagCharging != 0,
		BatterySaverOn:     raw.SystemStatusFlag&1 != 0,
		BatteryLifeSeconds: raw.BatteryLifeTime,
		BatteryLifeKnown:   raw.BatteryLifeTime != UnknownBatteryTime,
		BatteryFullSeconds: raw.BatteryFullLifeTime,
		BatteryFullKnown:   raw.BatteryFullLifeTime != UnknownBatteryTime,
	}, nil
}

// IsProcessAlive checks whether any running process matches name (case-insensitive, with or without .exe).
func (b *Win32Backend) IsProcessAlive(name string) (bool, error) {
	target := normalizeProcName(name)
	if target == "" {
		return false, fmt.Errorf("empty process name")
	}

	snap, _, callErr := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if syscall.Handle(snap) == syscall.InvalidHandle {
		if callErr != nil && callErr != syscall.Errno(0) {
			return false, fmt.Errorf("CreateToolhelp32Snapshot: %w", callErr)
		}
		return false, fmt.Errorf("CreateToolhelp32Snapshot failed")
	}
	defer func() {
		_, _, _ = procCloseHandle.Call(snap)
	}()

	var entry processEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))

	ret, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	runtime.KeepAlive(&entry)
	if ret == 0 {
		return false, nil
	}

	for {
		exe := syscall.UTF16ToString(entry.ExeFile[:])
		if normalizeProcName(exe) == target {
			return true, nil
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		ret, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
		runtime.KeepAlive(&entry)
		if ret == 0 {
			break
		}
	}
	return false, nil
}

func normalizeProcName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.TrimSuffix(s, ".exe")
	return s
}

// WaitPID waits until the process identified by pid exits or ctx is canceled.
func (b *Win32Backend) WaitPID(ctx context.Context, pid uint32, pollInterval time.Duration) error {
	if pollInterval <= 0 {
		pollInterval = 250 * time.Millisecond
	}
	h, _, callErr := procOpenProcess.Call(uintptr(processSynchronize), 0, uintptr(pid))
	if h == 0 {
		if callErr == errInvalidFn {
			return fmt.Errorf("%w: pid %d", ErrProcessNotFound, pid)
		}
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("OpenProcess(%d): %w", pid, callErr)
		}
		return fmt.Errorf("%w: pid %d", ErrProcessNotFound, pid)
	}
	defer func() {
		_, _, _ = procCloseHandle.Call(h)
	}()

	waitMs := uint32(pollInterval / time.Millisecond)
	if waitMs == 0 {
		waitMs = 50
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		res, _, waitErr := procWaitForSingleObject.Call(h, uintptr(waitMs))
		switch uint32(res) {
		case waitObject0:
			return nil
		case waitTimeout:
			continue
		case waitFailed:
			if waitErr != nil && waitErr != syscall.Errno(0) {
				return fmt.Errorf("WaitForSingleObject(%d): %w", pid, waitErr)
			}
			return fmt.Errorf("WaitForSingleObject(%d) failed", pid)
		default:
			return fmt.Errorf("WaitForSingleObject(%d): unexpected result %d", pid, uint32(res))
		}
	}
}

type win32Job struct {
	handle uintptr
}

// NewJob creates a Win32 Job Object configured with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE.
func (b *Win32Backend) NewJob() (Job, error) {
	h, _, callErr := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return nil, fmt.Errorf("CreateJobObjectW: %w", callErr)
		}
		return nil, fmt.Errorf("CreateJobObjectW failed")
	}

	var info jobObjectExtendedLimitInformationStruct
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose

	ret, _, setErr := procSetInformationJobObject.Call(
		h,
		uintptr(jobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	runtime.KeepAlive(&info)
	if ret == 0 {
		_, _, _ = procCloseHandle.Call(h)
		if setErr != nil && setErr != syscall.Errno(0) {
			return nil, fmt.Errorf("SetInformationJobObject: %w", setErr)
		}
		return nil, fmt.Errorf("SetInformationJobObject failed")
	}

	return &win32Job{handle: h}, nil
}

func (j *win32Job) AssignPID(pid uint32) error {
	if j == nil || j.handle == 0 {
		return nil
	}
	ph, _, callErr := procOpenProcess.Call(uintptr(processSetQuota|processTerminate), 0, uintptr(pid))
	if ph == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("OpenProcess(%d) for job: %w", pid, callErr)
		}
		return fmt.Errorf("OpenProcess(%d) for job failed", pid)
	}
	defer func() {
		_, _, _ = procCloseHandle.Call(ph)
	}()

	ret, _, assignErr := procAssignProcessToJobObject.Call(j.handle, ph)
	if ret == 0 {
		if assignErr != nil && assignErr != syscall.Errno(0) {
			return fmt.Errorf("AssignProcessToJobObject(%d): %w", pid, assignErr)
		}
		return fmt.Errorf("AssignProcessToJobObject(%d) failed", pid)
	}
	return nil
}

func (j *win32Job) Close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	h := j.handle
	j.handle = 0
	ret, _, callErr := procCloseHandle.Call(h)
	if ret == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("CloseHandle(job): %w", callErr)
		}
		return fmt.Errorf("CloseHandle(job) failed")
	}
	return nil
}
