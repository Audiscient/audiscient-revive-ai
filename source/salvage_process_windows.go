//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// Explicitly requested assistant commands run behind the native progress UI, without flashing a
// separate console. CommandContext still owns cancellation and process exit.
func setSalvageProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
