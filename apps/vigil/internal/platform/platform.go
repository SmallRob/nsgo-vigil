// Package platform is the cross-platform capability layer of Vigil (your OS
// assistant): system info, optimization tweaks, junk cleanup, memory trim,
// process management, autostart items and diagnostics for Windows, macOS and
// Linux, behind one interface.
package platform

import "time"

// ErrStillAlive reports that a graceful termination signal was delivered but
// the process is still running after the grace period.
var ErrStillAlive = errStillAlive{}

type errStillAlive struct{}

func (errStillAlive) Error() string { return "进程未在宽限期内退出，可尝试强制结束" }

// Info describes the machine and the running environment.
type Info struct {
	OS        string // windows | darwin | linux
	Platform  string // display label: "Windows Server" / "macOS" / "Linux (UOS)"
	OSName    string // "Windows Server 2022 Datacenter" / "macOS 15.1" / "UnionTech OS 20"
	Version   string
	Kernel    string
	Arch      string
	Hostname  string
	User      string
	IsAdmin   bool
	Desktop   string
	Session   string
	CPUModel  string
	Cores     int
	MemTotal  int64
	ConfigDir string
	SessionID string
}

// MemInfo holds physical memory totals in bytes.
type MemInfo struct {
	Total      int64
	Available  int64
	Cached     int64
	SwapTotal  int64
	SwapFree   int64
	CommitUsed int64 // optional: committed / used virtual memory
	CommitMax  int64
}

// Used returns used physical memory in bytes.
func (m MemInfo) Used() int64 {
	if m.Total <= m.Available {
		return 0
	}
	return m.Total - m.Available
}

// UsedFraction returns used / total clamped to [0,1].
func (m MemInfo) UsedFraction() float64 {
	if m.Total <= 0 {
		return 0
	}
	f := float64(m.Used()) / float64(m.Total)
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// Volume is a mounted disk volume.
type Volume struct {
	Mount string
	Label string
	FS    string
	Total int64
	Free  int64
}

// ProcInfo is a process snapshot row.
type ProcInfo struct {
	PID       int
	PPID      int
	Name      string
	Cmd       string
	User      string
	Mem       int64 // resident / working set bytes
	Protected bool
	Reason    string
	Excluded  bool
	Killable  bool
}

// JunkCategory describes one cleanable group of junk files.
type JunkCategory struct {
	ID         string
	Title      string
	Desc       string
	Bytes      int64
	Files      int
	Cleanable  bool
	NeedsAdmin bool
	Note       string
	Roots      []string
}

// CleanResult reports the outcome of a junk cleanup.
type CleanResult struct {
	Freed   int64
	Removed int
	Errors  []string
}

// MemCleanResult reports the outcome of a memory trim.
type MemCleanResult struct {
	BeforeAvail int64
	AfterAvail  int64
	Released    int64
	Processes   int
	Detail      string
}

// AutoItem is an autostart entry.
type AutoItem struct {
	ID         string
	Name       string
	Cmd        string
	Source     string // display label of where it lives
	Location   string // registry key / file path
	Enabled    bool
	NeedsAdmin bool
	Note       string
	// Kind / Key are interpreted by the platform's SetAutostart.
	Kind string
	Key  string
}

// DiagItem is one capability line in the diagnostics page.
type DiagItem struct {
	Name   string
	Detail string
	OK     bool
}

// Tweak is a platform optimization switch with live state.
type Tweak struct {
	ID         string
	Title      string
	Desc       string
	Category   string // 显示与交互 | 性能与电源 | 系统与网络
	Scope      string // 持久生效 | 仅当前会话 | 需要管理员
	NeedsAdmin bool
	Session    bool // session-level: re-applied on app start when remembered
	Available  bool
	Unavail    string
	Read       func() (on bool, detail string)
	Set        func(on bool) error
}

// Progress reports scan/clean progress on the engine goroutine via callback.
type Progress func(done, total int, current string)

// System is implemented per platform.
type System interface {
	Info() Info
	Tweaks() []Tweak
	Mem() MemInfo
	CPU() float64 // 0..100
	Load1() float64
	Volumes() []Volume
	ScanJunk(progress Progress) []JunkCategory
	CleanJunk(ids []string, progress Progress) CleanResult
	CleanMemory() (MemCleanResult, error)
	Processes(excludes []string) []ProcInfo
	Kill(pid int, force bool) error
	Autostart() []AutoItem
	SetAutostart(item AutoItem, enabled bool) error
	Diagnostics() []DiagItem
	Advice() string
	SampleInterval() time.Duration
	Close()
}
