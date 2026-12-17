//go:build !windows

package main

import "os/exec"

func setSalvageProcess(_ *exec.Cmd) {}

func salvageGitCandidates() []string { return nil }
