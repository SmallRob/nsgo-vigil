//go:build windows

package fleet

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func sysProcAttrNoWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// openTarget hands a URL or file to the shell's default handler. ShellExecute
// starts GUI handlers (browser, Notepad) in their normal visible window.
func openTarget(target string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
