package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func historyFixture(t *testing.T) repairBatch {
	t.Helper()
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "config.toml", []byte("model = \"demo3\"\n\x00\x00"))
	put(t, root, "settings.json", []byte("{\"x\":1}\x00"))
	b := testPrepare(t, root, out)
	if b.selected() != 2 {
		t.Fatal(b)
	}
	return b
}
func expectBefore(t *testing.T, b repairBatch) {
	t.Helper()
	for _, r := range b.Items {
		if !matchesCopy(filepath.Join(b.Root, r.Name), r.OldHash, r.OldSize) || !matchesCopy(b.original(r), r.OldHash, r.OldSize) {
			t.Fatal("original was lost", r.Name)
		}
	}
}
func TestUndoReopenAfterCleanupAndScan(t *testing.T) {
	b := historyFixture(t)
	b.Items[1].Selected = false
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	b.Items[1].Selected = true
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if e := b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	testCheck(t, b.Root)
	v, e := reviewUndo(b.Root, b.Out)
	if e != nil || v.Pending || len(v.Batch.Items) != 2 {
		t.Fatal(v, e)
	}
	if v.Batch.act(batchUndo, false, nil) == nil {
		t.Fatal("no consent")
	}
	for _, x := range b.Items {
		if !matchesCopy(filepath.Join(b.Root, x.Name), x.NewHash, x.NewSize) {
			t.Fatal("preview changed live bytes")
		}
	}
	if e = v.Batch.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	expectBefore(t, b)
	if _, e = reviewUndo(b.Root, b.Out); e == nil {
		t.Fatal("duplicate undo")
	}
	if v.Batch.act(batchUndo, true, nil) == nil {
		t.Fatal("stale dialog accepted")
	}
}
func TestInterruptedRestoreAndInterruptedUndo(t *testing.T) {
	for _, operation := range []string{batchRestore, batchUndo} {
		t.Run(operation, func(t *testing.T) {
			b := historyFixture(t)
			if operation == batchUndo {
				if e := b.act(batchRestore, true, nil); e != nil {
					t.Fatal(e)
				}
			}
			// Emulate abrupt process exit precisely between the two confirmed writes.
			if _, e := beginHistory(b, operation); e != nil {
				t.Fatal(e)
			}
			if e := b.changeOne(&b.Items[0], operation); e != nil {
				t.Fatal(e)
			}
			if historyNotice(b.Root, b.Out) == "" {
				t.Fatal("silent interruption")
			}
			if _, e := beginHistory(b, batchRestore); e == nil {
				t.Fatal("pending history overwritten")
			}
			v, e := reviewUndo(b.Root, b.Out)
			if e != nil || !v.Pending || v.Already != 1 || len(v.Batch.Items) != 1 {
				t.Fatal(v, e)
			}
			if e = v.Batch.act(batchUndo, true, nil); e != nil {
				t.Fatal(e)
			}
			expectBefore(t, b)
			if historyNotice(b.Root, b.Out) != "" {
				t.Fatal("interruption not resolved")
			}
		})
	}
}
func TestInterruptedBeforeFirstWrite(t *testing.T) {
	b := historyFixture(t)
	if _, e := beginHistory(b, batchRestore); e != nil {
		t.Fatal(e)
	}
	v, e := reviewUndo(b.Root, b.Out)
	if e != nil || !v.Pending || v.Already != 2 || len(v.Batch.Items) != 0 {
		t.Fatal(v, e)
	}
	if acknowledgeHistory(v.Batch, false) == nil {
		t.Fatal("missing approval")
	}
	if e = acknowledgeHistory(v.Batch, true); e != nil {
		t.Fatal(e)
	}
	if acknowledgeHistory(v.Batch, true) == nil || historyNotice(b.Root, b.Out) != "" {
		t.Fatal("stale confirmation")
	}
	expectBefore(t, b)
}
func TestUndoProtectsEditsAndTamperedHistory(t *testing.T) {
	b := historyFixture(t)
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	v, e := reviewUndo(b.Root, b.Out)
	if e != nil {
		t.Fatal(e)
	}
	x := b.Items[1]
	p := filepath.Join(b.Root, x.Name)
	replacement := read(t, p)
	edit := []byte("newer changes")
	put(t, b.Root, x.Name, edit)
	if _, e = reviewUndo(b.Root, b.Out); e == nil {
		t.Fatal("offered undo despite changes")
	}
	if v.Batch.act(batchUndo, true, nil) == nil || !bytes.Equal(read(t, p), edit) || !matchesCopy(filepath.Join(b.Root, b.Items[0].Name), b.Items[0].NewHash, b.Items[0].NewSize) {
		t.Fatal("unsafe partial undo")
	}
	put(t, b.Root, x.Name, replacement)
	original := read(t, b.original(x))
	if e = os.WriteFile(b.original(x), edit, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = reviewUndo(b.Root, b.Out); e == nil {
		t.Fatal("changed original accepted")
	}
	if e = os.WriteFile(b.original(x), original, 0600); e != nil {
		t.Fatal(e)
	}
	h, e := readHistory(b.Root, b.Out)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(h.raw, []byte(x.Name)) || h.receipt.validate(t.TempDir(), b.Out) == nil || h.receipt.validate(b.Root, t.TempDir()) == nil {
		t.Fatal("unbound receipt")
	}
	a := h.receipt
	a.Entries[0].Name = filepath.Join("..", "settings.json")
	if a.validate(b.Root, b.Out) == nil {
		t.Fatal("path escape")
	}
	h.raw[len(h.raw)/2] ^= 1
	if e = os.WriteFile(h.path, h.raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = reviewUndo(b.Root, b.Out); e == nil || v.Batch.act(batchUndo, true, nil) == nil || !bytes.Equal(read(t, p), replacement) {
		t.Fatal("modified receipt accepted")
	}
}
func TestEmptyBackupLookupIsReviewOnly(t *testing.T) {
	root, out, copyRoot := t.TempDir(), t.TempDir(), t.TempDir()
	name := "settings.json"
	live := put(t, root, name, nil)
	good := []byte("{\"ok\":true}\n")
	saved := put(t, copyRoot, name, good)
	s := testCheck(t, root)
	f := find(t, s, name)
	if canPick(f) || needsRepair(f) || f.VerifiedIssue {
		t.Fatal("empty file treated as damage", f)
	}
	for _, manual := range []string{copyRoot, ""} {
		if manual == "" {
			put(t, filepath.Join(updateStore(out, root), "snapshots", "2026-demo"), name, good)
		}
		matches, e := bestBackups(context.Background(), root, out, manual, s, repairBatch{}, nil)
		m := matches.Items[name]
		if e != nil || !m.Usable || !m.InspectOnly || m.SHA256 != hash(good) || m.stillValid(repairBatch{Root: root, Out: out}, repairItem{Name: name, OldHash: f.SHA256, Kind: f.Kind}) {
			t.Fatal(e, m)
		}
	}
	if len(read(t, live)) != 0 || !bytes.Equal(read(t, saved), good) {
		t.Fatal("search mutated data")
	}
}

// Exercise actual OS teardown without a deferred unlock. A future run
// should be able to take the store lock after an unclean exit.
func TestKernelLockReleasedOnExit(t *testing.T) {
	const key = "BELONG_SYNTHETIC_EXIT_TEST"
	if dir := os.Getenv(key); dir != "" {
		if filepath.Base(dir) != "exit-lock" {
			t.Fatal("unexpected test directory")
		}
		if _, err := storeLock(dir); err != nil {
			t.Fatal(err)
		}
		os.Exit(73)
	}
	dir := filepath.Join(t.TempDir(), "exit-lock")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestKernelLockReleasedOnExit$")
	cmd.Env = append(os.Environ(), key+"="+dir)
	if err := cmd.Run(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 73 {
		t.Fatal("child did not simulate exit", err)
	}
	unlock, e := storeLock(dir)
	if e != nil {
		t.Fatal(e)
	}
	unlock()
}

func TestInterruptedAfterFinalWrite(t *testing.T) {
	for _, operation := range []string{batchRestore, batchUndo} {
		t.Run(operation, func(t *testing.T) {
			b := historyFixture(t)
			if operation == batchUndo {
				if e := b.act(batchRestore, true, nil); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := beginHistory(b, operation); e != nil {
				t.Fatal(e)
			}
			for i := range b.Items {
				if e := b.changeOne(&b.Items[i], operation); e != nil {
					t.Fatal(e)
				}
			}
			v, e := reviewUndo(b.Root, b.Out)
			if e != nil || !v.Pending {
				t.Fatal(v, e)
			}
			if operation == batchRestore {
				if len(v.Batch.Items) != 2 {
					t.Fatal("missed replacements")
				}
				if e = v.Batch.act(batchUndo, true, nil); e != nil {
					t.Fatal(e)
				}
			} else {
				if len(v.Batch.Items) != 0 || v.Already != 2 {
					t.Fatal("repeated undo")
				}
				if e = acknowledgeHistory(v.Batch, true); e != nil {
					t.Fatal(e)
				}
			}
			expectBefore(t, b)
		})
	}
}
