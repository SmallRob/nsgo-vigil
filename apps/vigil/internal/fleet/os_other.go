//go:build !windows

package fleet

import (
	"os/exec"
	"runtime"
	"syscall"
)

func sysProcAttrNoWindow() *syscall.SysProcAttr { return nil }

// openTarget hands a URL or file to the platform's default handler.
func openTarget(target string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, target).Start()
}
