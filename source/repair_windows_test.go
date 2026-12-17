//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEasyWindowsSQLiteCheck(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	db := put(t, root, "state_5.sqlite", testDatabase)
	healthyDB := testCheck(t, root)
	if f := find(t, healthyDB, "state_5.sqlite"); f.Status != healthy {
		t.Fatal(f)
	}
	r, e := saveSnapshot(ctx, healthyDB, out, false, nil)
	if e != nil || len(r.Files) != 1 {
		t.Fatal(e, r)
	}
	d := bytes.Clone(testDatabase)
	d[100] = 0
	put(t, root, "state_5.sqlite", d)
	if f := find(t, testCheck(t, root), "state_5.sqlite"); !f.VerifiedIssue || f.Status != backupNeeded {
		t.Fatal(f)
	}
	b := testPrepare(t, root, out)
	if len(b.Items) != 1 || b.Items[0].State != readyState || b.selected() > 0 || b.Items[0].FromBackup == "" {
		t.Fatal(b)
	}
	if !bytes.Equal(read(t, db), d) || !bytes.Equal(read(t, b.ready(b.Items[0])), testDatabase) {
		t.Fatal("database bytes changed")
	}
	put(t, root, "state_5.sqlite-wal", []byte("not empty"))
	if f := find(t, testCheck(t, root), "state_5.sqlite"); f.Status != notValidated || f.CanBackup {
		t.Fatal(f)
	}
	b.Items[0].Selected = true
	if _, _, e = b.verifyAction(b.Items[0], batchRestore); e == nil {
		t.Fatal("active SQLite sidecar")
	}
	if len(read(t, db+"-wal")) != 9 {
		t.Fatal("modified WAL")
	}
	if err := os.Remove(db + "-wal"); err != nil {
		t.Fatal(err)
	}
	if e = checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	if e = b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(read(t, db), testDatabase) {
		t.Fatal("wrong installed version")
	}
	if e = b.act(batchUndo, true, nil); e != nil || !bytes.Equal(read(t, db), d) {
		t.Fatal(e)
	}
}

func TestEasyWindowsRestoreCleanupUndo(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	root, out := t.TempDir(), t.TempDir()
	d := map[string]string{"config.toml": "model = \"demo3\"\n\x00\x00", "settings.json": "{\"x\":1}\x00", roll("gap"): verifiedMsg + "\x00\n" + verifiedReply}
	for n, s := range d {
		put(t, root, n, []byte(s))
	}
	b := testPrepare(t, root, out)
	if b.selected() != 2 {
		t.Fatal(b.Items)
	}
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if b.count(installedState) != 2 || b.reclaimable() == 0 {
		t.Fatal(b)
	}
	if string(read(t, filepath.Join(root, roll("gap")))) != d[roll("gap")] {
		t.Fatal("unchecked touched")
	}
	repairByName(t, &b, roll("gap")).Selected = true
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if b.count(installedState) != 3 {
		t.Fatal(b.Items)
	}
	keep := put(t, b.Folder, "Ready/notes.txt", []byte("keep"))
	locals := map[string]string{}
	for _, r := range b.Items {
		locals[r.Name] = r.LocalCopy
	}
	if e := b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	if b.reclaimable() != 0 || string(read(t, keep)) != "keep" {
		t.Fatal("unsafe cleanup")
	}
	for _, r := range b.Items {
		if string(read(t, b.original(r))) != d[r.Name] {
			t.Fatal("lost original")
		}
		if _, e := os.Stat(b.ready(r)); !os.IsNotExist(e) {
			t.Fatal("staging copy survived", e)
		}
		if string(read(t, locals[r.Name])) != d[r.Name] {
			t.Fatal("cleanup removed a damaged file")
		}
	}
	if e := b.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	for n, old := range d {
		if string(read(t, filepath.Join(root, n))) != old {
			t.Fatal("undo failed", n)
		}
	}
}
func TestEasyWindowsChangesBlockAll(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "settings.json", []byte("{}\x00"))
	put(t, root, "config.toml", []byte("model=\"demo2\"\n\x00"))
	for _, what := range []string{"prepared", "original", "source"} {
		b := testPrepare(t, root, out)
		if len(b.Items) != 2 {
			t.Fatal(b)
		}
		a, last := b.Items[0], b.Items[1]
		bad := map[string]string{"prepared": b.ready(last), "original": b.original(last), "source": filepath.Join(root, last.Name)}[what]
		saved := read(t, bad)
		if e := os.WriteFile(bad, []byte("edited"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := b.act(batchRestore, true, nil); e == nil {
			t.Fatal(what, "changed copy allowed")
		}
		if !matchesCopy(filepath.Join(root, a.Name), a.OldHash, a.OldSize) {
			t.Fatal("changed the first file without validating the whole batch")
		}
		if e := os.WriteFile(bad, saved, 0600); e != nil {
			t.Fatal(e)
		}
	}
	b := testPrepare(t, root, out)
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	r := b.Items[0]
	if e := os.WriteFile(b.ready(r), []byte("my own changes"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := b.act(batchClean, true, nil); e == nil {
		t.Fatal("modified duplicate removed")
	}
	if string(read(t, b.ready(r))) != "my own changes" {
		t.Fatal("edited content lost")
	}
	put(t, root, r.Name, []byte("newer data"))
	if e := b.act(batchUndo, true, nil); e == nil {
		t.Fatal("undo overwrote newer source")
	}
}
