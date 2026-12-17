//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func exerciseExplanation(t *testing.T, shown, enabled func(int) bool, out string) {
	t.Helper()
	v := &ui.easy
	initial, ok := selectedInfo(idEasyList)
	if !ok || !shown(idExplain) || !enabled(idExplain) || !strings.Contains(textOf(ui.labels["detail"]), "Risk") {
		t.Fatal("missing explanation control")
	}
	previous := approveCopies
	defer func() { approveCopies = previous }()
	command(idExplain, 0)
	if ui.mode != modeExplain || !shown(idExplainSave) || !shown(idExplainRescan) || !strings.Contains(textOf(ui.labels["pageWhyBody"]), "normal or temporary") {
		t.Fatal("explanation unavailable")
	}
	command(idExplainRescan, 0)
	earlierUIWait(t)
	current, ok := selectedInfo(idEasyList)
	if !ok || current.path != initial.path || ui.mode != modeChecks || !strings.Contains(textOf(ui.labels["easyHelp"]), "Same result") || !strings.Contains(textOf(ui.labels["detail"]), "Rescanned") {
		t.Fatal("rescan not acknowledged", textOf(ui.labels["easyHelp"]))
	}
	before, _ := os.ReadDir(out)
	approveCopies = func(prompt string) bool { return false }
	command(idEasyMain, 0)
	after, _ := os.ReadDir(out)
	if ui.busy || len(before) != len(after) || v.copyView() {
		t.Fatal("decline wrote files")
	}
	command(idExplain, 0)
	pageKey(msg{Message: 0x100, WParam: 27})
	if ui.mode != modeChecks {
		t.Fatal("back lost scan")
	}
	command(idExplain, 0)
	var prompt string
	approveCopies = func(msg string) bool { prompt = msg; return true }
	command(idExplainSave, 0)
	earlierUIWait(t)
	if !v.copyView() || len(v.copies.Files) != 1 || !shown(idRevealOriginal) || v.copies.count() != 0 {
		t.Fatal("save only", textOf(ui.labels["status"]))
	}
	r := v.copies.Files[0]
	p := v.copies.preserved(r)
	if !strings.Contains(prompt, p) || !strings.Contains(textOf(ui.labels["detail"]), p) || !bytes.Equal(read(t, p), read(t, initial.path)) || r.State != "Saved" {
		t.Fatal("wrong saved file", p, prompt)
	}
	info, ok := selectedInfo(idEasyList)
	if !ok || info.copy != p {
		t.Fatal("wrong reveal path")
	}
	command(idCopyBack, 0)
}

func TestExplainRiskByFormat(t *testing.T) {
	for _, tc := range []struct {
		f    Finding
		want []string
	}{
		{Finding{Relative: "settings.json", Kind: "JSON", Status: review, JSON: &jsonAudit{jsonCounts: jsonCounts{Duplicate: 1}}}, []string{"Duplicate", "escaped", "Damage not established"}},
		{Finding{Relative: "rollout-1.jsonl.zst", Kind: "ROLLOUT", VerifiedIssue: true, JSON: &jsonAudit{jsonCounts: jsonCounts{ZeroLines: 1, Objects: 280}}}, []string{"Format problem", "Zstandard", "padding", "280", "omit"}},
		{Finding{Relative: "config.toml", Kind: "TOML", Encoding: "UTF-16", Status: review}, []string{"UTF-16", "permissions", "TOML"}},
		{Finding{Relative: "state.sqlite", Kind: "SQLite", Status: notValidated, Database: &databaseObservation{Copied: true, Passed: true, Companions: "-wal"}}, []string{"Snapshot passed", "-wal", "binary", "blocked"}},
		{Finding{Relative: "empty.json", Status: review, Kind: "JSON", SHA256: hash(nil)}, []string{"empty", "dated backup"}},
		{Finding{Relative: "settings.json", Kind: "JSON", Status: healthy}, []string{"No format error", "Leave this file alone"}},
	} {
		a := explainFinding(tc.f)
		all := a.heading + " " + a.action + " " + a.body(tc.f, "input", "out", earlierMatch{})
		for _, s := range tc.want {
			if !strings.Contains(all, s) {
				t.Errorf("missing %s in %s", s, all)
			}
		}
	}
}
func TestRescanReceipts(t *testing.T) {
	f := Finding{Kind: "JSON", Relative: "data.json", Status: notValidated, SHA256: "a"}
	s := func(f Finding) ScanResult { return ScanResult{Root: "root", Findings: []Finding{f}} }
	g := f
	g.Status = healthy
	g.SHA256 = "b"
	now := time.Now()
	for _, test := range []struct {
		after ScanResult
		want  string
	}{{s(f), "Same result"}, {s(g), "File bytes changed"}, {ScanResult{}, "no longer present"}} {
		rr := rescanMessage(s(f), test.after, f.Relative, now)
		if !strings.Contains(rr.line, test.want) || !strings.Contains(rr.line, now.Local().Format("15:04:05")) {
			t.Fatal(rr)
		}
	}
}

func TestCopiesSafetyIsNotABackupTarget(t *testing.T) {
	live, out := t.TempDir(), t.TempDir()
	for _, dir := range []string{copiesHome(out), out} {
		if checkSeparation(live, out, filepath.Join(dir, "CodexRecovery-Repairs-demo", "Originals")) == nil {
			t.Fatal("An active repair work folder is not a normal backup")
		}
	}
	if err := checkSeparation(live, out, filepath.Join(out, "Saved manual copy")); err != nil {
		t.Fatal(err)
	}
}

func TestCopiesBeforeRepairAndNoOverwrite(t *testing.T) {
	root, out, live := t.TempDir(), t.TempDir(), t.TempDir()
	ctx := context.Background()
	for _, b := range [][]byte{[]byte("{}\x00"), []byte("{}"), {}, []byte("{\"a\":1,\"a\":2}")} {
		path := put(t, root, "settings.json", b)
		s := copyInput{root, "settings.json", hash(b)}
		folder := proposeRun(out, "Copies")
		dest := filepath.Join(folder, "Originals", s.Relative)
		if !strings.Contains(copyPrompt([]copyInput{s}, folder), dest) {
			t.Fatal("missing exact destination")
		}
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Fatal("wrote before approval")
		}
		c, e := writeCopies(ctx, live, out, []copyInput{s}, nil, false, folder)
		if e != nil || c.Folder != folder || c.savedCount() != 1 || !bytes.Equal(read(t, dest), b) || !bytes.Equal(read(t, path), b) {
			t.Fatal(e, c)
		}
		if c.count() != 0 && string(b) != "{}\x00" {
			t.Fatal("unnecessary repair")
		}
		if _, e = writeCopies(ctx, live, out, []copyInput{s}, nil, false, folder); e == nil {
			t.Fatal("reused destination")
		}
		if !bytes.Equal(read(t, dest), b) {
			t.Fatal("overwrote original")
		}
	}
	if _, e := createRun(out, live, "Copies", filepath.Join(out, "forged")); e == nil {
		t.Fatal("accepted different parent")
	}
}
