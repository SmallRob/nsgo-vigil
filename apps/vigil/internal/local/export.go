package local

import (
	"github.com/nsgo-dev/nsgo-ui/pkg/alertdialog"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

// New creates the local-device store and restores its persisted settings.
func New(cx, app *core.Scope, sys platform.System, cfgDir string, logf func(string, ...any)) *Store {
	return newStore(cx, app, sys, cfgDir, logf)
}

// Bootstrap starts sampling and background scans.
func (s *Store) Bootstrap() { s.bootstrap() }

// Page renders one local page by its unprefixed ID.
func (s *Store) Page(cx *core.Scope, id string) core.Node {
	switch id {
	case "tweaks":
		return s.tweaksPage(cx)
	case "clean":
		return s.cleanPage(cx)
	case "processes":
		return s.processesPage(cx)
	case "autostart":
		return s.autostartPage(cx)
	case "diag":
		return s.diagPage(cx)
	default:
		return s.overviewPage(cx)
	}
}

// Overlay renders the toaster and the confirmation host for local pages.
func (s *Store) Overlay(cx *core.Scope) core.Node {
	return core.Group{
		s.toasterNode(),
		alertdialog.Confirmations{Confirmer: s.confirm, Dialog: s.confirmDialog},
	}
}

// Refresh reloads the live data and rescans junk opportunities.
func (s *Store) Refresh() { s.refreshAll() }

// SetDark updates the appearance signal used by the shared shell and charts.
func (s *Store) SetDark(dark bool) { s.dark.Set(dark) }

// SetPage selects a local page without notifying the navigation callback.
func (s *Store) SetPage(id string) { s.page.Set(id) }

// OnNavigate registers the callback used when a local page navigates itself.
func (s *Store) OnNavigate(fn func(string)) { s.onNavigate = fn }

// MachineInfo returns the detected platform details for the shared shell.
func (s *Store) MachineInfo() platform.Info { return s.info }

// MemPercent returns current physical memory usage in percent.
func (s *Store) MemPercent() float64 { return s.mem.Get().UsedFraction() * 100 }

// CPUPercent returns the latest CPU usage in percent.
func (s *Store) CPUPercent() float64 { return s.cpu.Get() }

// EnabledTweaks returns the number of active optimization switches.
func (s *Store) EnabledTweaks() int { return s.enabledTweakCount() }

// RunMemoryTrim starts a manual memory trim (used by the tray menu).
func (s *Store) RunMemoryTrim() { s.runCleanMemory(false, "手动整理") }

// ScanJunk starts a junk scan (used by the tray menu).
func (s *Store) ScanJunk() { s.scanJunk(false) }

// ScrollTop scrolls the active page back to its top.
func (s *Store) ScrollTop() { s.pageScroll.ScrollTo(core.Point{}, false) }
