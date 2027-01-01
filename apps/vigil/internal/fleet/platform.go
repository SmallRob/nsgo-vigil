package fleet

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// resolveServerDir locates the optional Vigil server app (apps/server).
func resolveServerDir() string {
	if v := os.Getenv("VIGIL_SERVER_DIR"); v != "" {
		return v
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 4 && dir != ""; i++ {
			for _, c := range []string{dir, filepath.Join(dir, "apps", "server")} {
				if fi, err := os.Stat(filepath.Join(c, "main.py")); err == nil && !fi.IsDir() {
					return c
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "."
}

var (
	logMu   sync.Mutex
	logPath string
)

func initLog(root string) func(string, ...any) {
	logPath = filepath.Join(root, "logs", "fleet.log")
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
