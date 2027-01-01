//go:build windows

package platform

import (
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// decodeOutput converts a Windows console program's output to valid UTF-8.
// Console tools such as powercfg and taskkill write in the OEM code page
// (GBK/GB18030 on Chinese Windows), which is invalid UTF-8 and used to show
// up as garbled text (and broke byte-offset parsing).
func decodeOutput(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	dec, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
	if err == nil && utf8.Valid(dec) {
		return string(dec)
	}
	return strings.ToValidUTF8(string(b), "?")
}
