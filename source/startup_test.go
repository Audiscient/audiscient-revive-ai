package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStartupQuickDiscoveryDoesNotEnumerateOtherProfiles(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "current")
	other := filepath.Join(base, "other", ".codex")
	moved := filepath.Join(base, "custom")
	for _, d := range []string{filepath.Join(home, ".codex"), other, moved} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", moved)
	for _, k := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(k, "")
	}
	d := discoverQuick(context.Background())
	if d.Deep || d.Cancelled || len(d.Roots) != 2 || rootKey(d.Roots[0]) != rootKey(moved) || rootKey(d.Roots[1]) != rootKey(filepath.Join(home, ".codex")) {
		t.Fatalf("unexpected startup discovery: %+v", d)
	}
	for _, p := range d.Roots {
		if rootKey(p) == rootKey(other) {
			t.Fatal("startup visited another profile")
		}
	}
}

func TestStartupQuickDiscoveryMissingAndCancelled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"CODEX_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(k, "")
	}
	d := discoverQuick(context.Background())
	if len(d.Roots) != 0 || d.Deep {
		t.Fatalf("unexpected fallback: %+v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d := discoverQuick(ctx); !d.Cancelled || len(d.Roots) != 0 {
		t.Fatalf("canceled startup: %+v", d)
	}
}

func TestScanCancellationNoPartialResults(t *testing.T) {
	root := t.TempDir()
	p := put(t, root, "history.jsonl", goodRecords())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := scanContext(ctx, root, func(string, int, int) { cancel() })
	if !errors.Is(err, context.Canceled) || len(s.Findings) != 0 {
		t.Fatalf("canceled scan returned usable findings: %+v %v", s, err)
	}
	if string(read(t, p)) != string(goodRecords()) {
		t.Fatal("source changed")
	}
	s, err = scanContext(ctx, filepath.Join(root, "not-there"), nil)
	if !errors.Is(err, context.Canceled) || len(s.Findings) != 0 {
		t.Fatalf("pre-canceled scan accessed root: %+v %v", s, err)
	}
}

func TestResultPagesPreserveFindingIndices(t *testing.T) {
	ids := make([]int, 1001)
	for i := range ids {
		ids[i] = i*3 + 7
	}
	for page := 0; page < 6; page++ {
		v, p, n := resultsPage(ids, page)
		if p != page || n != 6 || len(v) > resultsPageSize || len(v) == 0 {
			t.Fatalf("bad page %d (%d/%d, %d)", page, p, n, len(v))
		}
		for i, id := range v {
			if id != ids[page*resultsPageSize+i] {
				t.Fatal("incorrect selected source index")
			}
		}
	}
	v, p, n := resultsPage(ids, 999)
	if p != 5 || n != 6 || len(v) != 1 || v[0] != ids[1000] {
		t.Fatal("page clamp failed")
	}
	if v, p, n := resultsPage(nil, 5); len(v) != 0 || p != 0 || n != 0 {
		t.Fatal("empty result handling failed")
	}
}
