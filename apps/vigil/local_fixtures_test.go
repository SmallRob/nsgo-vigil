package main

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

// fakeSystem is an in-memory platform.System for headless UI tests.
type fakeSystem struct {
	mu sync.Mutex

	info   platform.Info
	tweaks []*fakeTweak
	mem    platform.MemInfo
	cpu    float64
	load1  float64
	vols   []platform.Volume
	junk   []platform.JunkCategory
	procs  []platform.ProcInfo
	autos  []platform.AutoItem
	diag   []platform.DiagItem
	advice string

	memCalls   int
	scanCalls  int
	cleanCalls [][]string
	kills      []string
	autoCalls  []string
	excludes   []string
	tweakSets  []string
}

type fakeTweak struct {
	t      platform.Tweak
	on     bool
	detail string
	gate   chan struct{}
}

func newFakeSystem() *fakeSystem {
	f := &fakeSystem{
		info: platform.Info{
			OS: "windows", Platform: "Windows Server", OSName: "Windows Server 2022 Datacenter (Build 20348.2402)",
			Version: "21H2", Kernel: "Build 20348.2402", Arch: "amd64", Hostname: "DEMO-SRV-01",
			User: `DEMO\Administrator`, IsAdmin: true, Desktop: "Windows Server 会话", Session: "Console",
			CPUModel: "Intel(R) Xeon(R) Platinum 8369B CPU @ 2.90GHz", Cores: 8, MemTotal: 16 << 30,
			ConfigDir: `C:\Users\demo\AppData\Roaming\Vigil`,
		},
		mem:    platform.MemInfo{Total: 16 << 30, Available: 9_500 << 20, Cached: 2_100 << 20, SwapTotal: 20 << 30, SwapFree: 14 << 30},
		cpu:    23.4,
		load1:  0,
		vols:   []platform.Volume{{Mount: `C:\`, Label: "System", FS: "NTFS", Total: 200 << 30, Free: 76 << 30}, {Mount: `D:\`, Label: "Data", FS: "NTFS", Total: 500 << 30, Free: 320 << 30}},
		advice: "当前以管理员权限运行：系统级优化与清理全部可用。所有注册表改动都会先备份原值，可随时关闭开关还原。",
		diag: []platform.DiagItem{
			{Name: "内存 / CPU 采样", OK: true, Detail: "GlobalMemoryStatusEx + GetSystemTimes"},
			{Name: "内存整理", OK: true, Detail: "EmptyWorkingSet 逐进程整理工作集"},
			{Name: "电源计划 / 休眠", OK: true, Detail: "powercfg 可用"},
			{Name: "系统托盘", OK: true, Detail: "NSGo 原生系统托盘"},
		},
		junk: []platform.JunkCategory{
			{ID: "wintemp", Title: "系统与用户临时文件", Desc: "临时目录里的残留文件", Bytes: 120 << 20, Files: 240, Cleanable: true},
			{ID: "recycle", Title: "回收站", Desc: "已删除但仍在回收站里的文件", Bytes: 48 << 20, Files: 12, Cleanable: true},
			{ID: "browsers", Title: "浏览器缓存（Edge / Chrome / Firefox）", Desc: "网页缓存与 GPU 缓存", Bytes: 300 << 20, Files: 1200, Cleanable: true},
			{ID: "wu", Title: "Windows 更新下载缓存", Desc: "已下载的更新安装包", Bytes: 900 << 20, Files: 30, Cleanable: false, NeedsAdmin: true, Note: "需要管理员权限：当前仅统计大小，以管理员身份运行后可清理"},
		},
		procs: []platform.ProcInfo{
			{PID: 4300, Name: "sqlservr.exe", Cmd: "sqlservr.exe", User: `NT SERVICE\MSSQLSERVER`, Mem: 1_400 << 20, Protected: true, Reason: "系统关键进程"},
			{PID: 8124, Name: "python.exe", Cmd: `C:\Python312\python.exe -m http.server`, User: `DEMO\Administrator`, Mem: 320 << 20, Killable: true},
			{PID: 999, Name: "node.exe", Cmd: "node worker.js", User: `DEMO\Administrator`, Mem: 180 << 20, Killable: true},
			{PID: 1200, Name: "notepad.exe", Cmd: "notepad.exe C:\\tmp\\readme.txt", User: `DEMO\Administrator`, Mem: 24 << 20, Killable: true},
		},
		autos: []platform.AutoItem{
			{ID: "run:hkcu:OneDrive", Name: "OneDrive", Cmd: `"C:\Program Files\Microsoft OneDrive\OneDrive.exe" /background`, Source: "当前用户 · 注册表 Run", Location: `Software\Microsoft\Windows\CurrentVersion\Run`, Enabled: true, Kind: "run:hkcu", Key: "OneDrive"},
			{ID: "run:hklm:BackupAgent", Name: "BackupAgent", Cmd: `C:\Program Files\Backup\agent.exe --silent`, Source: "所有用户 · 注册表 Run", Location: `Software\Microsoft\Windows\CurrentVersion\Run`, Enabled: true, NeedsAdmin: true, Kind: "run:hklm", Key: "BackupAgent"},
		},
	}
	for _, t := range []struct {
		id, title, desc, cat, scope string
		needsAdmin, session, avail  bool
		on                          bool
		detail                      string
	}{
		{"keepawake", "演示模式：阻止息屏与休眠", "演示、投屏、长时间下载时保持屏幕常亮", "性能与电源", "仅当前会话", false, true, true, false, ""},
		{"visual", "关闭透明效果与窗口动画", "把性能选项调为「调整为最佳性能」", "显示与交互", "持久生效", false, false, true, false, ""},
		{"longPaths", "启用长路径支持（>260 字符）", "允许超过 260 个字符的路径", "系统与网络", "持久生效", true, false, true, false, ""},
		{"dwt", "打字时防触摸板误触", "键盘输入时自动忽略触摸板", "显示与交互", "仅当前会话", false, false, false, false, "未检测到触摸板"},
	} {
		id, title, desc, cat, scope := t.id, t.title, t.desc, t.cat, t.scope
		needsAdmin, session, avail := t.needsAdmin, t.session, t.avail
		ft := &fakeTweak{detail: t.detail}
		ft.t = platform.Tweak{
			ID: id, Title: title, Desc: desc, Category: cat, Scope: scope,
			NeedsAdmin: needsAdmin, Session: session, Available: avail, Unavail: t.detail,
			Read: func() (bool, string) {
				f.mu.Lock()
				defer f.mu.Unlock()
				if ft.on {
					return true, "已生效：" + title
				}
				return false, "将启用：" + title
			},
			Set: func(on bool) error {
				f.mu.Lock()
				gate := ft.gate
				f.mu.Unlock()
				if gate != nil {
					<-gate
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				ft.on = on
				ft.detail = ""
				f.tweakSets = append(f.tweakSets, fmt.Sprintf("%s=%v", id, on))
				return nil
			},
		}
		f.tweaks = append(f.tweaks, ft)
	}
	return f
}

func (f *fakeSystem) Info() platform.Info           { return f.info }
func (f *fakeSystem) SampleInterval() time.Duration { return 100 * time.Millisecond }
func (f *fakeSystem) Close()                        {}
func (f *fakeSystem) Advice() string                { return f.advice }
func (f *fakeSystem) Load1() float64                { return f.load1 }
func (f *fakeSystem) CPU() float64                  { return f.cpu }
func (f *fakeSystem) Mem() platform.MemInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mem
}
func (f *fakeSystem) Volumes() []platform.Volume {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]platform.Volume{}, f.vols...)
}
func (f *fakeSystem) Tweaks() []platform.Tweak {
	out := make([]platform.Tweak, 0, len(f.tweaks))
	for _, ft := range f.tweaks {
		out = append(out, ft.t)
	}
	return out
}
func (f *fakeSystem) ScanJunk(progress platform.Progress) []platform.JunkCategory {
	f.mu.Lock()
	f.scanCalls++
	junk := append([]platform.JunkCategory{}, f.junk...)
	f.mu.Unlock()
	for i, it := range junk {
		if progress != nil {
			progress(i, len(junk), it.Title)
		}
	}
	if progress != nil {
		progress(len(junk), len(junk), "")
	}
	return junk
}
func (f *fakeSystem) CleanJunk(ids []string, progress platform.Progress) platform.CleanResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleanCalls = append(f.cleanCalls, append([]string{}, ids...))
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var res platform.CleanResult
	var keep []platform.JunkCategory
	for _, c := range f.junk {
		if want[c.ID] && c.Cleanable {
			res.Freed += c.Bytes
			res.Removed += c.Files
			continue
		}
		keep = append(keep, c)
	}
	f.junk = keep
	return res
}
func (f *fakeSystem) CleanMemory() (platform.MemCleanResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.memCalls++
	before := f.mem.Available
	f.mem.Available += 800 << 20
	if f.mem.Available > f.mem.Total {
		f.mem.Available = f.mem.Total
	}
	return platform.MemCleanResult{BeforeAvail: before, AfterAvail: f.mem.Available, Released: f.mem.Available - before, Processes: 12, Detail: "已整理 12 个进程的工作集"}, nil
}
func (f *fakeSystem) Processes(excludes []string) []platform.ProcInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	ex := map[string]bool{}
	for _, e := range excludes {
		ex[e] = true
	}
	out := make([]platform.ProcInfo, 0, len(f.procs))
	for _, p := range f.procs {
		pp := p
		if ex[pp.Name] && !pp.Protected {
			pp.Excluded = true
			pp.Killable = false
			pp.Reason = "已在排除名单"
		}
		out = append(out, pp)
	}
	return out
}
func (f *fakeSystem) Kill(pid int, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kills = append(f.kills, fmt.Sprintf("%d:%v", pid, force))
	if pid == 999 && !force {
		return platform.ErrStillAlive
	}
	for i, p := range f.procs {
		if p.PID == pid {
			if p.Protected {
				return errors.New("保护进程")
			}
			f.procs = append(f.procs[:i], f.procs[i+1:]...)
			return nil
		}
	}
	return errors.New("进程已经不存在")
}
func (f *fakeSystem) Autostart() []platform.AutoItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]platform.AutoItem{}, f.autos...)
}
func (f *fakeSystem) SetAutostart(item platform.AutoItem, enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoCalls = append(f.autoCalls, fmt.Sprintf("%s=%v", item.ID, enabled))
	for i := range f.autos {
		if f.autos[i].ID == item.ID {
			f.autos[i].Enabled = enabled
			return nil
		}
	}
	f.autos = append(f.autos, platform.AutoItem{ID: item.ID, Name: item.Name, Enabled: enabled, Kind: item.Kind, Key: item.Key})
	return nil
}
func (f *fakeSystem) Diagnostics() []platform.DiagItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]platform.DiagItem{}, f.diag...)
}

type fakeSnapshot struct {
	memCalls   int
	scanCalls  int
	kills      []string
	tweakSets  []string
	autoCalls  []string
	cleanCalls [][]string
}

func (f *fakeSystem) snapshot() fakeSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeSnapshot{
		memCalls: f.memCalls, scanCalls: f.scanCalls,
		kills: append([]string{}, f.kills...), tweakSets: append([]string{}, f.tweakSets...),
		autoCalls: append([]string{}, f.autoCalls...), cleanCalls: append([][]string{}, f.cleanCalls...),
	}
}

// armGate makes the next Set call for id block until the returned channel is
// closed, so tests can assert the optimistic UI update happens immediately.
func (f *fakeSystem) armGate(id string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan struct{})
	for _, ft := range f.tweaks {
		if ft.t.ID == id {
			ft.gate = ch
		}
	}
	return ch
}
