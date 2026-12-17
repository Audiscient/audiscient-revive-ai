//go:build windows

package main

import (
	"bytes"
	"context"
	_ "embed"
	"testing"
)

//go:embed testdata/orphan.sqlite
var testOrphanDB []byte

func TestAccuracyForeignKeysAndIsolation(t *testing.T) {
	ctx := context.Background()
	live, prior, out := t.TempDir(), t.TempDir(), t.TempDir()
	name := "state_5.sqlite"
	p := put(t, live, name, testOrphanDB)
	saved := put(t, prior, name, testDatabase)
	f := checkedFile(ctx, live, name)
	if f.VerifiedIssue || f.Status == healthy || canPick(f) || !bytes.Contains([]byte(f.Detail), []byte("foreign key")) || f.CanBackup || f.CanInstall {
		t.Fatal(f.Detail)
	}
	if c, _ := verifyCopy(ctx, live, f); c.Confirmed || !bytes.Contains([]byte(c.Note), []byte("foreign key")) {
		t.Fatal(c)
	}
	plan := auditForTest(t, live, out, prior)
	if row, ok := plan.entry(name); !ok || row.Decision != retainGood || plan.Changes != 0 {
		t.Fatal(row)
	}
	if !bytes.Equal(read(t, saved), testDatabase) || !bytes.Equal(read(t, p), testOrphanDB) {
		t.Fatal("source changed")
	}
	put(t, live, name, make([]byte, 8192))
	f = checkedFile(ctx, live, name)
	if f.VerifiedIssue || canPick(f) || f.Status == healthy {
		t.Fatal("no header is inconclusive")
	}
	put(t, live, name, invalidDB())
	f = checkedFile(ctx, live, name)
	if !f.VerifiedIssue || !canPick(f) || f.Verification == "" {
		t.Fatal("a reproducible structural error should be reported", f.Detail)
	}
}
