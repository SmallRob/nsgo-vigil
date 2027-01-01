//go:build darwin

package platform

import "os/exec"

func configureCmd(cmd *exec.Cmd) {}

// decodeOutput is a no-op off Windows: command output is already UTF-8.
func decodeOutput(b []byte) string { return string(b) }
