package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHandCopiedFolderNames(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{".codex", "My December backup", ".codex - Copy", "Codex (4)", "Mix #1 – Décembre"} {
		dir := filepath.Join(root, n)
		put(t, dir, "config.toml", []byte("a = 5\n"))
		for _, p := range []string{dir, "  \"" + dir + "\"  ", dir + string(filepath.Separator)} {
			got, e := manualBackupPath(p)
			if e != nil || got != dir {
				t.Fatal(p, got, e)
			}
		}
	}
	if _, e := manualBackupPath("relative"); e == nil {
		t.Fatal("relative folder accepted")
	}
	if _, e := manualBackupPath(filepath.Join(root, "not here")); e == nil {
		t.Fatal("missing folder")
	}
	if _, e := manualBackupPath(filepath.Join(root, ".codex", "config.toml")); e == nil {
		t.Fatal("accepted a file")
	}
}
func TestBackupContainingCodex(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".codex")
	put(t, dir, "config.toml", []byte("a = 5\n"))
	got, e := manualBackupPath(root)
	if e != nil || got != dir {
		t.Fatal(got, e)
	}
	if checkSeparation(dir, t.TempDir(), got) == nil {
		t.Fatal("parent selection bypassed active-folder protection")
	}
	if checkSeparation(t.TempDir(), dir, got) == nil {
		t.Fatal("saved in source")
	}
	put(t, root, filepath.Join("codex", "history.jsonl"), []byte("{}\n"))
	if _, e = manualBackupPath(root); e == nil {
		t.Fatal("ambiguous backup resolved silently")
	}
	if _, e = manualBackupPath(dir); e != nil {
		t.Fatal("direct pick", e)
	}
	put(t, root, "history.jsonl", []byte("{}\n"))
	if got, e = manualBackupPath(root); e != nil || got != root {
		t.Fatal("ignored the direct layout")
	}
}
func TestBackupPathDoesNotSearchUnrelatedFolders(t *testing.T) {
	root := t.TempDir()
	put(t, root, filepath.Join("unrelated", ".codex", "history.jsonl"), []byte("{}\n"))
	if got, e := manualBackupPath(root); e != nil || got != root {
		t.Fatal("searched unrelated folders", got, e)
	}
	if e := os.Symlink(t.TempDir(), filepath.Join(root, ".codex")); e == nil {
		if _, e = manualBackupPath(root); e == nil {
			t.Fatal("followed a symbolic link")
		}
	}
}
func TestBackupIndexIsolation(t *testing.T) {
	live, cp, out := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{live, cp} {
		if ix := backupIndex(filepath.Join(d, "settings.json"), live, out, cp, false); ix.path != "" {
			t.Fatal("index within a source", ix.path)
		}
	}
	settings := filepath.Join(t.TempDir(), "settings.json")
	ix := backupIndex(settings, live, out, cp, false)
	if ix.path == "" || ix.path == loadScanIndex(settings, live, out, cp, false).path || ix.path == loadScanIndex(settings, cp, out, "", false).path {
		t.Fatal("index collision")
	}
}
