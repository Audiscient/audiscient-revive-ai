//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWindowsLockedMediaIsNotOpened(t *testing.T) {
	root := t.TempDir()
	put(t, root, "history.jsonl", goodRecords())
	p := put(t, root, filepath.Join("sessions", "2026", "12", "06", "movie.mp4"), make([]byte, 20))
	h, e := syscall.CreateFile(u16(p), syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer syscall.CloseHandle(h)
	s, e := scan(root, nil)
	if e != nil || len(s.Findings) != 1 || len(s.Warnings) != 0 {
		t.Fatalf("%+v %v", s, e)
	}
}

func TestWindowsProjectDirectoryIdentity(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	f, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !identityMatches(root, st) || identityMatches(other, st) {
		t.Fatal("Cannot reliably distinguish open project directories", e)
	}
	path := put(t, root, "sample.txt", []byte("synthetic"))
	if identityMatches(path, st) {
		t.Fatal("A file matched a directory")
	}
}
func TestWindowsLiveOperationsOnlySynthetic(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	root, out, s := scanFixture(t)
	f := find(t, s, roll("damaged"))
	p, e := preserve(s, out, false, nil)
	if e != nil || len(p.Generated) != 1 {
		t.Fatalf("%+v %v", p, e)
	}
	g := p.Generated[0]
	if _, e := applyLive(s, f, &g, out, "REPLACE", "REPLACE", true); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(read(t, filepath.Join(root, f.Relative)), trustedPair()) {
		t.Fatal("synthetic replacement invalid")
	}
	f = find(t, s, "config.toml")
	if _, e := applyLive(s, f, nil, out, "ISOLATE", "ISOLATE", true); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(root, "config.toml")); !os.IsNotExist(e) {
		t.Fatal("synthetic config not isolated")
	}
	files, e := filepath.Glob(filepath.Join(root, ".codex-recovery-*.stage.original.bak"))
	if e != nil || len(files) != 1 || !bytes.Equal(read(t, files[0]), make([]byte, 300)) {
		t.Fatal("synthetic original missing")
	}
}

func TestWindowsGuidedCompressedLiveSynthetic(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	s, f, out, raw, _, salvage := guidedFixture(t)
	p, e := prepareGuided(s, f, out, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	_, g, e := applyGuided(s, f, p, out, true)
	if e != nil || !streamTrusted(g) || g.Valid != 280 {
		t.Fatalf("%+v %v", g, e)
	}
	d, e := decodedLive(f.Relative, read(t, filepath.Join(s.Root, f.Relative)))
	if e != nil || !bytes.Equal(d, salvage) {
		t.Fatal("bad installed data", e)
	}
	if !bytes.Equal(read(t, p.Original), raw) {
		t.Fatal("external original lost")
	}
	files, e := filepath.Glob(filepath.Join(filepath.Dir(filepath.Join(s.Root, f.Relative)), ".codex-recovery-*.stage.original.bak"))
	if e != nil || len(files) != 1 || !bytes.Equal(read(t, files[0]), raw) {
		t.Fatal("same-directory original lost")
	}
	_, g, e = undoGuided(p, true)
	if e != nil || g.SHA256 != f.SHA256 || !bytes.Equal(read(t, filepath.Join(s.Root, f.Relative)), raw) {
		t.Fatal("synthetic undo failed", e)
	}

}
