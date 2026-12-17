//go:build !windows && python_toml

package main

import (
	"os/exec"
	"path/filepath"
)

func pythonCandidates() []pythonCandidate {
	var out []pythonCandidate
	for _, p := range []string{"/usr/bin/python3", "/usr/local/bin/python3", "/opt/homebrew/bin/python3", "/opt/local/bin/python3"} {
		out = append(out, pythonCandidate{p, nil})
	}
	if p, e := exec.LookPath("python3"); e == nil && filepath.IsAbs(p) {
		out = append(out, pythonCandidate{p, nil})
	}
	return out
}
func setParserProcess(_ *exec.Cmd) {}
