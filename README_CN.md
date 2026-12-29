# wincafe

[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go)](https://go.dev/)
[![Platform](https://img.shields.io/badge/Platform-Windows%20amd64%20%7C%20arm64-0078D6?logo=windows)](https://github.com/Kut1nashi/wincafe/releases)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Zero Dependencies](https://img.shields.io/badge/Dependencies-0%20(stdlib%20only)-brightgreen)](go.mod)

[English](README.md) | [中文](README_CN.md)

纯Go编写的原生Windows防休眠CLI工具（`CGO_ENABLED=0`，零第三方依赖），兼容macOS`caffeinate`命令行习惯，同时提供笔记本电池保护、定时截止、进程名监听与电源状态诊断。

Windows系统缺少macOS`caffeinate`和Linux`systemd-inhibit`那样的原生命令行工具。`wincafe`直接调用`kernel32.dll`中的`SetThreadExecutionState`、`GetSystemPowerStatus`、Toolhelp32进程快照及Job Object，不修改永久电源计划，也不需要常驻托盘程序。

## 核心特性

- 兼容macOS`caffeinate`参数（`-d`、`-i`、`-s`、`-a`、`-t`、`-w`，支持`-di`、`-disq`等短参数组合）
- 灵活的`-t`时长：同时支持整数秒（`-t 3600`）与Go时长格式（`-t 2h30m`、`-t 45s`）
- 墙钟截止时间：`--until`支持`HH:MM`（已过则自动顺延到次日）、`YYYY-MM-DD HH:MM`和RFC3339
- 进程名监听：`--while-proc <name>`（不区分大小写，`.exe`可省略），支持退出后附带`--grace <duration>`宽限期
- 笔记本电池保护：`--min-battery <pct>`与`--ac-only`（或`-s`），触发后干净释放锁并以退出码`3`退出
- 子命令托管：`-- <cmd> [args...]`运行在Win32 Job Object（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）内，中断或超时时连带清理整个子进程树并透传子进程退出码
- 实时电源诊断：`wincafe status [--json]`展示交流电/电池状态、电量百分比、剩余分钟数、省电模式状态以及`powercfg /requests`摘要（非管理员时友好提示）
- 严格遵循Win32线程亲和性：独立保持协程调用`runtime.LockOSThread()`，确保申请、定时续期与退出时释放`ES_CONTINUOUS`始终在同一OS线程执行

## 安装

### 下载预编译二进制

可在[GitHub Releases](https://github.com/Kut1nashi/wincafe/releases)下载`wincafe-windows-amd64.exe`、`wincafe-windows-arm64.exe`及`SHA256SUMS.txt`。

### Go安装

```powershell
go install github.com/Kut1nashi/wincafe/cmd/wincafe@latest
```

### 从源码构建

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w" -o wincafe.exe ./cmd/wincafe
```

## 使用示例

```powershell
# 阻止系统休眠3600秒或2小时30分钟
wincafe -i -t 3600
wincafe -d -i -t 2h30m

# 保持亮屏与唤醒直到23:30
wincafe -di --until 23:30

# 跟随子命令运行并透传退出码
wincafe -i -- python train.py

# 等待指定PID退出
wincafe -i -w 12345

# 监听ffmpeg进程（退出后再保持30秒），且电池低于20%时自动退出
wincafe -i --while-proc ffmpeg --grace 30s --min-battery 20

# 仅在插电时阻止系统休眠（拔电即释放）
wincafe -s -t 4h

# 查看实时电源状态与powercfg /requests摘要
wincafe status
wincafe status --json

# 查看版本
wincafe version
```

## macOS`caffeinate`与`wincafe`对比

| 能力 | macOS`caffeinate` | `wincafe` |
| --- | --- | --- |
| 防止显示器休眠 | `-d` | `-d` |
| 防止系统空闲休眠 | `-i` | `-i`（默认） |
| 仅交流电阻止系统休眠 | `-s` | `-s` / `--ac-only` |
| 离开模式 | 无 | `-a` |
| 超时控制 | `-t <秒数>` | `-t <秒数\|时长>` |
| 墙钟截止时间 | 无 | `--until HH:MM` |
| 等待PID退出 | `-w <pid>` | `-w <pid>` |
| 监听进程名及宽限期 | 无 | `--while-proc <name> --grace <dur>` |
| 低电量保护退出 | 无 | `--min-battery <pct>` |
| 子命令进程树清理 | 仅子进程 | Win32 Job Object（`KILL_ON_JOB_CLOSE`） |
| JSON输出与状态诊断 | 无 | `--json`、`status [--json]` |

## 退出码

| 退出码 | 含义 |
| --- | --- |
| `0` | 正常结束（超时、到达`--until`、监听的PID/进程退出或子命令返回`0`） |
| `1` | 运行时错误 |
| `2` | 参数或用法错误 |
| `3` | 触发电池保护退出（`--min-battery`或`--ac-only`/`-s`） |
| `130` | 收到中断信号（`SIGINT`/`SIGTERM`） |

若子命令先于其他触发条件退出，则原样透传子命令退出码。

## 许可证

MIT License — Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi)。详见[LICENSE](LICENSE)。
