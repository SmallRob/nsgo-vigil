package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/fleet"
	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/local"
	"github.com/nsgo-dev/nsgo-vigil/apps/vigil/internal/platform"
)

// newSystem is a variable so tests can inject a fake platform.
var newSystem = platform.New

// resolveConfigDir returns the per-user config directory for settings/logs.
func resolveConfigDir() string {
	if v := os.Getenv("VIGIL_CONFIG_DIR"); v != "" {
		return v
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "Vigil")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "Vigil")
	}
	return ".vigil"
}

// resolveServerRoot finds the optional Python server app (apps/server).
func resolveServerRoot() string {
	if v := os.Getenv("VIGIL_SERVER_DIR"); v != "" {
		return v
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 5 && dir != ""; i++ {
			candidates = append(candidates, dir, filepath.Join(dir, "apps", "server"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 4 && dir != ""; i++ {
			candidates = append(candidates, dir, filepath.Join(dir, "apps", "server"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	for _, c := range candidates {
		if isServerRoot(c) {
			return c
		}
	}
	return ""
}

func isServerRoot(dir string) bool {
	if dir == "" {
		return false
	}
	mainPy := filepath.Join(dir, "main.py")
	apiPy := filepath.Join(dir, "app", "api.py")
	if _, err := os.Stat(mainPy); err != nil {
		return false
	}
	if _, err := os.Stat(apiPy); err != nil {
		return false
	}
	return true
}

var (
	logMu sync.Mutex
)

func initLog(cfgDir string) func(string, ...any) {
	logPath := filepath.Join(cfgDir, "logs", "client.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	return func(format string, args ...any) {
		line := fmt.Sprintf("[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
		logMu.Lock()
		defer logMu.Unlock()
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = f.WriteString(line)
	}
}

// App is the application entry: it opens the main window, the tray icon and
// wires the shared shell to both feature stores.
func App(app *core.Scope) {
	cfgDir := resolveConfigDir()
	_ = os.MkdirAll(cfgDir, 0o755)
	logf := initLog(cfgDir)
	serverRoot := resolveServerRoot()
	logf("Vigil %s 启动 cfg=%s server=%s", appVersion, cfgDir, serverRoot)

	sys := newSystem(cfgDir)
	defer sys.Close()
	info := sys.Info()
	logf("平台 %s | %s | 用户 %s | 管理员=%v", info.Platform, info.OSName, info.User, info.IsAdmin)

	// Closing the last window hides to the tray instead of quitting.
	desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)

	localStore := local.New(app, app, sys, cfgDir, logf)
	fleetStore := fleet.New(app, app, serverRoot, logf)
	shell := newShell(app, localStore, fleetStore, cfgDir, logf)

	desktop.SetMainWindowFrame(app, shell.frameStored.GetUntracked())
	desktop.SetMainWindowMaximized(app, shell.maxStored.GetUntracked())

	nsgo.SetMainView(app, shell.rootView)

	if w := desktop.MainWindow(app); w != nil {
		shell.window = w
		w.OnClosing(app, func(c *desktop.WindowClosing) {
			if shell.quitting {
				return
			}
			c.Cancel()
			shell.persistFrame()
			w.Hide()
			logf("窗口关闭请求 -> 已收进托盘")
		})
	} else {
		logf("警告：未取到主窗口句柄，关闭到托盘不可用")
	}

	desktop.OnReopen(app, func() { shell.showMain() })

	shell.setupTray()
	shell.bootstrap()

	logf("初始化完成，进入事件循环")
	logf("运行模式: %s", strings.TrimSpace(modeLabel()))
}

func modeLabel() string {
	if strings.TrimSpace(os.Getenv("VIGIL_NO_LAUNCH")) != "" {
		return "manual-server"
	}
	return "auto-server"
}
