# wincafe

[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go)](https://go.dev/)
[![Platform](https://img.shields.io/badge/Platform-Windows%20amd64%20%7C%20arm64-0078D6?logo=windows)](https://github.com/Kut1nashi/wincafe/releases)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Zero Dependencies](https://img.shields.io/badge/Dependencies-0%20(stdlib%20only)-brightgreen)](go.mod)

[English](README.md) | [中文](README_CN.md)

Native Windows `caffeinate` and power-inhibit CLI written in pure Go (`CGO_ENABLED=0`, zero external dependencies).

Windows has no built-in equivalent to macOS `caffeinate` or Linux `systemd-inhibit`. `wincafe` wraps direct Win32 `kernel32.dll` calls (`SetThreadExecutionState`, `GetSystemPowerStatus`, Toolhelp32 snapshots, and Job Objects) into a single static binary with no permanent power-plan changes and no background tray app.

## Features

- Full macOS `caffeinate` flag ergonomics (`-d`, `-i`, `-s`, `-a`, `-t`, `-w`, combined clusters like `-di` or `-disq`)
- Flexible `-t` durations: integer seconds (`-t 3600`) or Go duration strings (`-t 2h30m`, `-t 45s`)
- Wall-clock deadline via `--until` (`HH:MM`, `YYYY-MM-DD HH:MM`, or RFC3339)
- Process-name watcher via `--while-proc <name>` (case-insensitive, `.exe` optional) with optional `--grace <duration>`
- Laptop battery guards: `--min-battery <pct>` and `--ac-only` (or `-s`), exiting cleanly with code `3`
- Child command execution (`-- <cmd> [args...]`) inside a Win32 Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) with exact exit-code propagation
- Live power diagnostics via `wincafe status [--json]` (AC/battery state, charge %, remaining minutes, Battery Saver, and `powercfg /requests` summary)
- Strict Win32 thread affinity: the keep-awake goroutine calls `runtime.LockOSThread()` so acquisition, periodic refresh, and final `ES_CONTINUOUS` release always execute on the exact same OS thread

## Install

### Download Release Binary

Prebuilt `wincafe-windows-amd64.exe` and `wincafe-windows-arm64.exe` binaries with `SHA256SUMS.txt` are available on [GitHub Releases](https://github.com/Kut1nashi/wincafe/releases).

### Go Install

```powershell
go install github.com/Kut1nashi/wincafe/cmd/wincafe@latest
```

### Build from Source

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w" -o wincafe.exe ./cmd/wincafe
```

## Usage

```powershell
# Keep system awake for 3600 seconds (macOS style) or 2h30m (Go duration style)
wincafe -i -t 3600
wincafe -d -i -t 2h30m

# Keep awake until 23:30 (rolls over to tomorrow if already past)
wincafe -di --until 23:30

# Keep awake while a command runs, propagating its exact exit code
wincafe -i -- python train.py

# Wait for an existing process PID to exit
wincafe -i -w 12345

# Wait for a process name (with 30s grace period after exit) and guard laptop battery
wincafe -i --while-proc ffmpeg --grace 30s --min-battery 20

# AC-only system sleep inhibit (releases immediately if unplugged)
wincafe -s -t 4h

# Inspect live power state and powercfg /requests
wincafe status
wincafe status --json

# Print version
wincafe version
```

## macOS `caffeinate` vs `wincafe`

| Capability | macOS `caffeinate` | `wincafe` |
| --- | --- | --- |
| Prevent display sleep | `-d` | `-d` |
| Prevent idle system sleep | `-i` | `-i` (default) |
| AC-only system sleep inhibit | `-s` | `-s` / `--ac-only` |
| Away mode | N/A | `-a` |
| Duration timeout | `-t <seconds>` | `-t <secs\|duration>` |
| Wall-clock deadline | N/A | `--until HH:MM` |
| Wait for PID | `-w <pid>` | `-w <pid>` |
| Watch process name + grace | N/A | `--while-proc <name> --grace <dur>` |
| Battery threshold cutoff | N/A | `--min-battery <pct>` |
| Child command tree cleanup | Direct child | Win32 Job Object (`KILL_ON_JOB_CLOSE`) |
| JSON output / status check | N/A | `--json`, `status [--json]` |

## Exit Codes

| Code | Meaning |
| --- | --- |
| `0` | Completed normally (timeout, `--until`, watched PID/process exit, or child exited `0`) |
| `1` | Runtime error |
| `2` | Invalid usage or flag error |
| `3` | Stopped cleanly by battery guard (`--min-battery` or `--ac-only` / `-s`) |
| `130` | Interrupted by signal (`SIGINT` / `SIGTERM`) |

Child commands propagate their exact exit code when they finish before another trigger fires.

## License

MIT License — Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi). See [LICENSE](LICENSE).
