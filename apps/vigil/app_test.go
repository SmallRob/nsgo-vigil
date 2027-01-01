package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

func startVigil(t *testing.T, page string, opts ...nsgotest.Option) (*nsgotest.App, *fakeBackend, *fakeSystem, string) {
	t.Helper()
	cfg := t.TempDir()
	fakeSys := newFakeSystem()
	fakeSys.mu.Lock()
	fakeSys.info.ConfigDir = cfg
	fakeSys.mu.Unlock()
	prev := newSystem
	newSystem = func(string) platform.System { return fakeSys }
	t.Cleanup(func() { newSystem = prev })

	backend := newFakeBackend(t)
	t.Setenv("VIGIL_CONFIG_DIR", cfg)
	t.Setenv("VIGIL_NO_LAUNCH", "1")
	t.Setenv("VIGIL_SERVER_DIR", t.TempDir())
	t.Setenv("VIGIL_API_URL", backend.srv.URL)
	t.Setenv("VIGIL_PAGE", page)

	base := []nsgotest.Option{
		nsgotest.Size(1440, 900),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN"}),
	}
	return nsgotest.StartApp(t, App, append(base, opts...)...), backend, fakeSys, cfg
}

func hasText(app *nsgotest.App, sub string) bool {
	for _, s := range app.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestMergedNavigation walks both feature groups through the shared shell and
// verifies that in-page navigation callbacks route back to the shell.
func TestMergedNavigation(t *testing.T) {
	app, _, _, _ := startVigil(t, "local-overview")
	app.WaitFor("id:nav-local-overview", 3*time.Second)
	app.WaitFor("id:mem-gauge", 3*time.Second)
	app.WaitFor("id:trend-chart", 3*time.Second)
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "可清理垃圾") })
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "本机总览") })

	// In-page button navigation must update the shared sidebar and page host.
	app.Press("id:ov-goto-clean")
	app.WaitFor("id:junk-clean", 3*time.Second)
	app.WaitUntil(2*time.Second, func() bool { return hasText(app, "系统清理") })

	localCases := []struct {
		nav, marker, text string
	}{
		{"nav-local-tweaks", "id:tw-visual", "常用优化"},
		{"nav-local-clean", "id:junk-clean", "系统垃圾"},
		{"nav-local-processes", "id:proc-filter", "进程管理"},
		{"nav-local-autostart", "id:auto-refresh", "开机自启"},
		{"nav-local-diag", "id:diag-refresh", "环境诊断"},
		{"nav-local-overview", "id:ov-clean-mem", "可清理垃圾"},
	}
	for _, c := range localCases {
		app.Press("id:" + c.nav)
		app.WaitFor(c.marker, 4*time.Second)
		app.WaitUntil(3*time.Second, func() bool { return hasText(app, c.text) })
	}

	// Switch to the server group: topbar host selector + guard switch appear.
	app.Press("id:nav-fleet-overview")
	app.WaitFor("id:host-select", 4*time.Second)
	app.WaitFor("id:auto-guard", 4*time.Second)
	app.WaitFor("id:act-light", 4*time.Second)
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "服务器总览") })
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "内存哨兵") })

	fleetCases := []struct {
		nav, marker, text string
	}{
		{"nav-fleet-realtime", "id:rt-pause", "实时监控"},
		{"nav-fleet-trends", "id:trend-prev", "趋势回溯"},
		{"nav-fleet-apps", "id:apps-export", "应用时长"},
		{"nav-fleet-diag", "id:diag-refresh", "服务器诊断"},
		{"nav-fleet-overview", "id:act-deep", "服务器总览"},
	}
	for _, c := range fleetCases {
		app.Press("id:" + c.nav)
		app.WaitFor(c.marker, 4*time.Second)
		app.WaitUntil(3*time.Second, func() bool { return hasText(app, c.text) })
	}
}

// TestFleetAutoGuard checks the merged topbar guard switch reaches the server.
func TestFleetAutoGuard(t *testing.T) {
	app, backend, _, _ := startVigil(t, "fleet-overview")
	app.WaitFor("id:auto-guard", 3*time.Second)
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "状态良好") })
	app.Press("id:auto-guard")
	app.WaitUntil(3*time.Second, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return len(backend.putCalls) == 1
	})
	backend.mu.Lock()
	got := backend.putCalls[0]["auto_guard"]
	backend.mu.Unlock()
	if got != false {
		t.Fatalf("auto_guard PUT = %v, want false", got)
	}
	app.WaitUntil(2*time.Second, func() bool { return hasText(app, "自动守护已关闭") })
}

// TestLocalConfirmFlow checks that the local store's confirmation host still
// works while both stores mount overlays in the shared shell.
func TestLocalConfirmFlow(t *testing.T) {
	app, _, fakeSys, _ := startVigil(t, "local-clean")
	app.WaitFor("id:junk-clean", 4*time.Second)
	app.WaitUntil(4*time.Second, func() bool { return hasText(app, "扫描总量") })

	app.Press("id:junk-clean")
	app.WaitFor("id:confirm-dialog", 2*time.Second)
	app.Press("id:confirm-cancel")
	app.WaitForGone("id:confirm-dialog", 2*time.Second)
	if got := len(fakeSys.snapshot().cleanCalls); got != 0 {
		t.Fatalf("canceled cleanup still ran %d calls", got)
	}

	app.Press("id:junk-clean")
	app.WaitFor("id:confirm-dialog", 2*time.Second)
	app.Press("id:confirm-action")
	app.WaitUntil(4*time.Second, func() bool { return len(fakeSys.snapshot().cleanCalls) == 1 })
	app.WaitForGone("id:confirm-dialog", 3*time.Second)
}

// TestSettingsDialogFromMergedShell opens the fleet settings dialog via the
// shared sidebar button and switches tabs.
func TestSettingsDialogFromMergedShell(t *testing.T) {
	app, _, _, _ := startVigil(t, "local-overview")
	app.WaitFor("id:open-settings", 3*time.Second)
	app.Press("id:open-settings")
	app.WaitFor("id:settings-dialog", 3*time.Second)
	app.WaitFor("id:set-deep_threshold_pct", 3*time.Second)
	app.Press("id:tab-设置分区-storage")
	app.WaitFor("id:set-sample_retention_days", 3*time.Second)
}
