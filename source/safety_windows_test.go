//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeMoveTwoCopiesResumeAndCleanup(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	d := map[string]string{"settings.json": "{}\x00", "config.toml": "model=\"demo2\"\n\x00", "state_5.sqlite": string(invalidDB()), roll("gap"): verifiedMsg + "\x00\x00\n" + verifiedReply}
	for n, v := range d {
		put(t, root, n, []byte(v))
	}
	put(t, root, "preferences.json", []byte("{}"))
	p := filepath.Join(root, "settings.json")
	h, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	old, _ := h.Stat()
	h.Close()
	s, e := checkFiles(ctx, root, nil)
	if e != nil {
		t.Fatal(e)
	}
	b, e := buildPlan(ctx, s, out, nil, true, pickEligibleForTest(s))
	if e != nil || b.heldCount() != len(d) || b.selected() != 2 {
		t.Fatal(e, b)
	}
	for _, r := range b.Items {
		if _, e = os.Lstat(filepath.Join(root, r.Name)); !os.IsNotExist(e) {
			t.Fatal("remained in source", r.Name, e)
		}
		if string(read(t, b.heldPath(r))) != d[r.Name] || string(read(t, b.original(r))) != d[r.Name] {
			t.Fatal("pair missing")
		}
	}
	exported, e := exportResults(ctx, exportRequest{Mode: fullMode, Root: root, Out: out, Scan: s, Batch: b}, nil)
	if e != nil || exported.Sessions != 1 || exported.Messages != 2 || exported.Gaps != 1 {
		t.Fatal("session held in safety missing in full export", exported, e)
	}
	moved, e := os.Stat(filepath.Join(b.Safety, "settings.json"))
	if e != nil || !os.SameFile(old, moved) {
		t.Fatal("not original", e)
	}
	if string(read(t, filepath.Join(root, "preferences.json"))) != "{}" {
		t.Fatal("healthy touched")
	}
	if _, e = resumeSafety(ctx, t.TempDir(), b.Folder, nil); e == nil {
		t.Fatal("wrong root")
	}
	b, e = resumeSafety(ctx, root, b.Folder, nil)
	if e != nil || b.heldCount() != len(d) || b.selected() != 0 || b.count(readyState) != 3 {
		t.Fatal(e, b)
	}
	for i := range b.Items {
		b.Items[i].Selected = b.Items[i].State == readyState
	}
	if e = b.act(batchRestore, false, nil); e == nil {
		t.Fatal("no approval")
	}
	if e = b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if strings.TrimSpace(string(read(t, p))) != "{}" || b.heldCount() != 1 || b.reclaimable() == 0 {
		t.Fatal(b)
	}
	if e = b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	if e = b.act(batchReturn, true, nil); e != nil {
		t.Fatal(e)
	}
	if e = b.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	for _, r := range b.Items {
		if string(read(t, b.heldPath(r))) != d[r.Name] || string(read(t, b.original(r))) != d[r.Name] || string(read(t, filepath.Join(root, r.Name))) != d[r.Name] {
			t.Fatal("original or safety pair lost", r)
		}
	}
}
func TestSafeMoveRejectRecreatedOrChangedFiles(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	for _, kind := range []string{"live", "backup", "moved", "prepared", "before"} {
		ctx := context.Background()
		root, out := t.TempDir(), t.TempDir()
		put(t, root, "config.toml", []byte("model=\"demo\"\n\x00"))
		p := put(t, root, "settings.json", []byte("{}\x00"))
		s, e := checkFiles(ctx, root, nil)
		if e != nil {
			t.Fatal(e)
		}
		if kind == "before" {
			if e = os.WriteFile(p, []byte("changed before"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		b, e := buildPlan(ctx, s, out, nil, true, pickEligibleForTest(s))
		if e != nil {
			t.Fatal(e)
		}
		r := repairByName(t, &b, "settings.json")
		if kind == "before" {
			if r.Held || string(read(t, p)) != "changed before" {
				t.Fatal("stale move")
			}
			continue
		}
		q := map[string]string{"live": p, "backup": b.original(*r), "moved": b.heldPath(*r), "prepared": b.ready(*r)}[kind]
		if e = os.WriteFile(q, []byte("changed"), 0600); e != nil {
			t.Fatal(e)
		}
		if e = b.act(batchRestore, true, nil); e == nil || !strings.Contains(e.Error(), "settings.json") {
			t.Fatal(kind, e)
		}
		if _, e = os.Stat(filepath.Join(root, "config.toml")); !os.IsNotExist(e) {
			t.Fatal("partial write")
		}
		if string(read(t, q)) != "changed" {
			t.Fatal(kind)
		}
	}
}

func pickEligibleForTest(s ScanResult) repairSelection {
	p := repairSelection{}
	for _, f := range s.Findings {
		if canPick(f) {
			p[f.Relative] = f.SHA256
		}
	}
	return p
}
