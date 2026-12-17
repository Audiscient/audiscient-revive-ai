package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewExample() []byte {
	return []byte(verifiedMsg + logEntry("future_layout", "\"note\":\"demo\""))
}
func TestApproveBackupEndToEnd(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	name := roll("studio") + ".zst"
	data := fixtureFrame(t, reviewExample())
	a := put(t, root, name, data)
	stamp, _ := os.Stat(a)
	s := testCheck(t, root)
	result, e := scanDesktop(ctx, s, out, "", false, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := s.Findings[0]
	if !f.mayApprove() || f.approvedBackup() || result.Plan.Changes != 0 || result.Plan.Review != 1 || f.approvalCaption() != approveAction {
		t.Fatal("initial review", f.Detail, f.JSON)
	}
	if e = changeApproval(ctx, out, root, "", f, true); e != nil {
		t.Fatal(e)
	}
	changed, e := rescanPair(ctx, "", out, result, root, name)
	if e != nil {
		t.Fatal(e)
	}
	row, ok := changed.Plan.entry(name)
	now := row.Live
	if !ok || !now.approvedBackup() || now.Status != readable || now.Detail != f.Detail || now.CanBackup || canPick(now) || needsRepair(now) || streamTrusted(now) || now.approvalCaption() != revokeAction || row.Decision != addLive || changed.Plan.Changes != 1 || changed.Plan.Review != 0 {
		t.Fatal("updated plan", now.Detail, row.Decision, row.Why)
	}
	if _, e = updateBackup(ctx, changed.Plan, out, false, nil); e == nil {
		t.Fatal("approval alone started a write")
	}
	receipt := doUpdateForTest(t, changed.Plan, out)
	saved := filepath.Join(receipt.Folder, name)
	if receipt.Added != 1 || receipt.Skipped != 0 || !bytes.Equal(read(t, a), data) || !bytes.Equal(read(t, saved), data) {
		t.Fatal(receipt.summary(), receipt.Entries[0].Outcome)
	}
	for _, p := range []string{receipt.Report, filepath.Join(filepath.Dir(receipt.Report), "Backup-report.txt")} {
		if !strings.Contains(string(read(t, p)), approvedLabel) {
			t.Fatal("missing manual status in report")
		}
	}
	_, after, e := afterBackup(ctx, "", out, changed, receipt)
	if e != nil || !after.Plan.noWrites() || after.Plan.Same != 1 {
		t.Fatal("repeat writes after backup", e)
	}
	again := auditForTest(t, root, out, receipt.Folder)
	if !again.noWrites() || again.Same != 1 || !again.Live.Findings[0].approvedBackup() || !again.Backup.Findings[0].approvedBackup() {
		t.Fatal("approval missing after reopen", again.summary())
	}
	if e = changeApproval(ctx, out, root, receipt.Folder, again.Live.Findings[0], false); e != nil {
		t.Fatal(e)
	}
	final := auditForTest(t, root, out, receipt.Folder)
	if final.Live.Findings[0].approvedBackup() || final.Entries[0].Decision != retainGood || fileLabel(final.Live.Findings[0]) != fileLabel(f) || !bytes.Equal(read(t, saved), data) {
		t.Fatal("undo changed copies", final.summary())
	}
	afterInfo, _ := os.Stat(a)
	if !stamp.ModTime().Equal(afterInfo.ModTime()) || !bytes.Equal(read(t, a), data) {
		t.Fatal("source changed")
	}
}
func TestApproveStrictEligibility(t *testing.T) {
	ctx := context.Background()
	live, out := t.TempDir(), t.TempDir()
	for _, example := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"config.toml", []byte("model_reasoning_effort=42\n"), true},
		{"config.toml", []byte("model = "), false},
		{"config.toml", []byte("model = 'demo'\n\x00"), false},
		{"settings.json", []byte("17"), true},
		{"settings.json", []byte("{\"x\":1,\"x\":2}"), false},
		{"settings.json", []byte("{\"x\":"), false},
		{"settings.json", nil, false},
		{"settings.json", []byte{0, 0, 0}, false},
		{"sample.ndjson", []byte("{\"x\":1}\n"), true},
		{"settings.json.zst", fixtureFrame(t, []byte("{\"x\":1}")), true},
		{"history.jsonl", []byte("{\"text\":\"legacy\"}\n"), true},
		{roll("unknown"), reviewExample(), true},
		{roll("sibling-" + childKey), []byte(verifiedMsg), false},
		{roll("conflict-" + childKey), []byte(forkLog() + logEntry("session_meta", "\"id\":\""+wrongKey+"\"")), false},
		{roll("damaged"), []byte(verifiedMsg + "\x00\n" + verifiedReply), false},
		{roll("mixed"), append(reviewExample(), []byte("\x00\n")...), false},
		{roll("ambiguous"), []byte(verifiedMsg + `{"a":1,"a":2}` + "\n"), false},
		{roll("broken") + ".zst", []byte("not a frame"), false},
		{"state_5.sqlite", []byte("SQLite format 3\x00truncated"), false},
		{"auth.json", []byte("{}"), false},
	} {
		name := example.name
		file := put(t, live, name, example.data)
		f := checkedFile(ctx, live, name)
		err := changeApproval(ctx, out, live, "", f, true)
		if f.mayApprove() != example.ok || (err == nil) != example.ok {
			t.Errorf("%s allowed=%t err=%v result=%s / %s", name, example.ok, err, fileLabel(f), f.Detail)
			continue
		}
		if !bytes.Equal(read(t, file), example.data) {
			t.Fatal("source modified")
		}
		if example.ok {
			m := loadApprovals(out)
			m.attach(live, &f)
			if !f.approvedBackup() || fileLabel(f) != approvedLabel || healthIssue(f) != "" || canPick(f) || f.VerifiedIssue || f.CanInstall || f.CanIsolate {
				t.Fatal("review bypass", name)
			}
			data, e := verifiedInput(ctx, live, f, m)
			if e != nil || !bytes.Equal(data, example.data) {
				t.Fatal("not copyable", name, e)
			}
		}
	}
}
func TestApproveBoundToBytesPathFolderAndStore(t *testing.T) {
	ctx := context.Background()
	live, other, out, anotherOut := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("original")
	data := reviewExample()
	updated := bytes.Replace(data, []byte("future_layout"), []byte("custom_layout"), 1)
	if len(updated) != len(data) || bytes.Equal(updated, data) {
		t.Fatal("fixture")
	}
	path := put(t, live, name, data)
	orig := checkedFile(ctx, live, name)
	if e := changeApproval(ctx, out, live, "", orig, true); e != nil {
		t.Fatal(e)
	}
	p := auditForTest(t, live, out, "")
	if p.Changes != 1 {
		t.Fatal("no eligible files")
	}
	put(t, other, name, data)
	put(t, live, roll("different"), data)
	if auditForTest(t, live, anotherOut, "").Changes != 0 || auditForTest(t, other, out, "").Changes != 0 || auditForTest(t, live, out, "").Changes != 1 {
		t.Fatal("approval leaked across paths")
	}
	put(t, live, name, updated)
	if e := os.Chtimes(path, orig.Modified, orig.Modified); e != nil {
		t.Fatal(e)
	}
	if e := changeApproval(ctx, out, live, "", orig, true); e == nil {
		t.Fatal("stale approval")
	}
	if again := auditForTest(t, live, out, ""); again.Changes != 0 {
		t.Fatal("same-size edit kept approval")
	}
	receipt := doUpdateForTest(t, p, out)
	if receipt.Skipped != 1 || receipt.Added != 0 || !bytes.Equal(read(t, path), updated) {
		t.Fatal("late edit accepted")
	}
	if _, e := os.Stat(filepath.Join(receipt.Folder, name)); !os.IsNotExist(e) {
		t.Fatal("late edit was copied")
	}
}
func TestApproveRevocationAndStalePlans(t *testing.T) {
	ctx := context.Background()
	live, out := t.TempDir(), t.TempDir()
	name := "history.jsonl"
	put(t, live, name, []byte("{\"legacy\":true}\n"))
	f := checkedFile(ctx, live, name)
	if e := changeApproval(ctx, out, live, "", f, true); e != nil {
		t.Fatal(e)
	}
	p := auditForTest(t, live, out, "")
	if p.Changes != 1 {
		t.Fatal(p.summary())
	}
	if e := changeApproval(ctx, out, live, "", p.Live.Findings[0], false); e != nil {
		t.Fatal(e)
	}
	r := doUpdateForTest(t, p, out)
	if r.Added+r.Replaced != 0 || r.Skipped != 1 {
		t.Fatal("used revoked approval")
	}
	if e := os.WriteFile(approvalPath(out), []byte("{invalid"), 0600); e != nil {
		t.Fatal(e)
	}
	if auditForTest(t, live, out, "").Changes > 0 {
		t.Fatal("corrupt decisions trusted")
	}
	if e := changeApproval(ctx, out, live, "", f, true); e == nil {
		t.Fatal("overwrote unreadable decisions")
	}
	if e := changeApproval(ctx, live, live, "", f, true); e == nil {
		t.Fatal("stored reviews in source")
	}
}
func TestApproveManualBackupAndProtectedHistory(t *testing.T) {
	ctx := context.Background()
	live, back, out := t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("manual")
	data := reviewExample()
	file := put(t, back, name, data)
	approved := checkedFile(ctx, back, name)
	if e := changeApproval(ctx, out, back, live, approved, true); e != nil {
		t.Fatal(e)
	}
	p := auditForTest(t, live, out, back)
	if p.Retained != 1 || p.Managed || !p.Backup.Findings[0].approvedBackup() {
		t.Fatal("manual decision missing", p.summary())
	}
	receipt := doUpdateForTest(t, p, out)
	if receipt.Retained != 1 || !bytes.Equal(read(t, filepath.Join(receipt.Folder, name)), data) || !bytes.Equal(read(t, file), data) {
		t.Fatal(receipt.summary())
	}
	more := append(bytes.Clone(data), []byte(verifiedReply)...)
	put(t, live, name, more)
	if e := changeApproval(ctx, out, live, receipt.Folder, checkedFile(ctx, live, name), true); e != nil {
		t.Fatal(e)
	}
	next := auditForTest(t, live, out, receipt.Folder)
	if next.Changes != 1 || next.Entries[0].Decision != updateLive {
		t.Fatal("cannot append", next.Entries[0].Why)
	}
	updated := doUpdateForTest(t, next, out)
	if updated.Replaced != 1 || !bytes.Equal(read(t, filepath.Join(updated.Previous, name)), data) || !bytes.Equal(read(t, filepath.Join(updated.Folder, name)), more) {
		t.Fatal("previous version lost", updated.summary())
	}
	divergent := bytes.Replace(more, []byte("future_layout"), []byte("custom_layout"), 1)
	put(t, live, name, divergent)
	if e := changeApproval(ctx, out, live, updated.Folder, checkedFile(ctx, live, name), true); e != nil {
		t.Fatal(e)
	}
	blocked := auditForTest(t, live, out, updated.Folder)
	if blocked.Changes != 0 || blocked.Retained != 1 || !bytes.Equal(read(t, filepath.Join(updated.Folder, name)), more) {
		t.Fatal("conflicting histories accepted")
	}
}
