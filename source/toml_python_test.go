//go:build python_toml

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestParserUnavailableDoesNotPromote(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	old := []byte("model = 'old'\n")
	put(t, root, "config.toml", old)
	p := runPreserve(t, root, out)
	if len(p.Entries) == 0 || p.Entries[0].Backup == "" {
		t.Fatal("baseline backup missing. Set CODEX_RECOVERY_PYTHON to an absolute Python 3.11+ path before testing the optional parser")
	}
	backup := p.Entries[0].Backup
	if backup == "" {
		t.Fatal(p)
	}
	t.Setenv("CODEX_RECOVERY_PYTHON", filepath.Join(t.TempDir(), "missing-python.exe"))
	b := []byte("model = 'new-longer'\n")
	put(t, root, "config.toml", b)
	f := inspectBytes("config.toml", b)
	if f.Status != review || !strings.Contains(f.Detail, "not validated") || trustedBackup("config.toml", b) {
		t.Fatal(f)
	}
	runPreserve(t, root, out)
	if !bytes.Equal(read(t, backup), old) {
		t.Fatal("unvalidated source overwrote backup")
	}
}
