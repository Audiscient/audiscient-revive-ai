//go:build windows && python_toml

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func pythonCandidates() []pythonCandidate {
	var out []pythonCandidate
	// Python Install Manager (Python 3.14+), as well as conventional installs.
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		for _, v := range []string{"3.15", "3.14", "3.13", "3.12", "3.11"} {
			for _, arch := range []string{"-64", "-arm64", "-32", ""} {
				out = append(out, pythonCandidate{filepath.Join(local, "Python", "pythoncore-"+v+arch, "python.exe"), nil})
			}
		}
	}
	// Run existing interpreter executables only; do not invoke package installers,
	// Windows Store aliases or launchers that could auto-install a runtime.
	for _, base := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Python"), os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles(x86)")} {
		if !filepath.IsAbs(base) {
			continue
		}
		for _, v := range []string{"315", "314", "313", "312", "311", "315-arm64", "314-arm64", "313-arm64", "312-arm64", "311-arm64"} {
			out = append(out, pythonCandidate{filepath.Join(base, "Python"+v, "python.exe"), nil})
		}
	}
	return out
}
func setParserProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
