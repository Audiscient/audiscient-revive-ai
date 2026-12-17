//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeforeChangeRestoreAndUndo(t *testing.T) {
	b := historyFixture(t)
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if e := b.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	expectBefore(t, b)
	for _, r := range b.Items {
		for _, a := range []string{batchRestore, batchUndo} {
			list, e := filepath.Glob(filepath.Join(b.Folder, beforeChanges, a+"-*", r.Name))
			digest, n := r.OldHash, r.OldSize
			if a == batchUndo {
				digest, n = r.NewHash, r.NewSize
			}
			if e != nil || len(list) != 1 || !matchesCopy(list[0], digest, n) {
				t.Fatal("missing saved version", a, r.Name, list, e)
			}
		}
	}
}
func TestBeforeChangeFailureBlocksWholeSelection(t *testing.T) {
	b := historyFixture(t)
	put(t, b.Folder, beforeChanges, []byte("existing data"))
	if e := b.act(batchRestore, true, nil); e == nil || !strings.Contains(e.Error(), "automatic backup") {
		t.Fatal("expected backup failure", e)
	}
	expectBefore(t, b)
	if string(read(t, filepath.Join(b.Folder, beforeChanges))) != "existing data" {
		t.Fatal("existing file overwritten")
	}
}
func TestBeforeChangeRejectsLateTampering(t *testing.T) {
	b := historyFixture(t)
	var changed bool
	e := b.act(batchRestore, true, func(msg string, i, n int) {
		if i != 2 || !strings.HasPrefix(msg, "Verifying ") {
			return
		}
		matches, _ := filepath.Glob(filepath.Join(b.Folder, beforeChanges, "Restore-*", b.Items[0].Name))
		if len(matches) != 1 {
			t.Fatal(matches)
		}
		if err := os.WriteFile(matches[0], []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		changed = true
	})
	if !changed || e == nil || !strings.Contains(e.Error(), "backup changed") {
		t.Fatal("changed automatic backup accepted", e)
	}
	expectBefore(t, b)
}
