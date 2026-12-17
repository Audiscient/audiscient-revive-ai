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

func auditForTest(t *testing.T, live, out, cp string) *updatePlan {
	t.Helper()
	s := testCheck(t, live)
	r, e := scanBoth(context.Background(), s, out, cp, false, nil)
	if e != nil || r.Plan == nil || r.Plan.Blocked != "" {
		t.Fatal(e, r.Warning)
	}
	return r.Plan
}
func doUpdateForTest(t *testing.T, p *updatePlan, out string) updateReceipt {
	t.Helper()
	r, e := updateBackup(context.Background(), p, out, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestUpdateManualSeedThenIncremental(t *testing.T) {
	root, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("chat")
	earlier := []byte(verifiedMsg)
	now := []byte(verifiedMsg + verifiedReply)
	old := put(t, cp, name, earlier)
	put(t, root, name, now)
	put(t, cp, "settings.json", []byte("{\"level\":1}"))
	put(t, root, "settings.json", []byte("{\"level\":2}\x00\x00\n"))
	put(t, cp, "session_index.jsonl", []byte(validIndexRow+"\n"))
	put(t, root, "history.jsonl", []byte(validHistory))
	put(t, root, "bad.json", []byte("{bad}"))
	put(t, root, "empty.json", nil)
	put(t, root, "auth.json", []byte("{}"))
	put(t, root, "config.toml", []byte("model='demo'\n"))
	put(t, cp, "config.toml", []byte("model='demo'\n"))
	p := auditForTest(t, root, out, cp)
	if p.Changes != 2 || p.Retained != 2 || p.Review != 2 || p.Same != 1 || len(p.Backup.Findings) != 4 {
		t.Fatal(p.summary(), len(p.Backup.Findings))
	}
	if _, err := updateBackup(context.Background(), p, out, false, nil); err == nil {
		t.Fatal("unconfirmed write")
	}
	if files, _ := os.ReadDir(out); len(files) > 0 {
		t.Fatal("read-only scan created output")
	}
	r := doUpdateForTest(t, p, out)
	if r.Added != 1 || r.Replaced != 1 || r.Retained != 3 || r.Skipped != 2 {
		t.Fatal(r.summary(), r.Entries)
	}
	first := r.Folder
	if !managedBackup(out, root, first) || latestBackup(out, root) != first {
		t.Fatal("managed backup not found")
	}
	if !bytes.Equal(read(t, old), earlier) || !bytes.Equal(read(t, filepath.Join(first, name)), now) || string(read(t, filepath.Join(first, "settings.json"))) != "{\"level\":1}" {
		t.Fatal("bad seed")
	}
	for _, n := range []string{"auth.json", "empty.json", "bad.json"} {
		if _, e := os.Stat(filepath.Join(first, n)); !os.IsNotExist(e) {
			t.Fatal(n)
		}
	}
	report := string(read(t, r.Report))
	for _, n := range []string{"bad.json", "Skipped", "Needs review", "session_index.jsonl", "Copied verified backup", "Current SHA-256"} {
		if !strings.Contains(report, n) {
			t.Fatal(n, report)
		}
	}
	unchanged := filepath.Join(first, "history.jsonl")
	before, _ := os.Stat(unchanged)
	longer := append(bytes.Clone(now), []byte(testMsg)...)
	put(t, root, name, longer)
	detected, e := scanBoth(context.Background(), testCheck(t, root), out, "", true, nil)
	if e != nil || detected.Plan.Backup.Root != first || detected.Plan.Changes != 1 {
		t.Fatal(e, detected.Plan.summary())
	}
	next := doUpdateForTest(t, detected.Plan, out)
	if next.Folder != first || next.Replaced != 1 || next.Added != 0 || next.Unchanged != 2 || next.Retained != 2 {
		t.Fatal(next.summary())
	}
	if !bytes.Equal(read(t, filepath.Join(next.Previous, name)), now) || !bytes.Equal(read(t, filepath.Join(first, name)), longer) {
		t.Fatal("prior version missing")
	}
	after, _ := os.Stat(unchanged)
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("rewrote unchanged data")
	}
	put(t, root, name, earlier)
	p = auditForTest(t, root, out, first)
	if row, _ := p.entry(name); row.Decision != retainGood {
		t.Fatal("shorter log", row.Why)
	}
	last := doUpdateForTest(t, p, out)
	if last.Replaced != 0 || !bytes.Equal(read(t, filepath.Join(first, name)), longer) {
		t.Fatal("regressed log")
	}
}

func TestUpdateProtectsDamagedChangedAndUncertain(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "session_index.jsonl", []byte(validIndexRow+"\n"))
	put(t, root, "history.jsonl", []byte(validHistory))
	put(t, root, "config.toml", []byte("model=\"demo\"\nallow_login_shell=true\n"))
	created := doUpdateForTest(t, auditForTest(t, root, out, ""), out)
	cp := created.Folder
	before := put(t, cp, "session_index.jsonl", []byte("\x00\n"))
	changed := put(t, root, "config.toml", []byte("model=\"demo\"\n"))
	put(t, root, "history.jsonl", []byte("{\"id\":1}\n"))
	p := auditForTest(t, root, out, cp)
	if row, _ := p.entry("session_index.jsonl"); row.Decision != replaceBad {
		t.Fatal(row.Why)
	}
	if row, _ := p.entry("config.toml"); row.Decision != retainGood {
		t.Fatal("dropped key", row.Why)
	}
	r := doUpdateForTest(t, p, out)
	if r.Replaced != 1 || r.Retained != 2 || string(read(t, before)) != validIndexRow+"\n" || string(read(t, filepath.Join(r.Previous, "session_index.jsonl"))) != "\x00\n" {
		t.Fatal(r.summary())
	}
	put(t, root, "session_index.jsonl", []byte(validIndexRow+"\n"+validIndexRow+"\n"))
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "session_index.jsonl"), future, future); err != nil {
		t.Fatal(err)
	}
	p = auditForTest(t, root, out, cp)
	if row, _ := p.entry("session_index.jsonl"); row.Decision != updateLive {
		t.Fatal(row.Why)
	}
	put(t, root, "session_index.jsonl", []byte("\x00\n"))
	r = doUpdateForTest(t, p, out)
	if r.Skipped != 1 || string(read(t, before)) != validIndexRow+"\n" || string(read(t, changed)) != "model=\"demo\"\n" {
		t.Fatal(r.summary())
	}
	put(t, root, "history.jsonl", []byte(validHistory+validHistory))
	p = auditForTest(t, root, out, cp)
	put(t, cp, "history.jsonl", []byte("{\"other\":1}\n"))
	r = doUpdateForTest(t, p, out)
	if r.Skipped == 0 || string(read(t, filepath.Join(cp, "history.jsonl"))) != "{\"other\":1}\n" {
		t.Fatal("target edit overwritten")
	}
}

func TestUpdateAppSnapshotAndCancel(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	ctx := context.Background()
	put(t, root, "history.jsonl", []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n"))
	snap, e := saveSnapshot(ctx, testCheck(t, root), out, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	previously := protectedCopy.Load()
	protectedCopy.Store(&snap.Folder)
	defer protectedCopy.Store(previously)
	r, e := scanBoth(ctx, testCheck(t, root), out, "", true, nil)
	if e != nil || r.Plan.Backup.Root != snap.Folder || r.Plan.Same != 1 {
		t.Fatal("missing prior app snapshot", r.Warning, e)
	}
	cp := doUpdateForTest(t, r.Plan, out).Folder
	if cp == snap.Folder {
		t.Fatal("changed immutable snapshot")
	}
	protectedCopy.Store(&cp)
	if _, err := safeOutput(cp, root); err == nil {
		t.Fatal("source accepted as destination")
	}
	p := auditForTest(t, root, out, cp)
	stopped, cancel := context.WithCancel(ctx)
	receipt, err := updateBackup(stopped, p, out, true, func(_ string, _, _ int) { cancel() })
	if err != context.Canceled || !strings.Contains(string(read(t, receipt.Report)), "Canceled") {
		t.Fatal("cancel report", err)
	}
	if !bytes.Equal(read(t, filepath.Join(snap.Folder, "history.jsonl")), []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n")) {
		t.Fatal("old snapshot modified")
	}
}
func TestUpdateFileReviewCompressed(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	name := roll("review") + ".zst"
	raw := []byte(verifiedMsg + verifiedReply)
	frame, e := encodeCheckedLog(name, raw)
	if e != nil {
		t.Fatal(e)
	}
	src := put(t, root, name, frame)
	got, e := checkOneLocally(context.Background(), root, name, out, root, true)
	if e != nil || !got.Decoded || !got.Complete || !strings.Contains(got.Summary, "Passed local checks") {
		t.Fatal(e, got.Summary)
	}
	if !bytes.Equal(read(t, filepath.Join(got.Folder, "Private-chat-reading.txt")), raw) {
		t.Fatal("decoded copy differs")
	}
	report := string(read(t, filepath.Join(got.Folder, "File-check.txt")))
	if strings.Contains(report, root) || strings.Contains(report, "vocal") || !bytes.Equal(read(t, src), frame) {
		t.Fatal("diagnostic leak")
	}
	live := t.TempDir()
	previous := protectedCopy.Load()
	protectedCopy.Store(&root)
	local, err := checkOneLocally(context.Background(), root, name, out, live, true)
	protectedCopy.Store(previous)
	if err != nil || !local.Decoded {
		t.Fatal("cannot prepare a private reading from the backup", err)
	}
	put(t, root, name, frame[:len(frame)-2])
	got, e = checkOneLocally(context.Background(), root, name, out, root, true)
	if e != nil || got.File.VerifiedIssue || !strings.HasPrefix(got.Summary, "Needs review") {
		t.Fatal("false positive", e, got.Summary)
	}
	if files, _ := os.ReadDir(got.Folder); len(files) != 1 {
		t.Fatal("exported partial private reading")
	}
	if r := doUpdateForTest(t, auditForTest(t, root, out, ""), out); r.Skipped != 1 || r.Added != 0 {
		t.Fatal(r.summary())
	}
}

func TestUpdateImportedChatGPTChecks(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "settings.json", []byte("{}"))
	ctx := context.Background()
	download := put(t, t.TempDir(), "conversations.json", []byte(`[{"id":"one","title":"Notes","current_node":"a","mapping":{"a":{"message":{"author":{"role":"user"},"content":{"content_type":"text","parts":["Private sample message"]}}}}}]`))
	g, e := recoverChatGPT(ctx, download, out, root, nil)
	if e != nil || len(g.Chats.Rows) != 1 {
		t.Fatal(e)
	}
	res, e := scanDesktop(ctx, testCheck(t, root), out, "", false, &g, nil)
	if e != nil || len(res.Plan.Export) != 4 {
		t.Fatal(e, res.Plan)
	}
	for _, x := range res.Plan.Export {
		if x.Status != "Verified" {
			t.Fatal(x)
		}
	}
	put(t, g.Chats.Root, g.Chats.Rows[0].Relative, []byte("changed"))
	if e = res.Plan.checkExport(ctx, &g, nil); e != nil || res.Plan.Export[3].Status != skipCheck {
		t.Fatal(e, res.Plan.Export)
	}
	r := doUpdateForTest(t, res.Plan, out)
	csv := string(read(t, r.Report))
	if !strings.Contains(csv, "ChatGPT / Saved export") || strings.Contains(csv, "Private sample message") || r.Added != 1 {
		t.Fatal(csv)
	}
	if content, _ := os.ReadDir(r.Folder); len(content) != 1 || content[0].Name() != "settings.json" {
		t.Fatal("export put inside Codex")
	}
}
func TestUpdateComparisonConservative(t *testing.T) {
	root, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, root, "settings.json", []byte("{\"feature\":{\"b\":42}}"))
	put(t, cp, "settings.json", []byte("{\"feature\":{\"a\":42}}"))
	put(t, root, "history.jsonl", []byte(validHistory+validHistory))
	put(t, cp, "history.jsonl", []byte(validHistory))
	put(t, cp, "state.json", nil)
	put(t, root, "state.json", []byte("{}"))
	put(t, root, roll("same"), []byte(verifiedMsg))
	frame, _ := encodeCheckedLog(roll("same")+".zst", []byte(verifiedMsg))
	put(t, cp, roll("same")+".zst", frame)
	p := auditForTest(t, root, out, cp)
	for key, action := range map[string]string{"settings.json": retainGood, "history.jsonl": updateLive, "state.json": skipCheck, roll("same"): skipCheck, roll("same") + ".zst": retainGood} {
		if r, ok := p.entry(key); !ok || r.Decision != action {
			t.Fatal(key, action, r.Decision, r.Why)
		}
	}
}
