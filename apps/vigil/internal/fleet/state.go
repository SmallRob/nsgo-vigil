package fleet

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-ui/pkg/alertdialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/primitive"
	"github.com/nsgo-dev/nsgo-ui/pkg/toast"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// Store holds every signal of the client and runs the background loaders.
// Signals are written on the engine goroutine only; goroutines hand results
// back through cx.Post.
type Store struct {
	cx         *core.Scope
	app        *core.Scope
	api        *apiClient
	root       string
	logf       func(string, ...any)
	onNavigate func(string)

	// persisted preferences
	dark        *core.Signal[bool]
	darkStored  *core.Persisted[bool]
	pageStored  *core.Persisted[string]
	hostStored  *core.Persisted[string]
	frameStored *core.Persisted[core.WindowFrame]
	maxStored   *core.Persisted[bool]

	// connection
	connected  *core.Signal[bool]
	sseOK      *core.Signal[bool]
	lastUpdate *core.Signal[float64]
	latencyMs  *core.Signal[int64]
	errMsg     *core.Signal[string]
	loading    *core.Signal[bool]

	// hosts
	hosts       *core.Signal[[]HostRow]
	currentHost *core.Signal[string]
	remoteHosts *core.Signal[RemoteHostsResp]
	remoteBusy  *core.Signal[string] // short id being collected now
	hostID      *core.Signal[string] // "" = local / current

	// overview data
	overview    *core.Signal[Overview]
	hasOverview *core.Signal[bool]
	events      *core.Signal[[]EventItem]
	ports       *core.Signal[[]PortItem]
	settings    *core.Signal[Settings]
	hasSettings *core.Signal[bool]
	histCPU     *core.Signal[[]float64]
	histMem     *core.Signal[[]float64]
	histDisk    *core.Signal[[]float64]
	histNet     *core.Signal[[]float64]
	histHandle  *core.Signal[[]float64]

	// overview chart
	trendMetricKey *core.Signal[string] // mem_pct cpu_pct disk_pct net_recv_bps net_sent_bps
	trendWindow    *core.Signal[string] // 1h 6h 24h 7d
	series         *core.Signal[SeriesResp]
	seriesLoading  *core.Signal[bool]
	procSort       *core.Signal[string] // mem | cpu
	procFilter     *core.Signal[string]
	overviewTab    *core.Signal[string] // procs | apps | ports | events

	// realtime page
	rtPaused *core.Signal[bool]
	rt       *core.Signal[RealtimeResp]
	rtLoaded *core.Signal[bool]
	rtSort   *core.Signal[string] // cpu | mem | io_read | io_write | io
	rtFilter *core.Signal[string]

	// trends page
	trendDay     *core.Signal[string]
	trendMetric  *core.Signal[string] // cpu | mem
	peaks        *core.Signal[PeakMinutesResp]
	peaksLoading *core.Signal[bool]
	snapshots    *core.Signal[[]SnapshotSummary]
	snapOpen     *core.Signal[bool]
	snapLoading  *core.Signal[bool]
	snapDetail   *core.Signal[SnapshotDetail]

	// apps page
	appsRangeKey *core.Signal[string] // today | 7d | 30d | month | year
	appsRange    *core.Signal[AppsRangeResp]
	appsHourly   *core.Signal[AppsHourlyResp]
	appsCalendar *core.Signal[[]DaySeconds]
	appsLoading  *core.Signal[bool]

	// diagnostics page
	diagDays    *core.Signal[int]
	diag        *core.Signal[DiagnosticsResp]
	diagLoading *core.Signal[bool]
	nearOpen    *core.Signal[bool]
	nearTitle   *core.Signal[string]
	nearSnaps   *core.Signal[[]SnapshotSummary]
	nearLoading *core.Signal[bool]

	// ui
	page                *core.Signal[string]
	pageScroll          core.Ref
	toasts              *toast.Manager
	confirm             *alertdialog.Confirmer
	actionBusy          *core.Signal[string]
	settingsOpen        *core.Signal[bool]
	settingsOpenPending *core.Signal[bool]
	settingsTab         *core.Signal[string]
	settingsSaving      *core.Signal[bool]
	settingsErr         *core.Signal[string]

	// draft signals hold the settings form's values.
	draft     map[string]*core.Signal[string]
	draftBool map[string]*core.Signal[bool]

	tray     *desktop.Tray
	window   *desktop.Window
	quitting bool

	lastHistTs  float64
	lastTip     string
	lastHostTip string

	// in-flight guards
	ovBusy, evBusy, hostsBusy, seriesBusy  atomic.Bool
	remoteLoadBusy                         atomic.Bool
	loadSettingsBusy                       atomic.Bool
	rtBusy, trendsBusy, appsBusy, diagBusy atomic.Bool
	nearBusy, snapBusy, settingsBusy       atomic.Bool

	// page data revision counters are not needed: signals carry the data.
}

func newStore(cx, app *core.Scope, api *apiClient, root string, logf func(string, ...any)) *Store {
	darkStored := core.NewPersisted(app, "fleet.dark", true, core.PersistOptions{})
	pageStored := core.NewPersisted(app, "fleet.page", "overview", core.PersistOptions{})
	hostStored := core.NewPersisted(app, "fleet.host", "", core.PersistOptions{})
	frameStored := core.NewPersisted(app, "fleet.window.frame", core.WindowFrame{}, core.PersistOptions{})
	maxStored := core.NewPersisted(app, "fleet.window.maximized", false, core.PersistOptions{})
	s := &Store{
		cx:   cx,
		app:  app,
		api:  api,
		root: root,
		logf: logf,

		dark:        core.NewSignal(cx, darkStored.GetUntracked()),
		darkStored:  darkStored,
		pageStored:  pageStored,
		hostStored:  hostStored,
		frameStored: frameStored,
		maxStored:   maxStored,

		connected:  core.NewSignal(cx, false),
		sseOK:      core.NewSignal(cx, false),
		lastUpdate: core.NewSignal(cx, 0.0),
		latencyMs:  core.NewSignal(cx, int64(0)),
		errMsg:     core.NewSignal(cx, ""),
		loading:    core.NewSignal(cx, true),

		hosts:       core.NewSignalFunc[[]HostRow](cx, nil, nil),
		currentHost: core.NewSignal(cx, ""),
		remoteHosts: core.NewSignalFunc(cx, RemoteHostsResp{}, nil),
		remoteBusy:  core.NewSignal(cx, ""),
		hostID:      core.NewSignal(cx, ""),

		overview:    core.NewSignalFunc(cx, Overview{}, nil),
		hasOverview: core.NewSignal(cx, false),
		events:      core.NewSignalFunc[[]EventItem](cx, nil, nil),
		ports:       core.NewSignalFunc[[]PortItem](cx, nil, nil),
		settings:    core.NewSignal(cx, Settings{AutoGuard: true}),
		hasSettings: core.NewSignal(cx, false),
		histCPU:     core.NewSignalFunc[[]float64](cx, nil, nil),
		histMem:     core.NewSignalFunc[[]float64](cx, nil, nil),
		histDisk:    core.NewSignalFunc[[]float64](cx, nil, nil),
		histNet:     core.NewSignalFunc[[]float64](cx, nil, nil),
		histHandle:  core.NewSignalFunc[[]float64](cx, nil, nil),

		trendMetricKey: core.NewSignal(cx, "mem_pct"),
		trendWindow:    core.NewSignal(cx, "1h"),
		series:         core.NewSignalFunc(cx, SeriesResp{}, nil),
		seriesLoading:  core.NewSignal(cx, false),
		procSort:       core.NewSignal(cx, "mem"),
		procFilter:     core.NewSignal(cx, ""),
		overviewTab:    core.NewSignal(cx, "procs"),

		rtPaused: core.NewSignal(cx, false),
		rt:       core.NewSignalFunc(cx, RealtimeResp{}, nil),
		rtLoaded: core.NewSignal(cx, false),
		rtSort:   core.NewSignal(cx, "cpu"),
		rtFilter: core.NewSignal(cx, ""),

		trendDay:     core.NewSignal(cx, todayStr()),
		trendMetric:  core.NewSignal(cx, "cpu"),
		peaks:        core.NewSignalFunc(cx, PeakMinutesResp{}, nil),
		peaksLoading: core.NewSignal(cx, false),
		snapshots:    core.NewSignalFunc[[]SnapshotSummary](cx, nil, nil),
		snapOpen:     core.NewSignal(cx, false),
		snapLoading:  core.NewSignal(cx, false),
		snapDetail:   core.NewSignalFunc(cx, SnapshotDetail{}, nil),

		appsRangeKey: core.NewSignal(cx, "today"),
		appsRange:    core.NewSignalFunc(cx, AppsRangeResp{}, nil),
		appsHourly:   core.NewSignalFunc(cx, AppsHourlyResp{}, nil),
		appsCalendar: core.NewSignalFunc[[]DaySeconds](cx, nil, nil),
		appsLoading:  core.NewSignal(cx, false),

		diagDays:    core.NewSignal(cx, 7),
		diag:        core.NewSignalFunc(cx, DiagnosticsResp{}, nil),
		diagLoading: core.NewSignal(cx, false),
		nearOpen:    core.NewSignal(cx, false),
		nearTitle:   core.NewSignal(cx, ""),
		nearSnaps:   core.NewSignalFunc[[]SnapshotSummary](cx, nil, nil),
		nearLoading: core.NewSignal(cx, false),

		page:                core.NewSignal(cx, "overview"),
		toasts:              toast.NewManager(cx),
		confirm:             alertdialog.NewConfirmer(cx),
		actionBusy:          core.NewSignal(cx, ""),
		settingsOpen:        core.NewSignal(cx, false),
		settingsOpenPending: core.NewSignal(cx, false),
		settingsTab:         core.NewSignal(cx, "policy"),
		settingsSaving:      core.NewSignal(cx, false),
		settingsErr:         core.NewSignal(cx, ""),

		draft:     map[string]*core.Signal[string]{},
		draftBool: map[string]*core.Signal[bool]{},
	}
	for _, k := range draftKeys {
		s.draft[k] = core.NewSignal(cx, "")
	}
	for _, k := range draftFlagKeys {
		s.draftBool[k] = core.NewSignal(cx, false)
	}
	return s
}

// bootstrap restores preferences into signals and starts the workers.
func (s *Store) bootstrap() {
	startPage := s.pageStored.GetUntracked()
	if p := os.Getenv("VIGIL_PAGE"); p != "" {
		startPage = p
	}
	switch startPage {
	case "overview", "realtime", "trends", "apps", "diag":
		s.page.Set(startPage)
	}
	s.hostID.Set(s.hostStored.GetUntracked())

	// Page / host / filters drive loads.
	s.cx.Effect(func() {
		page := s.page.Get()
		host := s.hostID.Get()
		switch page {
		case "overview":
			s.loadOverview()
			s.loadEventsPorts()
			s.loadSeries()
		case "realtime":
			s.loadRealtime()
		case "trends":
			s.loadTrends()
		case "apps":
			s.loadApps()
		case "diag":
			s.loadDiag()
		}
		_ = host
	})
	s.cx.Effect(func() {
		// series follows its own controls
		_ = s.trendMetricKey.Get()
		_ = s.trendWindow.Get()
		if s.page.Get() == "overview" {
			s.loadSeries()
		}
	})
	s.cx.Effect(func() {
		// trends reload on day / metric change
		_ = s.trendDay.Get()
		_ = s.trendMetric.Get()
		if s.page.Get() == "trends" {
			s.loadTrends()
		}
	})
	s.cx.Effect(func() {
		_ = s.appsRangeKey.Get()
		if s.page.Get() == "apps" {
			s.loadApps()
		}
	})
	s.cx.Effect(func() {
		_ = s.diagDays.Get()
		if s.page.Get() == "diag" {
			s.loadDiag()
		}
	})

	s.cx.Effect(func() {
		if s.settingsOpen.Get() && s.settingsTab.Get() == "remote" {
			s.loadRemoteHosts()
		}
	})

	s.loadHosts()
	s.loadSettings()
	s.loadOverview()
	s.loadEventsPorts()
	s.loadSeries()
	s.startSSE()
	s.startLoops()
}

func (s *Store) startLoops() {
	// 3s: overview + latency when SSE is not carrying the live data
	var ovTick func()
	ovTick = func() {
		s.cx.AfterFunc(3*time.Second, func() {
			if s.hostID.GetUntracked() != "" || !s.sseOK.GetUntracked() {
				s.loadOverview()
			}
			ovTick()
		})
	}
	ovTick()

	// 12s: events & ports refresh
	var evTick func()
	evTick = func() {
		s.cx.AfterFunc(12*time.Second, func() {
			if s.page.GetUntracked() == "overview" {
				s.loadEventsPorts()
			}
			evTick()
		})
	}
	evTick()

	// 30s: hosts list
	var hostTick func()
	hostTick = func() {
		s.cx.AfterFunc(30*time.Second, func() {
			s.loadHosts()
			hostTick()
		})
	}
	hostTick()

	// 15s: series refresh on overview
	var seriesTick func()
	seriesTick = func() {
		s.cx.AfterFunc(15*time.Second, func() {
			if s.page.GetUntracked() == "overview" {
				s.loadSeries()
			}
			seriesTick()
		})
	}
	seriesTick()

	// 2s: realtime page polling while visible and not paused
	var rtTick func()
	rtTick = func() {
		s.cx.AfterFunc(2*time.Second, func() {
			if s.page.GetUntracked() == "realtime" && !s.rtPaused.GetUntracked() {
				s.loadRealtime()
			}
			rtTick()
		})
	}
	rtTick()
}

// ---- loaders ----

func (s *Store) post(fn func()) {
	if s.cx.Disposed() {
		return
	}
	s.cx.Post(fn)
}

func (s *Store) loadHosts() {
	if !s.hostsBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.hostsBusy.Store(false)
		var resp HostsResp
		if err := s.api.getJSON("/api/hosts", &resp); err != nil {
			return
		}
		s.post(func() {
			s.hosts.Set(resp.Hosts)
			s.currentHost.Set(resp.Current)
		})
	}()
}

func (s *Store) loadRemoteHosts() {
	if !s.remoteLoadBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.remoteLoadBusy.Store(false)
		var resp RemoteHostsResp
		if err := s.api.getJSON("/api/remote-hosts", &resp); err != nil {
			return
		}
		s.post(func() { s.remoteHosts.Set(resp) })
	}()
}

func (s *Store) toggleRemoteHost(shortID string, enabled bool) {
	go func() {
		var resp struct {
			OK     bool            `json:"ok"`
			Status RemoteHostsResp `json:"status"`
		}
		err := s.api.putJSON("/api/remote-hosts/"+url.PathEscape(shortID), map[string]any{"enabled": enabled}, &resp)
		s.post(func() {
			if err != nil {
				s.toastErr("切换远程主机失败", err.Error())
				s.loadRemoteHosts()
				return
			}
			s.remoteHosts.Set(resp.Status)
			if enabled {
				s.toastOK("已启用远程主机", shortID)
			} else {
				s.toastInfo("已停用远程主机", shortID)
			}
			s.loadHosts()
		})
	}()
}

func (s *Store) collectRemoteNow(shortID string) {
	if s.remoteBusy.GetUntracked() != "" {
		return
	}
	s.remoteBusy.Set(shortID)
	go func() {
		var resp struct {
			OK        bool   `json:"ok"`
			Error     string `json:"error"`
			LatencyMs int    `json:"latency_ms"`
			HostID    string `json:"host_id"`
		}
		err := s.api.postJSON("/api/remote-hosts/"+url.PathEscape(shortID)+"/collect", &resp)
		s.post(func() {
			s.remoteBusy.Set("")
			if err != nil {
				s.toastErr("采集失败", err.Error())
				s.loadRemoteHosts()
				return
			}
			if !resp.OK {
				s.toastErr("采集失败", resp.Error)
				s.loadRemoteHosts()
				return
			}
			s.toastOK("采集完成", fmt.Sprintf("%s · 延迟 %d ms", shortID, resp.LatencyMs))
			s.loadRemoteHosts()
			s.loadHosts()
			if s.hostID.GetUntracked() == resp.HostID {
				s.reloadCurrentHost()
			}
		})
	}()
}

// reloadCurrentHost refreshes the page data after a remote collection.
func (s *Store) reloadCurrentHost() {
	switch s.page.GetUntracked() {
	case "realtime":
		s.loadRealtime()
	case "trends":
		s.loadTrends()
	case "apps":
		s.loadApps()
	case "diag":
		s.loadDiag()
	default:
		s.loadOverview()
		s.loadEventsPorts()
		s.loadSeries()
	}
}

func (s *Store) loadOverview() {
	if !s.ovBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	go func() {
		defer s.ovBusy.Store(false)
		var ov Overview
		start := time.Now()
		err := s.api.getJSON(withHost("/api/overview", host), &ov)
		lat := time.Since(start).Milliseconds()
		s.post(func() {
			if s.hostID.GetUntracked() != host {
				return
			}
			if err != nil {
				s.onNetErr(err)
				return
			}
			s.applyOverview(ov, lat)
		})
	}()
}

func (s *Store) applyOverview(ov Overview, lat int64) {
	s.connected.Set(true)
	s.errMsg.Set("")
	s.latencyMs.Set(lat)
	s.loading.Set(false)
	s.hasOverview.Set(true)
	recalcGauge(&ov)
	s.overview.Set(ov)
	if ov.Ts > s.lastUpdate.GetUntracked() {
		s.lastUpdate.Set(ov.Ts)
	}
	s.pushHistory(ov.System)
}

// recalcGauge keeps the gauge in step with live samples and thresholds.
func recalcGauge(ov *Overview) {
	sys := ov.System
	ov.Gauge.MemPct = sys.MemPct
	ov.Gauge.MemUsed = sys.MemUsed
	ov.Gauge.MemTotal = sys.MemTotal
	if sys.MemTotal > 0 {
		ov.Gauge.MemAvailable = max(sys.MemTotal-sys.MemUsed, 0)
	}
	pol := ov.Policy.Settings
	switch {
	case sys.MemPct >= pol.EmergencyThresholdPct && pol.EmergencyThresholdPct > 0:
		ov.Gauge.Level, ov.Gauge.Advice = "danger", "内存压力极高，已触发紧急保护"
	case sys.MemPct >= pol.DeepThresholdPct && pol.DeepThresholdPct > 0:
		ov.Gauge.Level, ov.Gauge.Advice = "warn", "内存偏高，建议执行深度清理"
	case sys.MemPct >= pol.PredictThresholdPct && pol.PredictThresholdPct > 0:
		ov.Gauge.Level, ov.Gauge.Advice = "watch", "内存接近预警线，保持观察"
	default:
		ov.Gauge.Level, ov.Gauge.Advice = "good", "内存状态良好，无需清理"
	}
}

func (s *Store) pushHistory(sys SystemStats) {
	if sys.Ts <= 0 || sys.Ts <= s.lastHistTs {
		return
	}
	s.lastHistTs = sys.Ts
	push := func(sig *core.Signal[[]float64], v float64) {
		old := sig.GetUntracked()
		n := append(slices.Clone(old), v)
		if len(n) > 90 {
			n = n[len(n)-90:]
		}
		sig.Set(n)
	}
	push(s.histCPU, sys.CPUPct)
	push(s.histMem, sys.MemPct)
	push(s.histDisk, sys.DiskPct)
	push(s.histNet, sys.NetRecvBps+sys.NetSentBps)
	handleVal := sys.HandleCount
	if s.hostID.GetUntracked() != "" {
		handleVal = sys.CacheBytes
	}
	push(s.histHandle, handleVal)
}

func (s *Store) loadEventsPorts() {
	if !s.evBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	go func() {
		defer s.evBusy.Store(false)
		var ev struct {
			Events []EventItem `json:"events"`
		}
		var pt struct {
			Ports []PortItem `json:"ports"`
		}
		errEv := s.api.getJSON(withHost("/api/events?limit=60", host), &ev)
		errPt := s.api.getJSON(withHost("/api/ports?limit=200", host), &pt)
		s.post(func() {
			if s.hostID.GetUntracked() != host {
				return
			}
			if errEv == nil {
				s.events.Set(ev.Events)
			}
			if errPt == nil {
				s.ports.Set(pt.Ports)
			}
		})
	}()
}

func (s *Store) loadSettings() {
	if !s.loadSettingsBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.loadSettingsBusy.Store(false)
		var env struct {
			Settings Settings `json:"settings"`
		}
		if err := s.api.getJSON("/api/settings", &env); err != nil {
			s.post(func() {
				s.settingsOpenPending.Set(false)
				if s.settingsOpen.Get() == false && !s.hasSettings.Get() {
					s.errMsg.Set("读取设置失败：" + err.Error())
				}
			})
			return
		}
		s.post(func() {
			s.settings.Set(env.Settings)
			s.hasSettings.Set(true)
			if s.settingsOpenPending.GetUntracked() {
				s.settingsOpenPending.Set(false)
				s.openSettingsNow()
			}
		})
	}()
}

func (s *Store) loadSeries() {
	if !s.seriesBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	metric := s.trendMetricKey.GetUntracked()
	window := s.trendWindow.GetUntracked()
	s.seriesLoading.Set(true)
	go func() {
		defer s.seriesBusy.Store(false)
		var resp SeriesResp
		err := s.api.getJSON(withHost(fmt.Sprintf("/api/series?metric=%s&window=%s&max_points=400", metric, window), host), &resp)
		s.post(func() {
			s.seriesLoading.Set(false)
			if s.hostID.GetUntracked() != host || s.trendMetricKey.GetUntracked() != metric || s.trendWindow.GetUntracked() != window {
				return
			}
			if err == nil {
				s.series.Set(resp)
			}
		})
	}()
}

func (s *Store) loadRealtime() {
	if !s.rtBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	go func() {
		defer s.rtBusy.Store(false)
		var resp RealtimeResp
		err := s.api.getJSON(withHost("/api/realtime?seconds=60", host), &resp)
		s.post(func() {
			if s.hostID.GetUntracked() != host {
				return
			}
			if err != nil {
				s.onNetErr(err)
				return
			}
			s.connected.Set(true)
			s.rt.Set(resp)
			s.rtLoaded.Set(true)
		})
	}()
}

func (s *Store) loadTrends() {
	if !s.trendsBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	day := s.trendDay.GetUntracked()
	s.peaksLoading.Set(true)
	go func() {
		defer s.trendsBusy.Store(false)
		var pk PeakMinutesResp
		var sn struct {
			Snapshots []SnapshotSummary `json:"snapshots"`
		}
		errPk := s.api.getJSON(withHost("/api/peak-minutes?day="+day, host), &pk)
		errSn := s.api.getJSON(withHost(fmt.Sprintf("/api/snapshots?day=%s&limit=100", day), host), &sn)
		s.post(func() {
			s.peaksLoading.Set(false)
			if s.hostID.GetUntracked() != host || s.trendDay.GetUntracked() != day {
				return
			}
			if errPk == nil {
				s.peaks.Set(pk)
			}
			if errSn == nil {
				s.snapshots.Set(sn.Snapshots)
			}
		})
	}()
}

func (s *Store) openSnapshot(id int) {
	if !s.snapBusy.CompareAndSwap(false, true) {
		return
	}
	s.snapOpen.Set(true)
	s.snapLoading.Set(true)
	go func() {
		defer s.snapBusy.Store(false)
		var d SnapshotDetail
		err := s.api.getJSON(fmt.Sprintf("/api/snapshots/%d", id), &d)
		s.post(func() {
			s.snapLoading.Set(false)
			if err == nil {
				s.snapDetail.Set(d)
			}
		})
	}()
}

func (s *Store) loadNearSnapshots(ts float64) {
	if !s.nearBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	s.nearTitle.Set(fmtDateTime(ts))
	s.nearLoading.Set(true)
	s.nearOpen.Set(true)
	go func() {
		defer s.nearBusy.Store(false)
		var resp struct {
			Snapshots []SnapshotSummary `json:"snapshots"`
		}
		err := s.api.getJSON(withHost(fmt.Sprintf("/api/snapshots/near?ts=%d&window=480&limit=12", int64(ts)), host), &resp)
		s.post(func() {
			s.nearLoading.Set(false)
			if err == nil {
				s.nearSnaps.Set(resp.Snapshots)
			}
		})
	}()
}

func appsRangeDates(key string) (string, string) {
	now := time.Now()
	today := now.Format("2006-01-02")
	switch key {
	case "today":
		return today, today
	case "7d":
		return now.AddDate(0, 0, -6).Format("2006-01-02"), today
	case "30d":
		return now.AddDate(0, 0, -29).Format("2006-01-02"), today
	case "month":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02"), today
	case "year":
		return time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02"), today
	}
	return today, today
}

func (s *Store) loadApps() {
	if !s.appsBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	key := s.appsRangeKey.GetUntracked()
	start, end := appsRangeDates(key)
	s.appsLoading.Set(true)
	go func() {
		defer s.appsBusy.Store(false)
		var rng AppsRangeResp
		var hourly AppsHourlyResp
		var cal AppsCalendarResp
		errR := s.api.getJSON(withHost(fmt.Sprintf("/api/apps/range?start=%s&end=%s", start, end), host), &rng)
		errH := s.api.getJSON(withHost("/api/apps/hourly?day="+end, host), &hourly)
		errC := s.api.getJSON(withHost("/api/apps/calendar?days=371", host), &cal)
		s.post(func() {
			s.appsLoading.Set(false)
			if s.hostID.GetUntracked() != host || s.appsRangeKey.GetUntracked() != key {
				return
			}
			if errR == nil {
				s.appsRange.Set(rng)
			}
			if errH == nil {
				s.appsHourly.Set(hourly)
			}
			if errC == nil {
				s.appsCalendar.Set(cal.Days)
			}
		})
	}()
}

func (s *Store) loadDiag() {
	if !s.diagBusy.CompareAndSwap(false, true) {
		return
	}
	host := s.hostID.GetUntracked()
	days := s.diagDays.GetUntracked()
	s.diagLoading.Set(true)
	go func() {
		defer s.diagBusy.Store(false)
		var d DiagnosticsResp
		err := s.api.getJSON(withHost(fmt.Sprintf("/api/diagnostics?days=%d", days), host), &d)
		s.post(func() {
			s.diagLoading.Set(false)
			if s.hostID.GetUntracked() != host || s.diagDays.GetUntracked() != days {
				return
			}
			if err != nil {
				d = DiagnosticsResp{Error: err.Error()}
			}
			s.diag.Set(d)
		})
	}()
}

func (s *Store) onNetErr(err error) {
	s.connected.Set(false)
	s.errMsg.Set(err.Error())
	s.loading.Set(false)
}

func (s *Store) startSSE() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cx.Cleanup(cancel)
	// SSE only carries the local host's live data.
	go s.api.sseStream(ctx, func(p SSEPayload) {
		s.post(func() { s.applySSE(p) })
	}, func(ok bool) {
		s.post(func() {
			s.sseOK.Set(ok)
			if ok {
				s.connected.Set(true)
			}
		})
	})
}

func (s *Store) applySSE(p SSEPayload) {
	if s.hostID.GetUntracked() != "" {
		return // viewing a remote host: local SSE is not ours
	}
	s.sseOK.Set(true)
	s.connected.Set(true)
	s.errMsg.Set("")
	ov := s.overview.GetUntracked()
	ov.Ts = p.Ts
	ov.System = p.System
	ov.Processes = p.Processes
	ov.Policy.State = p.Policy
	if p.LastAction != nil {
		ov.LastAction = p.LastAction
	}
	recalcGauge(&ov)
	s.overview.Set(ov)
	s.hasOverview.Set(true)
	s.loading.Set(false)
	if p.Ts > s.lastUpdate.GetUntracked() {
		s.lastUpdate.Set(p.Ts)
	}
	s.pushHistory(p.System)
}

// ---- host switching ----

func (s *Store) selectHost(id string) {
	if id == s.hostID.GetUntracked() {
		return
	}
	s.hostID.Set(id)
	_ = s.hostStored.Set(id)
	s.lastHistTs = 0
	s.overview.Set(Overview{})
	s.hasOverview.Set(false)
	s.events.Set(nil)
	s.ports.Set(nil)
	s.histCPU.Set(nil)
	s.histMem.Set(nil)
	s.histDisk.Set(nil)
	s.histNet.Set(nil)
	s.histHandle.Set(nil)
	s.series.Set(SeriesResp{})
	s.rt.Set(RealtimeResp{})
	s.rtLoaded.Set(false)
	s.peaks.Set(PeakMinutesResp{})
	s.snapshots.Set(nil)
	s.appsRange.Set(AppsRangeResp{})
	s.appsHourly.Set(AppsHourlyResp{})
	s.appsCalendar.Set(nil)
	s.diag.Set(DiagnosticsResp{})
	s.loading.Set(true)
	s.loadOverview()
	s.loadEventsPorts()
	s.loadSeries()
}

func (s *Store) selectedHostName() string {
	id := s.hostID.GetUntracked()
	if id == "" {
		cur := s.currentHost.GetUntracked()
		for _, h := range s.hosts.GetUntracked() {
			if h.ID == cur {
				return h.Name
			}
		}
		return "本机"
	}
	for _, h := range s.hosts.GetUntracked() {
		if h.ID == id {
			return h.Name
		}
	}
	return id
}

// ---- actions ----

func (s *Store) toastOK(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeSuccess})
}

func (s *Store) toastErr(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeError})
}

func (s *Store) toastInfo(title, desc string) {
	s.toasts.Add(toast.Message{Title: title, Description: desc, Type: toast.TypeInfo})
}

func (s *Store) runAction(action string) {
	if s.actionBusy.GetUntracked() != "" {
		return
	}
	s.actionBusy.Set(action)
	go func() {
		res, err := s.api.postAction(action)
		s.post(func() {
			s.actionBusy.Set("")
			if err != nil {
				s.toastErr(actionLabel(action)+"失败", err.Error())
				return
			}
			detail := fmt.Sprintf("命中 %v 个进程", res["count"])
			if v, ok := res["reclaimed_hint"].(float64); ok && v > 0 {
				detail += " · 预计回收 " + fmtBytes(v)
			}
			if ok, _ := res["standby_purged"].(bool); ok {
				detail = "Standby List 已修剪"
			}
			s.toastOK(actionLabel(action)+"已执行", detail)
			s.loadOverview()
			s.loadEventsPorts()
			s.loadSeries()
		})
	}()
}

// askAction confirms destructive manual actions first.
func (s *Store) askAction(action string) {
	if s.hostID.GetUntracked() != "" {
		s.toastInfo("只读监控", "远程 Linux 主机不支持执行清理动作")
		return
	}
	if action == "light_recycle" {
		s.runAction(action)
		return
	}
	title := "执行深度清理？"
	desc := "将压缩所有可回收进程的工作集" + map[bool]string{true: "，并修剪 Standby List", false: ""}[s.settings.GetUntracked().StandbyPurgeEnabled] + "。受保护进程不会受影响。"
	if action == "standby_purge" {
		title = "修剪 Standby List？"
		desc = "将清空系统缓存中的待机页，随后内存读数会下降。"
	}
	s.confirm.Confirm(alertdialog.Request{
		Title:        title,
		Description:  desc,
		ConfirmLabel: actionLabel(action),
		CancelLabel:  "取消",
		OnConfirm: func(_ *primitive.Details, done func(error)) {
			// The action runs in the background; close the dialog right away.
			done(nil)
			s.runAction(action)
		},
	}, func(bool) {})
}

func (s *Store) toggleAutoGuard(on bool) {
	if !s.settingsBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.settingsBusy.Store(false)
		newSettings, err := s.api.putSettings(map[string]any{"auto_guard": on})
		s.post(func() {
			if err != nil {
				s.toastErr("切换自动守护失败", err.Error())
				return
			}
			s.settings.Set(newSettings)
			s.hasSettings.Set(true)
			ov := s.overview.GetUntracked()
			ov.Policy.Settings.AutoGuard = on
			s.overview.Set(ov)
			if on {
				s.toastOK("自动守护已开启", "达到阈值时将按策略自动回收内存")
			} else {
				s.toastInfo("自动守护已关闭", "仍可在界面手动执行清理")
			}
		})
	}()
}

func (s *Store) refreshAll() {
	s.loadHosts()
	s.loadOverview()
	s.loadEventsPorts()
	s.loadSeries()
	switch s.page.GetUntracked() {
	case "realtime":
		s.loadRealtime()
	case "trends":
		s.loadTrends()
	case "apps":
		s.loadApps()
	case "diag":
		s.loadDiag()
	}
}

// ---- settings form ----

var draftKeys = []string{
	"deep_threshold_pct", "predict_threshold_pct", "emergency_threshold_pct", "cleanup_cpu_gate_pct",
	"busy_runtime_min", "deep_cooldown_min", "light_cooldown_min", "emergency_cooldown_min",
	"interval_sec", "proc_top_n", "app_poll_sec", "collect_watchdog_sec",
	"sample_retention_days", "proc_retention_hours", "event_retention_days",
	"snapshot_retention_days", "snapshot_interval_sec", "snapshot_high_cpu_pct", "snapshot_high_mem_pct",
	"server_host", "server_port", "agent_token", "admin_password", "protected_processes",
	"host_id", "host_name", "remote_interval_sec", "remote_env_file",
}

var draftFlagKeys = []string{
	"auto_guard", "predict_only_when_busy", "standby_purge_enabled", "ports_snapshot", "snapshot_enabled",
	"remote_monitor_enabled",
}

// openSettings opens the dialog once settings have loaded; opening before
// the first load would show zeroed fields.
func (s *Store) openSettings() {
	if !s.hasSettings.GetUntracked() {
		s.settingsOpenPending.Set(true)
		s.loadSettings()
		return
	}
	s.openSettingsNow()
}

func (s *Store) openSettingsNow() {
	st := s.settings.GetUntracked()
	vals := map[string]string{
		"deep_threshold_pct":      ftoa(st.DeepThresholdPct),
		"predict_threshold_pct":   ftoa(st.PredictThresholdPct),
		"emergency_threshold_pct": ftoa(st.EmergencyThresholdPct),
		"cleanup_cpu_gate_pct":    ftoa(st.CleanupCPUGatePct),
		"busy_runtime_min":        itoa(st.BusyRuntimeMin),
		"deep_cooldown_min":       itoa(st.DeepCooldownMin),
		"light_cooldown_min":      itoa(st.LightCooldownMin),
		"emergency_cooldown_min":  itoa(st.EmergencyCooldownMin),
		"interval_sec":            ftoa(st.IntervalSec),
		"proc_top_n":              itoa(st.ProcTopN),
		"app_poll_sec":            ftoa(st.AppPollSec),
		"collect_watchdog_sec":    itoa(st.CollectWatchdogSec),
		"sample_retention_days":   itoa(st.SampleRetentionDays),
		"proc_retention_hours":    itoa(st.ProcRetentionHours),
		"event_retention_days":    itoa(st.EventRetentionDays),
		"snapshot_retention_days": itoa(st.SnapshotRetentionDays),
		"snapshot_interval_sec":   itoa(st.SnapshotIntervalSec),
		"snapshot_high_cpu_pct":   ftoa(st.SnapshotHighCPUPct),
		"snapshot_high_mem_pct":   ftoa(st.SnapshotHighMemPct),
		"server_host":             st.ServerHost,
		"server_port":             itoa(st.ServerPort),
		"agent_token":             st.AgentToken,
		"admin_password":          "",
		"protected_processes":     st.ProtectedProcesses,
		"host_id":                 st.HostID,
		"host_name":               st.HostName,
		"remote_interval_sec":     itoa(st.RemoteIntervalSec),
		"remote_env_file":         st.RemoteEnvFile,
	}
	for k, sig := range s.draft {
		sig.Set(vals[k])
	}
	flags := map[string]bool{
		"auto_guard":             st.AutoGuard,
		"predict_only_when_busy": st.PredictOnlyWhenBusy,
		"standby_purge_enabled":  st.StandbyPurgeEnabled,
		"ports_snapshot":         st.PortsSnapshot,
		"snapshot_enabled":       st.SnapshotEnabled,
		"remote_monitor_enabled": st.RemoteMonitorEnabled,
	}
	for k, sig := range s.draftBool {
		sig.Set(flags[k])
	}
	s.settingsErr.Set("")
	s.settingsTab.Set("policy")
	s.settingsOpen.Set(true)
	s.loadSettings()
}

func (s *Store) draftVal(key string) string {
	if sig, ok := s.draft[key]; ok {
		return sig.Get()
	}
	return ""
}

func (s *Store) setDraft(key, v string) {
	if sig, ok := s.draft[key]; ok {
		sig.Set(v)
	}
}

func (s *Store) draftFlag(key string) bool {
	if sig, ok := s.draftBool[key]; ok {
		return sig.Get()
	}
	return false
}

func (s *Store) setDraftFlag(key string, v bool) {
	if sig, ok := s.draftBool[key]; ok {
		sig.Set(v)
	}
}

func (s *Store) saveSettings() {
	patch, errMsg := s.buildSettingsPatch()
	if errMsg != "" {
		s.settingsErr.Set(errMsg)
		return
	}
	if !s.settingsBusy.CompareAndSwap(false, true) {
		return
	}
	s.settingsSaving.Set(true)
	s.settingsErr.Set("")
	go func() {
		defer s.settingsBusy.Store(false)
		newSettings, err := s.api.putSettings(patch)
		s.post(func() {
			s.settingsSaving.Set(false)
			if err != nil {
				s.settingsErr.Set("保存失败：" + err.Error())
				s.toastErr("保存设置失败", err.Error())
				return
			}
			s.settings.Set(newSettings)
			s.hasSettings.Set(true)
			s.settingsOpen.Set(false)
			s.toastOK("设置已保存", "新参数已即时生效，无需重启守护进程")
			s.loadRemoteHosts()
			s.loadHosts()
			s.loadOverview()
			s.loadSeries()
		})
	}()
}

func (s *Store) resetSettings() {
	if !s.settingsBusy.CompareAndSwap(false, true) {
		return
	}
	s.settingsSaving.Set(true)
	go func() {
		defer s.settingsBusy.Store(false)
		newSettings, err := s.api.resetSettings()
		s.post(func() {
			s.settingsSaving.Set(false)
			if err != nil {
				s.settingsErr.Set("恢复默认失败：" + err.Error())
				s.toastErr("恢复默认失败", err.Error())
				return
			}
			s.settings.Set(newSettings)
			s.settingsOpen.Set(false)
			s.toastOK("已恢复默认设置", "所有参数已重置为初始值")
			s.loadOverview()
			s.loadSeries()
		})
	}()
}

func (s *Store) askResetSettings() {
	s.confirm.Confirm(alertdialog.Request{
		Title:        "恢复默认设置？",
		Description:  "阈值、冷却、采样与存储参数将全部重置为初始值，当前配置无法撤销。",
		ConfirmLabel: "恢复默认",
		CancelLabel:  "取消",
		OnConfirm: func(_ *primitive.Details, done func(error)) {
			done(nil)
			s.resetSettings()
		},
	}, func(bool) {})
}

func (s *Store) openWeb() {
	openInBrowser(s.api.baseURL + "/")
}

func (s *Store) exportAppsCSV() {
	days := 30
	switch s.appsRangeKey.GetUntracked() {
	case "today":
		days = 1
	case "7d":
		days = 7
	case "30d":
		days = 30
	case "month":
		days = time.Now().Day()
	case "year":
		days = time.Now().YearDay()
	}
	openInBrowser(withHost(fmt.Sprintf("/api/apps/export.csv?days=%d", days), s.hostID.GetUntracked()))
}
