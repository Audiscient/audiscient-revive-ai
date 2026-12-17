package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestorePreviewRequiredAndBoundToExactBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("restore-preview")
	good := trustedPair()
	put(t, root, rel, good)
	p := runPreserve(t, root, out)
	if len(p.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", p)
	}
	oldPath := p.Entries[0].Backup
	damaged := make([]byte, 100)
	live := put(t, root, rel, damaged)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if eligibleRestore(f) {
		t.Fatal("unpreviewed restore enabled")
	}
	if _, _, _, e = prepareLive(s, f, nil, out, "RESTORE", "RESTORE", true); e == nil {
		t.Fatal("unpreviewed restore accepted")
	}
	if e = attachDecisions(&s, out); e != nil {
		t.Fatal(e)
	}
	f = find(t, s, rel)
	if !eligibleRestore(f) || f.PriorBackupSHA256 != hash(good) || f.PriorBackupRecords != 2 {
		t.Fatalf("%+v", f)
	}
	changed := append(append([]byte(nil), good...), []byte(verifiedReply)...)
	if e = os.WriteFile(oldPath, changed, 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = prepareLive(s, f, nil, out, "RESTORE", "RESTORE", true); e == nil {
		t.Fatal("different valid backup installed without new preview")
	}
	if !bytes.Equal(read(t, live), damaged) || !bytes.Equal(read(t, oldPath), changed) {
		t.Fatal("refusal modified files")
	}
}
func TestRestorePreviewUnavailableForInvalidBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("restore-invalid")
	put(t, root, rel, trustedPair())
	p := runPreserve(t, root, out)
	if len(p.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", p)
	}
	if e := os.WriteFile(p.Entries[0].Backup, brokenPair(), 0600); e != nil {
		t.Fatal(e)
	}
	put(t, root, rel, brokenPair())
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = attachDecisions(&s, out); e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if eligibleRestore(f) || f.PriorBackupSHA256 != "" {
		t.Fatal("invalid backup offered for restore")
	}
}
func TestPendingFilterKeepsOriginalIndicesAndDecisionSeparate(t *testing.T) {
	s := ScanResult{Root: "example", Findings: []Finding{{Status: healthy, Relative: "good"}, {Status: review, Relative: "pass", Decision: "PASSED"}, {Status: review, Relative: "defer", Decision: "DEFERRED"}, {Status: partial, Relative: "issue", VerifiedIssue: true, Decision: "CONFIRMED"}, {Status: notValidated, Relative: "unknown"}, {Status: inaccessible, Relative: "locked", Decision: "DEFERRED THIS SCAN"}}}
	a := pendingMatches(s, "", true)
	if len(a) != 2 || a[0] != 3 || a[1] != 4 {
		t.Fatalf("%v", a)
	}
	if len(pendingMatches(s, "", false)) != 6 || s.Findings[1].Status != review {
		t.Fatal("manual review altered automatic verdict")
	}
	if shortAction(s.Findings[0]) != "No repair" || shortAction(s.Findings[1]) != "Reviewed / passed" {
		t.Fatal("incorrect action")
	}
}
func TestChangedMetadataRequiresNewVerification(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("same-hash-changed-time")
	path := put(t, root, rel, goodRecords())
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	st, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	newTime := st.ModTime().Add(time.Second * 5)
	if e = os.Chtimes(path, newTime, newTime); e != nil {
		t.Fatal(e)
	}
	fresh := inspectState(context.Background(), root, rel, nil)
	if fresh.SHA256 != find(t, s, rel).SHA256 || sameVerdict(find(t, s, rel), fresh) {
		t.Fatal("stale metadata accepted")
	}
	p, e := preserveMode(s, out, "backup", nil)
	if e != nil || p.Errors != 1 {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestVerificationDisagreementOnDiagnosticsBlocksAction(t *testing.T) {
	root := t.TempDir()
	rel := roll("diagnostics")
	put(t, root, rel, damagedRecords())
	a := inspectState(context.Background(), root, rel, nil)
	b := a
	if !sameVerdict(a, b) {
		t.Fatal("identical snapshots disagree")
	}
	b.Diagnostics.TextNUL++
	if sameVerdict(a, b) {
		t.Fatal("diagnostic disagreement ignored")
	}
	b = a
	b.CanInstall = !a.CanInstall
	if sameVerdict(a, b) {
		t.Fatal("different action eligibility ignored")
	}
}
func TestCancelDuringBackupComparison(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("cancel-prior")
	put(t, root, rel, goodRecords())
	runPreserve(t, root, out)
	put(t, root, rel, damagedRecords())
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = attachDecisionsContext(ctx, &s, out); e != context.Canceled {
		t.Fatalf("%v", e)
	}
	if _, e = os.Stat(filepath.Join(root, "reviews.json")); !os.IsNotExist(e) {
		t.Fatal("scan wrote review metadata to source")
	}
}
func TestReviewPreservesRestorePreview(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("preview-review")
	put(t, root, rel, []byte(verifiedMsg+verifiedReply))
	runPreserve(t, root, out)
	put(t, root, rel, []byte(verifiedMsg+"\x00\n"))
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = attachDecisions(&s, out); e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	g, e := saveDecision(s, f, out, "PASSED")
	if e != nil || g.PriorBackupSHA256 != f.PriorBackupSHA256 || eligibleRestore(g) {
		t.Fatalf("%+v %v", g, e)
	}
	g, e = saveDecision(s, g, out, "")
	if e != nil || !eligibleRestore(g) {
		t.Fatalf("%+v %v", g, e)
	}
}
