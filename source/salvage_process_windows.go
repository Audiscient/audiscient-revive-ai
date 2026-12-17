//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Read-only Git queries run behind the native progress UI, without flashing a
// separate console. CommandContext still owns cancellation and process exit.
func setSalvageProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func salvageGitCandidates() []string {
	var paths []string
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles(x86)")} {
		if filepath.IsAbs(base) {
			paths = append(paths, filepath.Join(base, "Git", "cmd", "git.exe"), filepath.Join(base, "Git", "bin", "git.exe"))
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		paths = append(paths, filepath.Join(local, "Programs", "Git", "cmd", "git.exe"), filepath.Join(local, "Programs", "Git", "bin", "git.exe"))
	}
	return paths
}
