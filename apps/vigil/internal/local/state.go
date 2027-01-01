package local

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-ui/pkg/alertdialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo-ui/pkg/toast"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

// TweakView is a platform tweak plus its current live state.
type TweakView struct {
	platform.Tweak
	On     bool
	Detail string
}

// appSettings is the JSON persisted in <config>/settings.json.
type appSettings struct {
	Dark          bool     `json:"dark"`
	Page          string   `json:"page"`
	AutoCleanMin  int      `json:"autoCleanMin"`
	LastCleanUnix int64    `json:"lastCleanUnix"`
	Excludes      []string `json:"excludes"`
}

// Store holds every signal of the client and runs the background workers.
// Signals are written on the engine goroutine only; goroutines hand results
// back through s.post (cx.Post).
type Store struct {
	cx         *core.Scope
	app        *core.Scope
	sys        platform.System
	info       platform.Info
	cfgDir     string
	settings   appSettings
	settingsMu sync.Mutex
	logf       func(string, ...any)
	onNavigate func(string)

	dark        *core.Signal[bool]
	page        *core.Signal[string]
	pageScroll  core.Ref
	frameStored *core.Persisted[core.WindowFrame]
	maxStored   *core.Persisted[bool]

	// live metrics
	mem     *core.Signal[platform.MemInfo]
	cpu     *core.Signal[float64]
	load1   *core.Signal[float64]
	histMem *core.Signal[[]float64]
	histCPU *core.Signal[[]float64]
	volumes *core.Signal[[]platform.Volume]

	// tweaks
	tweaks      *core.Signal[[]TweakView]
	tweakBusy   *core.Signal[string]
	tweakFilter *core.Signal[string]
	rawTweaks   map[string]platform.Tweak

	// memory cleanup
	memBusy       *core.Signal[bool]
	lastCleanUnix *core.Signal[int64]
	cleanNotice   *core.Signal[string]
	autoCleanMin  *core.Signal[int]
	nextCleanUnix *core.Signal[int64]

	// junk
	junk         *core.Signal[[]platform.JunkCategory]
	junkSel      *core.Signal[map[string]bool]
	junkScanning *core.Signal[bool]
	junkCleaning *core.Signal[bool]
	junkScanned  *core.Signal[bool]
	junkProgress *core.Signal[float64]
	junkPhase    *core.Signal[string]
	junkResult   *core.Signal[string]
	junkFreed    *core.Signal[int64]
	junkRemoved  *core.Signal[int]
	junkAt       *core.Signal[int64]

	// processes
	procs      *core.Signal[[]platform.ProcInfo]
	procFilter *core.Signal[string]
	procBusy   *core.Signal[int]
	procLoaded *core.Signal[bool]
	forcePID   *core.Signal[int]
	excludes   *core.Signal[[]string]

	// autostart
	autos    *core.Signal[[]platform.AutoItem]
	autoBusy *core.Signal[string]

	// diagnostics
	diag   *core.Signal[[]platform.DiagItem]
	advice *core.Signal[string]

	// ui
	toasts   *toast.Manager
	confirm  *alertdialog.Confirmer
	tray     *desktop.Tray
	window   *desktop.Window
	quitting bool
	lastTip  string

	// in-flight guards
	procsBusy    atomic.Bool
	junkScanBusy atomic.Bool
}

func newStore(cx, app *core.Scope, sys platform.System, cfgDir string, logf func(string, ...any)) *Store {
	frameStored := core.NewPersisted(app, "local.window.frame", core.WindowFrame{}, core.PersistOptions{})
	maxStored := core.NewPersisted(app, "local.window.maximized", false, core.PersistOptions{})
	s := &Store{
		cx:          cx,
		app:         app,
		sys:         sys,
		info:        sys.Info(),
		cfgDir:      cfgDir,
		settings:    loadAppSettings(cfgDir),
		logf:        logf,
		frameStored: frameStored,
		maxStored:   maxStored,

		dark:          core.NewSignal(cx, true),
		page:          core.NewSignal(cx, "overview"),
		mem:           core.NewSignalFunc(cx, platform.MemInfo{}, nil),
		cpu:           core.NewSignal(cx, 0.0),
		load1:         core.NewSignal(cx, 0.0),
		histMem:       core.NewSignalFunc[[]float64](cx, nil, nil),
		histCPU:       core.NewSignalFunc[[]float64](cx, nil, nil),
		volumes:       core.NewSignalFunc[[]platform.Volume](cx, nil, nil),
		tweaks:        core.NewSignalFunc[[]TweakView](cx, nil, nil),
		tweakBusy:     core.NewSignal(cx, ""),
		tweakFilter:   core.NewSignal(cx, "all"),
		memBusy:       core.NewSignal(cx, false),
		lastCleanUnix: core.NewSignal(cx, int64(0)),
		cleanNotice:   core.NewSignal(cx, ""),
		autoCleanMin:  core.NewSignal(cx, 0),
		nextCleanUnix: core.NewSignal(cx, int64(0)),
		junk:          core.NewSignalFunc[[]platform.JunkCategory](cx, nil, nil),
		junkSel:       core.NewSignalFunc[map[string]bool](cx, map[string]bool{}, nil),
		junkScanning:  core.NewSignal(cx, false),
		junkCleaning:  core.NewSignal(cx, false),
		junkScanned:   core.NewSignal(cx, false),
		junkProgress:  core.NewSignal(cx, 0.0),
		junkPhase:     core.NewSignal(cx, ""),
		junkResult:    core.NewSignal(cx, ""),
		junkFreed:     core.NewSignal(cx, int64(0)),
		junkRemoved:   core.NewSignal(cx, 0),
		junkAt:        core.NewSignal(cx, int64(0)),
		procs:         core.NewSignalFunc[[]platform.ProcInfo](cx, nil, nil),
		procFilter:    core.NewSignal(cx, ""),
		procBusy:      core.NewSignal(cx, 0),
		procLoaded:    core.NewSignal(cx, false),
		forcePID:      core.NewSignal(cx, 0),
		excludes:      core.NewSignalFunc[[]string](cx, nil, nil),
		autos:         core.NewSignalFunc[[]platform.AutoItem](cx, nil, nil),
		autoBusy:      core.NewSignal(cx, ""),
		diag:          core.NewSignalFunc[[]platform.DiagItem](cx, nil, nil),
		advice:        core.NewSignal(cx, ""),
		toasts:        toast.NewManager(cx),
		confirm:       alertdialog.NewConfirmer(cx),
	}
	s.dark.Set(s.settings.Dark)
	if s.settings.Page != "" {
		s.page.Set(s.settings.Page)
	}
	s.autoCleanMin.Set(s.settings.AutoCleanMin)
	s.lastCleanUnix.Set(s.settings.LastCleanUnix)
	ex := s.settings.Excludes
	if ex == nil {
		ex = []string{}
	}
	s.excludes.Set(ex)
	return s
}

func settingsPath(cfgDir string) string { return filepath.Join(cfgDir, "settings.json") }

func loadAppSettings(cfgDir string) appSettings {
	st := appSettings{Dark: true, Page: "overview", Excludes: []string{}}
	if b, err := os.ReadFile(settingsPath(cfgDir)); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &st)
	}
	if st.Excludes == nil {
		st.Excludes = []string{}
	}
	switch st.Page {
	case "overview", "tweaks", "clean", "processes", "autostart", "diag":
	default:
		st.Page = "overview"
	}
	return st
}

func (s *Store) saveSettings() {
	s.settingsMu.Lock()
	st := s.settings
	s.settingsMu.Unlock()
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(s.cfgDir, 0o755)
	tmp := settingsPath(s.cfgDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, settingsPath(s.cfgDir))
}

func (s *Store) post(fn func()) {
	if s.cx.Disposed() {
		return
	}
	s.cx.Post(fn)
}

func (s *Store) toastOK(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeSuccess})
}

func (s *Store) toastErr(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeError})
}

func (s *Store) toastInfo(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeInfo})
}

// bootstrap restores data and starts the workers.
func (s *Store) bootstrap() {
	s.refreshTweaks()
	s.volumes.Set(s.sys.Volumes())
	s.diag.Set(s.sys.Diagnostics())
	s.advice.Set(s.sys.Advice())
	s.loadAutos()
	s.loadProcs()

	// Seed memory history with one sample so charts start right away.
	mem := s.sys.Mem()
	s.mem.Set(mem)
	s.histMem.Set([]float64{mem.UsedFraction() * 100})
	s.histCPU.Set([]float64{0})

	s.startSampler()
	s.scheduleAutoClean()
	s.startAutoCleanLoop()
	// Show the last scan result instantly; refresh it in the background.
	if cats, ts, ok := loadJunkCache(s.cfgDir); ok {
		s.junk.Set(cats)
		s.junkScanned.Set(true)
		s.junkAt.Set(ts)
		sel := map[string]bool{}
		for _, c := range cats {
			if c.Cleanable {
				sel[c.ID] = true
			}
		}
		s.junkSel.Set(sel)
	}
	go func() {
		// Initial junk scan in the background so the overview shows real numbers.
		time.Sleep(600 * time.Millisecond)
		s.post(func() { s.scanJunk(true) })
	}()
}

func appendCapped(in []float64, v float64, max int) []float64 {
	out := make([]float64, 0, len(in)+1)
	out = append(out, in...)
	out = append(out, v)
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

func (s *Store) startSampler() {
	var tick func()
	tick = func() {
		s.cx.AfterFunc(s.sys.SampleInterval(), func() {
			mem := s.sys.Mem()
			cpu := s.sys.CPU()
			load := s.sys.Load1()
			s.mem.Set(mem)
			s.cpu.Set(cpu)
			s.load1.Set(load)
			s.histMem.Set(appendCapped(s.histMem.GetUntracked(), mem.UsedFraction()*100, 60))
			s.histCPU.Set(appendCapped(s.histCPU.GetUntracked(), cpu, 60))
			s.scheduleAutoClean() // keeps "next run" accurate after a manual clean
			tick()
		})
	}
	tick()
}

// ---- tweaks ----

func (s *Store) refreshTweaks() {
	raw := s.sys.Tweaks()
	s.rawTweaks = make(map[string]platform.Tweak, len(raw))
	views := make([]TweakView, 0, len(raw))
	for _, t := range raw {
		s.rawTweaks[t.ID] = t
		v := TweakView{Tweak: t}
		if t.Available && t.Read != nil {
			v.On, v.Detail = t.Read()
		} else {
			v.Detail = t.Unavail
		}
		views = append(views, v)
	}
	s.tweaks.Set(views)
}

func (s *Store) tweakView(id string) (TweakView, bool) {
	for _, v := range s.tweaks.GetUntracked() {
		if v.ID == id {
			return v, true
		}
	}
	return TweakView{}, false
}

func (s *Store) enabledTweakCount() int {
	n := 0
	for _, v := range s.tweaks.GetUntracked() {
		if v.Available && v.On {
			n++
		}
	}
	return n
}

func (s *Store) toggleTweak(id string, on bool) {
	t, ok := s.rawTweaks[id]
	if !ok || !t.Available {
		return
	}
	if s.tweakBusy.GetUntracked() != "" {
		s.toastInfo("请稍候", "上一个优化项还在处理中")
		return
	}
	s.tweakBusy.Set(id)
	// Optimistic update: flip the switch instantly, then reconcile with the
	// real system state once the (possibly slow) apply finishes.
	s.setTweakOptimistic(id, on)
	go func() {
		err := t.Set(on)
		s.post(func() {
			s.tweakBusy.Set("")
			s.refreshTweaks()
			if err != nil {
				s.toastErr("操作没成功", err.Error())
				return
			}
			v, _ := s.tweakView(id)
			if on {
				s.toastOK("已开启："+t.Title, v.Detail)
			} else {
				s.toastInfo("已还原："+t.Title, v.Detail)
			}
		})
	}()
}

// setTweakOptimistic updates one tweak's On/detail immediately so the switch
// and the header counters react on the same frame as the click.
func (s *Store) setTweakOptimistic(id string, on bool) {
	cur := s.tweaks.GetUntracked()
	next := make([]TweakView, len(cur))
	copy(next, cur)
	for i := range next {
		if next[i].ID == id && next[i].Available {
			next[i].On = on
			if on {
				next[i].Detail = "正在应用更改…"
			} else {
				next[i].Detail = "正在还原原值…"
			}
		}
	}
	s.tweaks.Set(next)
}

// ---- memory cleanup ----

func (s *Store) scheduleAutoClean() {
	min := s.autoCleanMin.GetUntracked()
	if min <= 0 {
		if s.nextCleanUnix.GetUntracked() != 0 {
			s.nextCleanUnix.Set(0)
		}
		return
	}
	now := time.Now()
	interval := time.Duration(min) * time.Minute
	next := now.Add(interval)
	if last := s.lastCleanUnix.GetUntracked(); last > 0 {
		cand := time.Unix(last, 0).Add(interval)
		switch {
		case cand.After(now):
			next = cand
		case cand.Before(now.Add(-time.Minute)):
			// Stale last-clean (app was closed): run after a short grace period.
			next = now.Add(45 * time.Second)
		}
	}
	if cur := s.nextCleanUnix.GetUntracked(); cur != 0 && cur <= next.Unix()+2 && cur >= now.Unix() {
		return
	}
	s.nextCleanUnix.Set(next.Unix())
}

func (s *Store) startAutoCleanLoop() {
	var loop func()
	loop = func() {
		s.cx.AfterFunc(10*time.Second, func() {
			nxt := s.nextCleanUnix.GetUntracked()
			if s.autoCleanMin.GetUntracked() > 0 && nxt > 0 && time.Now().Unix() >= nxt && !s.memBusy.GetUntracked() {
				s.runCleanMemory(true, "自动清理")
			}
			loop()
		})
	}
	loop()
}

func (s *Store) toggleAutoClean(min int) {
	s.autoCleanMin.Set(min)
	s.settingsMu.Lock()
	s.settings.AutoCleanMin = min
	s.settingsMu.Unlock()
	s.saveSettings()
	s.scheduleAutoClean()
	if min <= 0 {
		s.toastInfo("自动清理已关闭", "仍可随时点击「立即整理内存」")
	} else {
		s.toastOK(fmt.Sprintf("每 %d 分钟自动整理", min), "常驻托盘期间会在后台按间隔整理内存")
	}
}

func (s *Store) runCleanMemory(auto bool, trigger string) {
	if s.memBusy.GetUntracked() {
		return
	}
	s.memBusy.Set(true)
	go func() {
		res, err := s.sys.CleanMemory()
		s.post(func() {
			s.memBusy.Set(false)
			if err != nil {
				s.cleanNotice.Set("清理失败：" + err.Error())
				if !auto {
					s.toastErr("内存整理失败", err.Error())
				}
				return
			}
			now := time.Now()
			s.lastCleanUnix.Set(now.Unix())
			s.settingsMu.Lock()
			s.settings.LastCleanUnix = now.Unix()
			s.settingsMu.Unlock()
			s.saveSettings()
			s.scheduleAutoClean()
			s.mem.Set(s.sys.Mem())
			notice := fmt.Sprintf("%s：%s，可用内存 %s → %s", trigger, res.Detail, fmtBytes(res.BeforeAvail), fmtBytes(res.AfterAvail))
			if res.Released > 0 {
				notice += "（+" + fmtBytes(res.Released) + "）"
			}
			s.cleanNotice.Set(notice)
			if auto {
				s.toastInfo("自动内存整理完成", notice)
			} else {
				s.toastOK("内存整理完成", notice)
			}
		})
	}()
}

// ---- junk ----

func (s *Store) scanJunk(silent bool) {
	if !s.junkScanBusy.CompareAndSwap(false, true) {
		return
	}
	s.junkScanning.Set(true)
	s.junkProgress.Set(0)
	s.junkPhase.Set("准备扫描…")
	go func() {
		cats := s.sys.ScanJunk(func(done, total int, cur string) {
			p := 0.0
			if total > 0 {
				p = float64(done) / float64(total)
			}
			s.post(func() {
				s.junkProgress.Set(p)
				if cur != "" {
					s.junkPhase.Set("正在扫描：" + cur)
				}
			})
		})
		s.post(func() {
			nowUnix := time.Now().Unix()
			s.junk.Set(cats)
			s.junkScanned.Set(true)
			s.junkAt.Set(nowUnix)
			s.junkScanning.Set(false)
			s.junkPhase.Set("")
			saveJunkCache(s.cfgDir, cats, nowUnix)
			prev := s.junkSel.GetUntracked()
			sel := map[string]bool{}
			var cleanable int64
			for _, c := range cats {
				if !c.Cleanable {
					continue
				}
				cleanable += c.Bytes
				if v, ok := prev[c.ID]; ok {
					sel[c.ID] = v
				} else {
					sel[c.ID] = true
				}
			}
			s.junkSel.Set(sel)
			s.junkScanBusy.Store(false)
			if !silent {
				s.toastOK("扫描完成", fmt.Sprintf("共发现 %s 可清理空间", fmtBytes(cleanable)))
			}
		})
	}()
}

func (s *Store) selectedJunk() (ids []string, bytes int64, files int) {
	sel := s.junkSel.GetUntracked()
	for _, c := range s.junk.GetUntracked() {
		if c.Cleanable && sel[c.ID] {
			ids = append(ids, c.ID)
			bytes += c.Bytes
			files += c.Files
		}
	}
	return
}

func (s *Store) askCleanJunk() {
	if s.junkCleaning.GetUntracked() {
		return
	}
	if s.junkScanning.GetUntracked() {
		s.toastInfo("正在扫描", "等扫描完成后再清理")
		return
	}
	if !s.junkScanned.GetUntracked() {
		s.scanJunk(false)
		return
	}
	ids, bytes, files := s.selectedJunk()
	if len(ids) == 0 {
		s.toastInfo("没有选择可清理项", "请先勾选要清理的垃圾类别")
		return
	}
	s.confirm.Confirm(alertdialog.Request{
		Title:        "清理所选垃圾？",
		Description:  fmt.Sprintf("将删除 %d 类共 %s（%d 个文件），清理后不可恢复；回收站与各类缓存会在需要时自动重建。", len(ids), fmtBytes(bytes), files),
		ConfirmLabel: "立即清理",
		CancelLabel:  "取消",
		OnConfirm: func(_ *primitive.Details, done func(error)) {
			done(nil)
			s.runCleanJunk(ids)
		},
	}, func(bool) {})
}

func (s *Store) runCleanJunk(ids []string) {
	if s.junkCleaning.GetUntracked() {
		return
	}
	s.junkCleaning.Set(true)
	s.junkProgress.Set(0)
	s.junkPhase.Set("准备清理…")
	go func() {
		res := s.sys.CleanJunk(ids, func(done, total int, cur string) {
			p := 0.0
			if total > 0 {
				p = float64(done) / float64(total)
			}
			s.post(func() {
				s.junkProgress.Set(p)
				if cur != "" {
					s.junkPhase.Set("正在清理：" + cur)
				}
			})
		})
		s.post(func() {
			s.junkCleaning.Set(false)
			s.junkProgress.Set(1)
			s.junkPhase.Set("")
			s.junkFreed.Set(res.Freed)
			s.junkRemoved.Set(res.Removed)
			msg := fmt.Sprintf("释放 %s，删除 %d 个文件", fmtBytes(res.Freed), res.Removed)
			if len(res.Errors) > 0 {
				msg += fmt.Sprintf("，%d 项无法删除（可能正被占用）", len(res.Errors))
			}
			s.junkResult.Set(msg)
			if res.Freed > 0 || res.Removed > 0 {
				s.toastOK("清理完成", msg)
			} else {
				s.toastInfo("清理完成", msg)
			}
			s.scanJunk(true)
		})
	}()
}

func (s *Store) setJunkSel(id string, on bool) {
	sel := s.junkSel.GetUntracked()
	next := make(map[string]bool, len(sel)+1)
	for k, v := range sel {
		next[k] = v
	}
	next[id] = on
	s.junkSel.Set(next)
}

func (s *Store) setAllJunkSel(on bool) {
	sel := map[string]bool{}
	for _, c := range s.junk.GetUntracked() {
		if c.Cleanable {
			sel[c.ID] = on
		}
	}
	s.junkSel.Set(sel)
}

// ---- processes ----

func (s *Store) loadProcs() {
	if !s.procsBusy.CompareAndSwap(false, true) {
		return
	}
	ex := append([]string{}, s.excludes.GetUntracked()...)
	go func() {
		list := s.sys.Processes(ex)
		s.post(func() {
			s.procs.Set(list)
			s.procLoaded.Set(true)
			s.procsBusy.Store(false)
		})
	}()
}

func (s *Store) askKill(p platform.ProcInfo) {
	if p.Protected {
		s.toastInfo("受保护的进程", p.Reason)
		return
	}
	force := s.forcePID.GetUntracked() == p.PID
	title := fmt.Sprintf("结束进程 %s（PID %d）？", p.Name, p.PID)
	desc := "将先尝试正常结束进程，让它可以保存数据后退出；系统关键进程与当前程序受保护。"
	label := "结束进程"
	if force {
		title = fmt.Sprintf("强制结束进程 %s（PID %d）？", p.Name, p.PID)
		desc = "正常结束未成功，将强制终止该进程，未保存的数据可能丢失。"
		label = "强制结束"
	}
	s.confirm.Confirm(alertdialog.Request{
		Title:        title,
		Description:  desc,
		ConfirmLabel: label,
		CancelLabel:  "取消",
		OnConfirm: func(_ *primitive.Details, done func(error)) {
			done(nil)
			s.killProc(p, force)
		},
	}, func(bool) {})
}

func (s *Store) killProc(p platform.ProcInfo, force bool) {
	if s.procBusy.GetUntracked() != 0 {
		return
	}
	s.procBusy.Set(p.PID)
	go func() {
		err := s.sys.Kill(p.PID, force)
		s.post(func() {
			s.procBusy.Set(0)
			switch {
			case err == nil:
				s.forcePID.Set(0)
				s.toastOK("已结束进程", fmt.Sprintf("%s（PID %d）", p.Name, p.PID))
			case errors.Is(err, platform.ErrStillAlive):
				s.forcePID.Set(p.PID)
				s.toastInfo("已发送结束请求", fmt.Sprintf("%s 未在宽限期内退出，可点击「强制结束」", p.Name))
			default:
				s.toastErr("结束进程失败", err.Error())
			}
			s.loadProcs()
		})
	}()
}

func (s *Store) hasExclude(name string) bool {
	for _, e := range s.excludes.GetUntracked() {
		if strings.EqualFold(e, name) {
			return true
		}
	}
	return false
}

func (s *Store) addExclude(name string) {
	name = strings.TrimSpace(name)
	if name == "" || s.hasExclude(name) {
		return
	}
	next := append(append([]string{}, s.excludes.GetUntracked()...), name)
	s.applyExcludes(next)
	s.toastInfo("已加入排除名单", name+" 不会被本工具结束")
}

func (s *Store) removeExclude(name string) {
	var next []string
	for _, e := range s.excludes.GetUntracked() {
		if !strings.EqualFold(e, name) {
			next = append(next, e)
		}
	}
	if next == nil {
		next = []string{}
	}
	s.applyExcludes(next)
}

func (s *Store) applyExcludes(next []string) {
	s.excludes.Set(next)
	s.settingsMu.Lock()
	s.settings.Excludes = next
	s.settingsMu.Unlock()
	s.saveSettings()
	if s.forcePID.GetUntracked() != 0 {
		s.forcePID.Set(0)
	}
	s.loadProcs()
}

// ---- autostart ----

func (s *Store) loadAutos() {
	go func() {
		items := s.sys.Autostart()
		s.post(func() { s.autos.Set(items) })
	}()
}

func (s *Store) toggleAuto(it platform.AutoItem, on bool) {
	if s.autoBusy.GetUntracked() != "" {
		return
	}
	s.autoBusy.Set(it.ID)
	go func() {
		err := s.sys.SetAutostart(it, on)
		s.post(func() {
			s.autoBusy.Set("")
			if err != nil {
				s.toastErr("修改开机自启失败", err.Error())
				s.loadAutos()
				return
			}
			if on {
				s.toastOK("已允许开机自启", it.Name)
			} else {
				s.toastInfo("已禁止开机自启", it.Name)
			}
			s.loadAutos()
		})
	}()
}

// ---- navigation / theme / refresh ----

func (s *Store) setPage(page string) {
	if s.page.GetUntracked() == page {
		return
	}
	s.page.Set(page)
	if s.onNavigate != nil {
		s.onNavigate(page)
	}
	s.settingsMu.Lock()
	s.settings.Page = page
	s.settingsMu.Unlock()
	s.saveSettings()
	switch page {
	case "processes":
		s.loadProcs()
	case "autostart":
		s.loadAutos()
	case "tweaks":
		s.refreshTweaks()
	case "diag":
		s.diag.Set(s.sys.Diagnostics())
		s.advice.Set(s.sys.Advice())
	case "clean":
		s.volumes.Set(s.sys.Volumes())
	}
}

func (s *Store) toggleDark() {
	dark := !s.dark.GetUntracked()
	s.dark.Set(dark)
	s.settingsMu.Lock()
	s.settings.Dark = dark
	s.settingsMu.Unlock()
	s.saveSettings()
}

func (s *Store) refreshAll() {
	s.refreshTweaks()
	s.volumes.Set(s.sys.Volumes())
	s.diag.Set(s.sys.Diagnostics())
	s.advice.Set(s.sys.Advice())
	s.mem.Set(s.sys.Mem())
	s.loadProcs()
	s.loadAutos()
	if s.page.GetUntracked() == "clean" {
		s.scanJunk(false)
	}
}

// ---- junk scan cache ----

type junkCacheFile struct {
	SavedAt    int64                   `json:"savedAt"`
	Categories []platform.JunkCategory `json:"categories"`
}

func loadJunkCache(cfgDir string) ([]platform.JunkCategory, int64, bool) {
	b, err := os.ReadFile(filepath.Join(cfgDir, "junk-cache.json"))
	if err != nil || len(b) == 0 {
		return nil, 0, false
	}
	var f junkCacheFile
	if json.Unmarshal(b, &f) != nil || len(f.Categories) == 0 {
		return nil, 0, false
	}
	// Ignore very old caches (older than 7 days).
	if f.SavedAt <= 0 || time.Since(time.Unix(f.SavedAt, 0)) > 7*24*time.Hour {
		return nil, 0, false
	}
	return f.Categories, f.SavedAt, true
}

func saveJunkCache(cfgDir string, cats []platform.JunkCategory, ts int64) {
	b, err := json.Marshal(junkCacheFile{SavedAt: ts, Categories: cats})
	if err != nil {
		return
	}
	tmp := filepath.Join(cfgDir, "junk-cache.json.tmp")
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(cfgDir, "junk-cache.json"))
}
