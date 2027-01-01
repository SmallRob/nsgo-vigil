package fleet

import (
	"os"
	"strings"

	"github.com/nsgo-dev/nsgo-ui/pkg/alertdialog"
	"github.com/nsgo-dev/nsgo-ui/pkg/nsgoui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// New creates the fleet (server monitoring) store for the given server root.
func New(cx, app *core.Scope, serverRoot string, logf func(string, ...any)) *Store {
	api := newAPIClient(serverRoot, "127.0.0.1", 8752)
	if u := os.Getenv("VIGIL_API_URL"); u != "" {
		api.baseURL = strings.TrimRight(u, "/")
	}
	return newStore(cx, app, api, serverRoot, logf)
}

// Bootstrap restores the selected host and starts polling/SSE workers.
func (s *Store) Bootstrap() { s.bootstrap() }

// Page renders one fleet page by its unprefixed ID.
func (s *Store) Page(cx *core.Scope, id string) core.Node {
	switch id {
	case "realtime":
		return s.realtimePage(cx)
	case "trends":
		return s.trendsPage(cx)
	case "apps":
		return s.appsPage(cx)
	case "diag":
		return s.diagPage(cx)
	default:
		return s.overviewPage(cx)
	}
}

// Overlay renders toasts, confirmation host, settings and snapshot dialogs.
func (s *Store) Overlay(cx *core.Scope) core.Node {
	return core.Group{
		s.toasterNode(),
		alertdialog.Confirmations{Confirmer: s.confirm, Dialog: s.confirmDialog},
		s.settingsDialog(cx),
		s.snapshotDrawer(cx),
		s.nearDialog(cx),
	}
}

// Refresh reloads the current fleet page and shared side data.
func (s *Store) Refresh() { s.refreshAll() }

// SetDark updates the appearance signal used by charts.
func (s *Store) SetDark(dark bool) { s.dark.Set(dark) }

// SetPage selects a fleet page without notifying the shared shell.
func (s *Store) SetPage(id string) { s.page.Set(id) }

func (s *Store) setPage(id string) {
	if s.page.GetUntracked() == id {
		return
	}
	s.page.Set(id)
	_ = s.pageStored.Set(id)
	if s.onNavigate != nil {
		s.onNavigate(id)
	}
}

// OnNavigate registers the callback used when a fleet page navigates itself.
func (s *Store) OnNavigate(fn func(string)) {
	s.onNavigate = fn
}

// OpenSettings opens the fleet settings dialog.
func (s *Store) OpenSettings() { s.openSettings() }

// EnsureDaemon tries to start the optional Python server when it is not up.
func (s *Store) EnsureDaemon() error { return s.api.ensureDaemon(s.logf) }

// Connected reports whether the server API is reachable.
func (s *Store) Connected() bool { return s.connected.Get() }

// ConnectionLabel returns the short status shown in the shared sidebar.
func (s *Store) ConnectionLabel() string { return s.connLabel() }

// HostTitle returns the currently selected host name for tooltips.
func (s *Store) HostTitle() string { return s.selectedHostName() }

// PolicyState returns the current guard state key.
func (s *Store) PolicyState() string { return s.overview.Get().Policy.State.State }

// OverviewStats returns memory/CPU percentages from the latest overview.
func (s *Store) OverviewStats() (memPct, cpuPct float64) {
	ov := s.overview.Get()
	return ov.System.MemPct, ov.System.CPUPct
}

// OpenWeb opens the server's web dashboard in the default browser.
func (s *Store) OpenWeb() { openInBrowser(s.api.baseURL) }

// ScrollTop scrolls the active page back to its top.
func (s *Store) ScrollTop() { s.pageScroll.ScrollTo(core.Point{}, false) }

// HostSelectorNode renders the fleet host selector for the shared topbar.
func (s *Store) HostSelectorNode() core.Node {
	return nsgoui.Select[string]{
		Label:    "监控主机",
		TestID:   "host-select",
		Value:    func() string { return s.hostID.Get() },
		OnChange: s.selectHost,
		OptionsFunc: func() []ui.Option[string] {
			hosts := s.hosts.Get()
			cur := s.currentHost.Get()
			opts := []ui.Option[string]{{Value: "", Label: "本机 · " + hostNameOf(hosts, cur)}}
			for _, h := range hosts {
				if h.ID == cur {
					continue
				}
				opts = append(opts, ui.Option[string]{Value: h.ID, Label: h.Name})
			}
			return opts
		},
		Style: core.Style{Height: core.Pt(30), FontSize: 12.5, Width: core.Pt(168), Padding: core.Symmetric(4, 8)},
	}
}

// ConnectionDotNode renders the live connection indicator.
func (s *Store) ConnectionDotNode() core.Node {
	return core.HStack(core.Style{Gap: 6},
		core.Dynamic(func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Width: core.Pt(8), Height: core.Pt(8)},
				Children: []core.Node{
					core.View{StyleFunc: func() core.Style {
						c := core.ColorDanger
						if s.sseOK.Get() {
							c = core.ColorSuccess
						} else if s.connected.Get() {
							c = core.ColorWarning
						}
						return core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: c}
					}},
				},
			}
		}),
		core.Text{ContentFunc: func() string { return s.connLabel() }, Style: core.Style{FontSize: 11.5, Color: core.ColorTextMuted}},
	)
}

// AutoGuardNode renders the auto-guard switch with its policy caption.
func (s *Store) AutoGuardNode() core.Node {
	return core.HStack(core.Style{Gap: 8, Padding: core.Symmetric(4, 10), CornerRadius: 999, Background: core.ColorSurface, BorderWidth: 1, BorderColor: core.ColorBorder},
		core.Text{Content: "自动守护", Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: core.ColorText}},
		nsgoui.Switch{
			Label:    "自动守护",
			TestID:   "auto-guard",
			Size:     ui.SizeSmall,
			Checked:  func() bool { return s.settings.Get().AutoGuard },
			OnChange: s.toggleAutoGuard,
		},
		core.Icon{SVG: lucide.ShieldCheck(), Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: core.ColorTextMuted}},
	)
}
