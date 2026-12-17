//go:build windows

package main

import (
	"bytes"
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

//go:embed testdata/companion.sqlite
var demoWalMain []byte

//go:embed testdata/companion.sqlite-wal
var demoWal []byte

func TestDatabasePrivateCompanions(t *testing.T) {
	ctx := context.Background()
	const name = "state_8.sqlite"
	altered := bytes.Clone(demoWal)
	altered[len(altered)-1] ^= 1
	wrongSalt := bytes.Clone(demoWal)
	wrongSalt[40] ^= 1
	header := bytes.Clone(demoWal)
	header[24] ^= 1
	cases := []struct {
		label      string
		b          []byte
		companions map[string][]byte
		pass       bool
	}{
		{"real WAL", demoWalMain, map[string][]byte{"-wal": demoWal}, true},
		{"WAL changed same length", demoWalMain, map[string][]byte{"-wal": altered}, false},
		{"WAL stale session", demoWalMain, map[string][]byte{"-wal": wrongSalt}, false},
		{"WAL checksum", demoWalMain, map[string][]byte{"-wal": header}, false},
		{"WAL no commit", demoWalMain, map[string][]byte{"-wal": demoWal[:32]}, false},
		{"shm only", testDatabase, map[string][]byte{"-shm": []byte("index")}, true},
		{"empty WAL", testDatabase, map[string][]byte{"-wal": {}}, true},
		{"empty journal", testDatabase, map[string][]byte{"-journal": {}}, true},
		{"pending rollback", testDatabase, map[string][]byte{"-journal": []byte("pending")}, false},
		{"partial WAL", demoWalMain, map[string][]byte{"-wal": demoWal[:len(demoWal)-1]}, false},
		{"short WAL", demoWalMain, map[string][]byte{"-wal": {0, 1, 2}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			root := t.TempDir()
			path := put(t, root, name, tc.b)
			for s, b := range tc.companions {
				put(t, root, name+s, b)
			}
			f := checkedFile(ctx, root, name)
			if f.Status == healthy || f.CanBackup || canPick(f) || copyEligible(f) || f.VerifiedIssue || f.Database == nil || f.Database.Passed != tc.pass || !strings.Contains(f.Detail, "Keep the database") {
				t.Fatal(f.Detail)
			}
			if tc.pass && (!f.Database.Copied || f.SHA256 != hash(tc.b)) {
				t.Fatal("unverified")
			}
			if tc.label == "real WAL" && f.Database.WALHash != hash(demoWal) {
				t.Fatal("missing WAL digest")
			}
			if dbIdle(path) == nil {
				t.Fatal("allowed a split database")
			}
			report, e := checkOneLocally(ctx, root, name, t.TempDir(), root, false)
			if e != nil || report.Chain.Confirmed || !strings.Contains(report.Summary, f.Detail) {
				t.Fatal(e, report.Summary)
			}
			if list, e := os.ReadDir(root); e != nil || len(list) != 1+len(tc.companions) {
				t.Fatal("created a live sidecar")
			}
			for s, b := range tc.companions {
				if !bytes.Equal(read(t, path+s), b) {
					t.Fatal("companion changed")
				}
			}
			if !bytes.Equal(read(t, filepath.Join(root, name)), tc.b) {
				t.Fatal("database changed")
			}
		})
	}
}

func TestDatabaseChangeRefusesSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := put(t, dir, "state.sqlite", testDatabase)
	st, _ := os.Stat(path)
	p := databasePart{info: st}
	if err := p.copyInto(context.Background(), path, filepath.Join(t.TempDir(), "check.sqlite")); err != nil {
		t.Fatal(err)
	}
	if !p.same(context.Background(), path) {
		t.Fatal("stable read")
	}
	put(t, dir, "state.sqlite", make([]byte, len(testDatabase)))
	if p.same(context.Background(), path) {
		t.Fatal("ignored a changed database")
	}
}
