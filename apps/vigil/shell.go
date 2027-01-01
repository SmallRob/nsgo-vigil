package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-ui/pkg/agent"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/fleet"
	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/local"
)

type pageMeta struct {
	ID, Title, Desc, Section string
	Icon                     func() *core.SVG
}

const (
	sectionLocal = "本 机"
	sectionFleet = "服 务 器"
	appVersion   = "0.1.0"
)

var navPages = []pageMeta{
	{"local:overview", "本机总览", "系统健康与优化建议", sectionLocal, lucide.LayoutDashboard},
	{"local:clean", "系统清理", "内存整理与垃圾清理", sectionLocal, lucide.BroomSparkles},
	{"local:tweaks", "常用优化", "按当前系统自动识别", sectionLocal, lucide.Sparkles},
	{"local:processes", "进程管理", "内存排行与进程控制", sectionLocal, lucide.Activity},
	{"local:autostart", "开机自启", "登录启动项管理", sectionLocal, lucide.Rocket},
	{"local:diag", "环境诊断", "运行环境与能力检查", sectionLocal, lucide.Stethoscope},
	{"fleet:overview", "服务器总览", "守护策略与关键指标", sectionFleet, lucide.Server},
	{"fleet:realtime", "实时监控", "最近 60 秒负载与进程", sectionFleet, lucide.Activity},
	{"fleet:trends", "趋势回溯", "聚合曲线与历史快照", sectionFleet, lucide.ChartLine},
	{"fleet:apps", "应用时长", "前台应用使用统计", sectionFleet, lucide.AppWindow},
	{"fleet:diag", "服务器诊断", "异常事件与时间线", sectionFleet, lucide.Stethoscope},
}

func pageByID(id string) pageMeta {
	for _, p := range navPages {
		if p.ID == id {
			return p
		}
	}
	return navPages[0]
}

func validPage(id string) bool {
	for _, p := range navPages {
		if p.ID == id {
			return true
		}
	}
	return false
}

// normalizePage accepts VIGIL_PAGE values in "namespace:id" or
// "namespace-id" form and returns a canonical page ID.
func normalizePage(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.ReplaceAll(raw, "-", ":")
	if i := strings.Index(raw, ":"); i > 0 {
		ns, id := raw[:i], raw[i+1:]
		if ns == "local" || ns == "fleet" {
			raw = ns + ":" + id
		}
	}
	if validPage(raw) {
		return raw
	}
	return ""
}

// Shell is the shared application state: navigation, theme, window frame and
// the two feature stores (local device + fleet monitoring).
type Shell struct {
	app    *core.Scope
	cx     *core.Scope
	local  *local.Store
	fleet  *fleet.Store
	cfgDir string
	logf   func(string, ...any)

	page        *core.Signal[string]
	dark        *core.Signal[bool]
	pageStored  *core.Persisted[string]
	darkStored  *core.Persisted[bool]
	frameStored *core.Persisted[core.WindowFrame]
	maxStored   *core.Persisted[bool]

	pageScroll core.Ref

	window   *desktop.Window
	tray     *desktop.Tray
	quitting bool
	lastTip  string
}

func newShell(app *core.Scope, localStore *local.Store, fleetStore *fleet.Store, cfgDir string, logf func(string, ...any)) *Shell {
	darkStored := core.NewPersisted(app, "ui.dark", true, core.PersistOptions{})
	pageStored := core.NewPersisted(app, "ui.page", "local:overview", core.PersistOptions{})
	frameStored := core.NewPersisted(app, "window.frame", core.WindowFrame{}, core.PersistOptions{})
	maxStored := core.NewPersisted(app, "window.maximized", false, core.PersistOptions{})
	start := "local:overview"
	if p := pageStored.GetUntracked(); validPage(p) {
		start = p
	}
	if p := normalizePage(os.Getenv("VIGIL_PAGE")); p != "" {
		start = p
	}
	s := &Shell{
		app: app, cx: app, local: localStore, fleet: fleetStore,
		cfgDir: cfgDir, logf: logf,
		page:       core.NewSignal(app, start),
		dark:       core.NewSignal(app, darkStored.GetUntracked()),
		pageStored: pageStored, darkStored: darkStored,
		frameStored: frameStored, maxStored: maxStored,
	}
	localStore.OnNavigate(func(id string) { s.setPage("local:" + id) })
	fleetStore.OnNavigate(func(id string) { s.setPage("fleet:" + id) })
	localStore.SetPage(strings.TrimPrefix(start, "local:"))
	fleetStore.SetPage("overview")
	if strings.HasPrefix(start, "fleet:") {
		fleetStore.SetPage(strings.TrimPrefix(start, "fleet:"))
	}
	localStore.SetDark(s.dark.GetUntracked())
	fleetStore.SetDark(s.dark.GetUntracked())
	return s
}

func (s *Shell) bootstrap() {
	s.local.Bootstrap()
	s.fleet.Bootstrap()

	if os.Getenv("VIGIL_NO_LAUNCH") == "" {
		go func() {
			time.Sleep(350 * time.Millisecond)
			if err := s.fleet.EnsureDaemon(); err != nil {
				s.logf("服务端未自动启动: %v", err)
				return
			}
			s.logf("服务端已就绪")
			s.cx.Post(func() { s.fleet.Refresh() })
		}()
	}
}

// setPage switches the active page, persists it, and routes it to its owner.
func (s *Shell) setPage(id string) {
	if !validPage(id) {
		id = "local:overview"
	}
	if s.page.GetUntracked() == id {
		return
	}
	s.page.Set(id)
	_ = s.pageStored.Set(id)
	if strings.HasPrefix(id, "local:") {
		s.local.SetPage(strings.TrimPrefix(id, "local:"))
	} else {
		s.fleet.SetPage(strings.TrimPrefix(id, "fleet:"))
	}
}

func (s *Shell) navigate(id string) {
	s.setPage(id)
	s.showMain()
}

func (s *Shell) refreshAll() {
	s.local.Refresh()
	s.fleet.Refresh()
}

func (s *Shell) toggleDark() {
	dark := !s.darkStored.GetUntracked()
	_ = s.darkStored.Set(dark)
	s.dark.Set(dark)
	s.local.SetDark(dark)
	s.fleet.SetDark(dark)
}

func (s *Shell) themeIcon() *core.SVG {
	if s.dark.Get() {
		return lucide.Sun()
	}
	return lucide.Moon()
}

func (s *Shell) persistFrame() {
	if s.window == nil {
		return
	}
	if sc := s.window.Scope(); sc != nil {
		_ = s.frameStored.Set(desktop.Frame(sc))
	}
	_ = s.maxStored.Set(desktop.Maximized(s.cx))
}

func (s *Shell) showMain() {
	if s.window != nil && !s.window.Closed() {
		s.window.Focus()
	}
}

func (s *Shell) hideMain() {
	if s.window != nil {
		s.persistFrame()
		s.window.Hide()
	}
}

func (s *Shell) quit() {
	s.quitting = true
	s.persistFrame()
	s.app.Quit()
}

// ---- root view ----

func (s *Shell) rootView(cx *core.Scope) core.Node {
	cx.SetTheme(vigilTheme())
	base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))
	agent.New(cx, agent.Options{})

	cx.Effect(func() {
		if s.dark.Get() {
			cx.SetAppearance(core.AppearanceDark)
		} else {
			cx.SetAppearance(core.AppearanceLight)
		}
	})

	cx.Effect(func() {
		id := s.page.Get()
		_ = id
		if s.local != nil {
			s.local.ScrollTop()
		}
		if s.fleet != nil {
			s.fleet.ScrollTop()
		}
	})

	cx.Effect(func() {
		if f := desktop.Frame(cx); f.Width > 0 && f.Height > 0 {
			_ = s.frameStored.Set(f)
		}
	})

	cx.OnKey("mod+1", func() { s.setPage("local:overview") })
	cx.OnKey("mod+2", func() { s.setPage("local:clean") })
	cx.OnKey("mod+3", func() { s.setPage("local:tweaks") })
	cx.OnKey("mod+4", func() { s.setPage("local:processes") })
	cx.OnKey("mod+5", func() { s.setPage("local:autostart") })
	cx.OnKey("mod+6", func() { s.setPage("local:diag") })
	cx.OnKey("mod+shift+1", func() { s.setPage("fleet:overview") })
	cx.OnKey("mod+shift+2", func() { s.setPage("fleet:realtime") })
	cx.OnKey("mod+shift+3", func() { s.setPage("fleet:trends") })
	cx.OnKey("mod+shift+4", func() { s.setPage("fleet:apps") })
	cx.OnKey("mod+shift+5", func() { s.setPage("fleet:diag") })
	cx.OnKey("mod+r", s.refreshAll)
	cx.OnKey("mod+,", s.fleet.OpenSettings)
	cx.OnKey("mod+shift+d", s.toggleDark)

	return core.View{
		Style: core.Style{
			Direction: core.Row, FlexGrow: 1,
			Background: core.ColorBackground, Color: core.ColorText,
		},
		Children: []core.Node{
			s.sidebar(cx),
			core.View{
				Style: core.Style{Direction: core.Column, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					s.topbar(cx),
					core.View{
						Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
						Children: []core.Node{s.pageHost(cx)},
					},
				},
			},
			// Overlays: feature stores own their toasts, confirmations and dialogs.
			s.local.Overlay(cx),
			s.fleet.Overlay(cx),
		},
	}
}

func (s *Shell) pageHost(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id := s.page.Get()
		if strings.HasPrefix(id, "fleet:") {
			return s.fleet.Page(cx, strings.TrimPrefix(id, "fleet:"))
		}
		return s.local.Page(cx, strings.TrimPrefix(id, "local:"))
	})
}

// ---- sidebar ----

func (s *Shell) sidebar(cx *core.Scope) core.Node {
	sidebarBg := core.ThemeColor("sidebar")
	items := []core.Node{
		core.HStack(core.Style{Gap: 10, Padding: core.Edges{Top: 2, Bottom: 2, Left: 2}},
			iconTile(lucide.ShieldCheck, core.ColorAccentText, core.ColorAccent, 38),
			core.VStack(core.Style{Gap: 1},
				core.Text{Content: "Vigil", Style: core.Style{FontSize: 17, LineHeight: 21, FontWeight: core.FontWeightSemibold, Color: core.ColorText, LetterSpacing: 0.2}},
				core.Text{Content: "本机与服务器监控", Style: core.Style{FontSize: 11, LineHeight: 15, Color: core.ColorTextMuted}},
			),
		),
	}
	info := s.local.MachineInfo()
	adminText := "标准权限"
	if info.IsAdmin {
		adminText = "管理员"
	}
	items = append(items, core.VStack(core.Style{
		Gap: 4, Padding: core.Symmetric(7, 10), CornerRadius: 11,
		Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder,
	},
		core.HStack(core.Style{Gap: 6, AlignItems: core.AlignCenter},
			core.Icon{SVG: lucide.Monitor(), Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: core.ColorAccent}},
			core.Text{Content: info.Platform, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: core.ColorTextMuted}, MaxLines: 1},
			core.Spacer(),
			pillLabel(adminText, core.ColorAccent, core.ColorAccent.WithAlpha(0.14)),
		),
		core.Text{Content: info.OSName, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: core.ColorText}, MaxLines: 1},
	))

	lastSection := ""
	for _, p := range navPages {
		p := p
		if p.Section != lastSection {
			items = append(items, sectionTitle(p.Section))
			lastSection = p.Section
		}
		items = append(items, s.navItem(p))
	}

	items = append(items,
		core.Spacer(),
		core.VStack(core.Style{
			Gap: 6, Padding: core.Symmetric(7, 9), CornerRadius: 11,
			Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder,
		},
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter},
				statusDot(core.ColorAccent),
				core.Text{Content: "本机负载", Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
				core.Spacer(),
				core.Text{ContentFunc: func() string {
					return fmt.Sprintf("%.0f%% / %.0f%%", s.local.MemPercent(), s.local.CPUPercent())
				}, Style: core.Style{FontSize: 11, FontFamily: ui.Mono, Color: core.ColorText}},
			),
			core.HStack(core.Style{Gap: 7, AlignItems: core.AlignCenter},
				core.Dynamic(func(cx *core.Scope) core.Node {
					color := core.ColorDanger
					if s.fleet.Connected() {
						color = core.ColorSuccess
					}
					return statusDot(color)
				}),
				core.Text{Content: "服务端", Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}},
				core.Spacer(),
				core.Text{ContentFunc: func() string { return s.fleet.ConnectionLabel() }, Style: core.Style{FontSize: 11, Color: core.ColorTextMuted}, MaxLines: 1},
			),
		),
		core.HStack(core.Style{Gap: 2, AlignItems: core.AlignCenter},
			ui.IconButton{Icon: s.themeIcon, LabelFunc: func() string {
				if s.dark.Get() {
					return "切换到浅色"
				}
				return "切换到深色"
			}, Size: 28, IconSize: 14, OnPress: s.toggleDark, TestID: "theme-toggle"},
			ui.IconButton{Icon: lucide.RefreshCw, Label: "刷新数据", Size: 28, IconSize: 14, OnPress: s.refreshAll, TestID: "sidebar-refresh"},
			ui.IconButton{Icon: lucide.Settings, Label: "设置", Size: 28, IconSize: 14, OnPress: s.fleet.OpenSettings, TestID: "open-settings"},
			ui.IconButton{Icon: lucide.Globe, Label: "打开网页版", Size: 28, IconSize: 14, OnPress: s.fleet.OpenWeb, TestID: "open-web"},
			core.Spacer(),
			core.Text{Content: "v" + appVersion, Style: core.Style{FontSize: 10, FontFamily: ui.Mono, Color: ui.ColorFaint}},
		),
	)

	return core.View{
		Style: core.Style{
			Width:        core.Pt(236),
			FlexShrink:   core.NoShrink,
			Direction:    core.Column,
			Padding:      core.Edges{Top: 14, Right: 11, Bottom: 10, Left: 11},
			Gap:          7,
			Background:   sidebarBg,
			Borders:      core.Edges{Right: 1},
			BorderColors: core.EdgeColors{Right: core.ColorBorder},
		},
		Children: items,
	}
}

func (s *Shell) navItem(p pageMeta) core.Node {
	baseStyle := core.Style{
		Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9,
		Padding: core.Symmetric(6, 9), CornerRadius: 9,
		Hover: &core.Style{Background: core.ColorSurfaceHover},
	}
	return core.View{
		Role: core.RoleButton, Label: p.Title, TestID: navTestID(p.ID),
		OnPress: func(core.PressEvent) { s.setPage(p.ID) },
		StyleFunc: func() core.Style {
			st := baseStyle
			if s.page.Get() == p.ID {
				if s.dark.Get() {
					st.Background = core.ColorAccent.WithAlpha(0.14)
				} else {
					st.Background = core.ColorAccent.WithAlpha(0.10)
				}
			}
			return st
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					c := core.ColorTextMuted
					if s.page.Get() == p.ID {
						c = core.ColorAccent
					}
					return core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: c}
				},
				Children: []core.Node{core.Icon{SVG: p.Icon(), Style: core.Style{Width: core.Pt(15), Height: core.Pt(15)}}},
			},
			core.Text{
				Content: p.Title,
				StyleFunc: func() core.Style {
					c := core.ColorTextMuted
					w := core.FontWeightMedium
					if s.page.Get() == p.ID {
						c = core.ColorText
						w = core.FontWeightSemibold
					}
					return core.Style{Color: c, FontWeight: w}
				},
				Style: core.Style{FontSize: 12.5, LineHeight: 17},
			},
		},
	}
}

// ---- topbar ----

func (s *Shell) topbar(cx *core.Scope) core.Node {
	refreshBtn := ui.IconButton{Icon: lucide.RefreshCw, Label: "刷新数据", Size: 30, IconSize: 15, OnPress: s.refreshAll, TestID: "refresh"}
	settingsBtn := ui.IconButton{Icon: lucide.Settings, Label: "设置", Size: 30, IconSize: 15, OnPress: s.fleet.OpenSettings, TestID: "topbar-settings"}
	fleetControls := core.HStack(core.Style{FlexGrow: 1, Gap: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd},
		s.fleet.HostSelectorNode(),
		s.fleet.AutoGuardNode(),
		core.HStack(core.Style{Gap: 7, Padding: core.Symmetric(4, 10), CornerRadius: 999, Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder},
			s.fleet.ConnectionDotNode(),
		),
		refreshBtn,
		settingsBtn,
	)
	localControls := core.HStack(core.Style{FlexGrow: 1, Gap: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd},
		core.HStack(core.Style{Gap: 6, Padding: core.Symmetric(4, 10), CornerRadius: 999, Background: ui.ColorInset, BorderWidth: 1, BorderColor: core.ColorBorder},
			statusDot(core.ColorSuccess),
			core.Text{Content: s.local.MachineInfo().Hostname, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}, MaxLines: 1},
		),
		refreshBtn,
		settingsBtn,
	)
	return core.View{
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12,
			Height: core.Pt(56), Padding: core.Edges{Left: 22, Right: 18},
			Borders: core.Edges{Bottom: 1}, BorderColors: core.EdgeColors{Bottom: core.ColorBorder},
		},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return pageByID(s.page.Get()).Title },
				Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: core.ColorText}},
			core.Text{Content: "·", Style: core.Style{FontSize: 14, Color: core.ColorTextMuted}},
			core.Text{ContentFunc: func() string { return pageByID(s.page.Get()).Desc },
				Style: core.Style{FontSize: 12.5, Color: core.ColorTextMuted}, MaxLines: 1},
			core.Show{
				When: func() bool { return strings.HasPrefix(s.page.Get(), "fleet:") },
				Then: func(*core.Scope) core.Node { return fleetControls },
			},
			core.Show{
				When: func() bool { return !strings.HasPrefix(s.page.Get(), "fleet:") },
				Then: func(*core.Scope) core.Node { return localControls },
			},
		},
	}
}

// ---- tray ----

func (s *Shell) setupTray() {
	icon := embeddedTrayIcon
	s.tray = desktop.NewTray(s.app, desktop.TrayOptions{
		Icon:    icon,
		Tooltip: "Vigil · 本机与服务器监控",
		Menu:    s.trayMenu,
	})
	if s.tray == nil {
		s.logf("警告：系统托盘不可用")
		return
	}
	s.logf("原生系统托盘注册成功")
	s.app.Effect(func() {
		tip := fmt.Sprintf("Vigil · 内存 %.0f%% · CPU %.0f%%", s.local.MemPercent(), s.local.CPUPercent())
		if s.fleet.Connected() {
			tip += " · 服务端在线"
		}
		if tip != s.lastTip {
			s.lastTip = tip
			s.tray.SetTooltip(tip)
		}
	})
}

func (s *Shell) trayMenu() []desktop.MenuItem {
	return []desktop.MenuItem{
		{Label: "显示主窗口", OnSelect: s.showMain},
		{Label: "隐藏到托盘", OnSelect: s.hideMain},
		{Separator: true},
		{Label: "本机总览", OnSelect: func() { s.navigate("local:overview") }},
		{Label: "系统清理", OnSelect: func() { s.navigate("local:clean") }},
		{Label: "常用优化", OnSelect: func() { s.navigate("local:tweaks") }},
		{Separator: true},
		{Label: "服务器总览", OnSelect: func() { s.navigate("fleet:overview") }},
		{Label: "实时监控", OnSelect: func() { s.navigate("fleet:realtime") }},
		{Label: "趋势回溯", OnSelect: func() { s.navigate("fleet:trends") }},
		{Separator: true},
		{Label: "整理内存", OnSelect: func() { s.local.RunMemoryTrim() }},
		{Label: "扫描垃圾", OnSelect: func() { s.local.ScanJunk() }},
		{Separator: true},
		{Label: "切换深/浅色", OnSelect: s.toggleDark},
		{Label: "打开网页版", OnSelect: s.fleet.OpenWeb},
		{Label: "设置", OnSelect: s.fleet.OpenSettings},
		{Separator: true},
		{Label: "退出 Vigil", OnSelect: s.quit},
	}
}
