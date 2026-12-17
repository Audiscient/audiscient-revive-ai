//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func exerciseCopyRepairs(t *testing.T, root string, shown, enabled func(int) bool) {
	t.Helper()
	v := &ui.easy
	originalOut := textOf(ui.controls[idOut])
	live, back, out := t.TempDir(), t.TempDir(), t.TempDir()
	defer func() {
		v.batch = repairBatch{}
		v.copies = copyResult{}
		v.viewCopies = false
		v.setEarlier("")
		setText(ui.controls[idRoot], root)
		setText(ui.controls[idOut], originalOut)
		switchMode(modeChecks)
		renderEasy()
		layout()
	}()
	setText(ui.controls[idRoot], live)
	setText(ui.controls[idOut], out)
	name := roll("studio-notes") + ".zst"
	src, e := encodeCheckedLog(name, []byte(verifiedMsg+strings.Repeat("\x00", 396)+"\n"+verifiedReply))
	if e != nil {
		t.Fatal(e)
	}
	orig := put(t, live, name, src)
	input := put(t, back, name, src)
	put(t, live, "settings.json", []byte("{}\x00"))
	put(t, back, "settings.json", []byte("{}"))
	put(t, back, "config.toml", []byte("model = \"demo\"\n\x00"))
	put(t, live, "config.toml", []byte("model = \"live\"\n"))
	if shown(idCopyPicker) || !shown(idEasyScan) || textOf(ui.controls[idEasyScan]) != "Scan files" {
		t.Fatal("missing direct entry point")
	}
	chooseEarlier(back)
	command(idEasyScan, 0)
	earlierUIWait(t)
	if !v.onlyProblems || len(v.order) != 2 || !shown(idShowBackup) {
		t.Fatal("wrong current results", v.order)
	}
	command(idPickPage, 0)
	if len(v.picks) != 2 {
		t.Fatal("live checkboxes")
	}
	command(idShowBackup, 0)
	if !v.backupView() || !v.backupOnly || len(v.order) != 2 || v.checkedCount() != 0 || !shown(idEasyMain) || !shown(idPickPage) {
		t.Fatal("backup checkboxes", v.order)
	}
	command(idPickPage, 0)
	if len(v.backPicks) != 2 || len(v.picks) != 2 || !enabled(idEasyMain) {
		t.Fatal("backup selections")
	}
	command(idShowBackup, 0)
	command(idPickClear, 0)
	command(idShowBackup, 0)
	if v.checkedCount() != 2 || len(v.picks) != 0 {
		t.Fatal("cross-list selection")
	}
	command(idModeRepair, 0)
	if !v.backupView() || v.checkedCount() != 2 || shown(idMoveChecked) {
		t.Fatal("switching tabs changed source or exposed a move")
	}
	command(idModeChecks, 0)
	command(idEasyMain, 0)
	earlierUIWait(t)
	if !v.copyView() || v.hasBatch() || v.copies.count() != 2 || !shown(idCopyBack) || !shown(idEasyFolder) {
		t.Fatal("copy results", v.copies)
	}
	for j, r := range v.copies.Files {
		if r.Input.Root != back || r.State != readyState || !matchesCopy(r.Input.path(), r.OldHash, int64(len(read(t, r.Input.path())))) {
			t.Fatal(r)
		}
		if r.Name != name {
			continue
		}
		item := lvitem{State: 3, StateMask: 3}
		sendMessage.Call(ui.controls[idEasyList], lvmSetItemState, uintptr(j), uintptr(unsafe.Pointer(&item)))
		if !shown(idOtherOption) || !strings.Contains(textOf(ui.labels["detail"]), "omitted") {
			t.Fatal("missing review", r)
		}
	}
	command(idOffline, 0)
	earlierUIWait(t)
	if !strings.Contains(textOf(ui.labels["status"]), "verified") || !shown(idOtherOption) {
		t.Fatal("verify copy", textOf(ui.labels["status"]))
	}
	if hash(read(t, orig)) != hash(src) || hash(read(t, input)) != hash(src) {
		t.Fatal("inputs changed")
	}
	command(idOtherOption, 0)
	earlierUIWait(t)
	if !v.plan() || ui.mode != modeRecovery || v.batch.selected() != 0 || enabled(idEasyMain) || v.batch.Items[0].Name != name || v.batch.Items[0].Lost != 1 || v.batch.Root != live {
		t.Fatal("unexpected plan", v.batch)
	}
	if hash(read(t, orig)) != hash(src) || hash(read(t, input)) != hash(src) {
		t.Fatal("review installed the file")
	}
	command(mRecentCopies, 0)
	if !v.copyView() || !v.hasBatch() {
		t.Fatal("review lost when opening copies")
	}
	command(idCopyBack, 0)
	if !v.plan() || shown(idOtherOption) {
		t.Fatal("plan lost")
	}
	v.batch = repairBatch{}
	switchMode(modeChecks)
	command(idShowBackup, 0)
	if v.backupView() {
		t.Fatal("expected current results")
	}
	command(idPickPage, 0)
	// Context action uses one highlighted file, even when more rows are checked.
	a, ok := selectedInfo(idEasyList)
	if !ok {
		t.Fatal("no current selection")
	}
	repairRow(a, idEasyList)
	earlierUIWait(t)
	if !v.copyView() || len(v.copies.Files) != 1 || v.copies.Files[0].Input.Root != live {
		t.Fatal("context repair", v.copies)
	}
	command(idCopyBack, 0)
	if checkCodexClosed() == nil {
		b := heldEarlier(t, live, out, name)
		finishWorkflow(&workflowResult{action: "Prepare", batch: b})
		switchMode(modeRecovery)
		if !shown(idOtherOption) || !v.plan() {
			t.Fatal("missing Safety repair")
		}
		command(idOtherOption, 0)
		earlierUIWait(t)
		if !v.copyView() || v.copies.count() != 1 || v.copies.Files[0].Input.Root != b.Safety || !v.hasBatch() {
			t.Fatal("safety copy", v.copies)
		}
		if _, e = os.Lstat(orig); !os.IsNotExist(e) {
			t.Fatal("Safety repair recreated a live file")
		}
		command(idOtherOption, 0)
		earlierUIWait(t)
		if !v.plan() || v.batch.heldCount() != 1 || v.batch.selected() != 0 || v.batch.Items[0].reviewedDir == "" {
			t.Fatal("held review", v.batch)
		}
		if _, e = os.Lstat(orig); !os.IsNotExist(e) {
			t.Fatal("review recreated a live file")
		}
		if !matchesCopy(b.heldPath(b.Items[0]), hash(src), int64(len(src))) {
			t.Fatal("moved original changed")
		}
	}
}
func TestReviewRejectsChangedActiveFile(t *testing.T) {
	ctx := context.Background()
	live, out := t.TempDir(), t.TempDir()
	raw := []byte(validIndexRow + "\x00\n")
	p := put(t, live, "session_index.jsonl", raw)
	c, e := repairCopies(ctx, live, out, []copyInput{{live, "session_index.jsonl", ""}}, nil)
	if e != nil || c.count() != 1 {
		t.Fatal(e, c)
	}
	choice := recoveryChoice{File: c.Files[0], Directory: c.Folder}
	if e = os.WriteFile(p, []byte("{\"a\":1}\x00\x00\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = reviewChoice(ctx, live, out, choice, repairBatch{}); e == nil || !strings.Contains(e.Error(), "changed after repair") {
		t.Fatal(e)
	}
}
func TestReviewHealthyBackupWithoutMoving(t *testing.T) {
	ctx := context.Background()
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	damaged := []byte("{\"a\":1}\x00")
	p := put(t, live, "settings.json", damaged)
	source := put(t, cp, "settings.json", []byte("{\"a\":2}"))
	m, e := findMatchingCopy(ctx, copyInput{live, "settings.json", hash(damaged)}, cp)
	if e != nil || !m.Usable {
		t.Fatal(e, m)
	}
	choice := recoveryChoice{Backup: m}
	b, e := reviewChoice(ctx, live, out, choice, repairBatch{})
	if e != nil || b.selected() != 0 || b.heldCount() != 0 || hash(read(t, p)) != hash(damaged) {
		t.Fatal("review moved source", b, e)
	}
	b.Items[0].Selected = true
	if _, _, e = b.verifyAction(b.Items[0], batchRestore); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(source, []byte("{\"a\":3}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = b.verifyAction(b.Items[0], batchRestore); e == nil {
		t.Fatal("changed input passed")
	}
	if _, e = reviewChoice(ctx, live, out, choice, repairBatch{}); e == nil {
		t.Fatal("stale match")
	}
	if hash(read(t, p)) != hash(damaged) {
		t.Fatal("live file changed")
	}
}
func TestBackupSalvageLeavesSource(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("backup-salvage")
	source := put(t, root, rel, []byte(verifiedMsg+"\x00\n"+verifiedReply))
	before := hash(read(t, source))
	prev := protectedCopy.Load()
	protectedCopy.Store(&root)
	defer protectedCopy.Store(prev)
	result, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil || result.Folder == "" || hash(read(t, source)) != before {
		t.Fatal(result.Folder, e)
	}
	if _, e = deepSalvage(context.Background(), root, rel, root, nil); e == nil {
		t.Fatal("in-source salvage permitted")
	}
}
func TestPickMultipleCopyPaths(t *testing.T) {
	var b []uint16
	for _, v := range []string{"C:\\example", "settings.json", "config.toml.disabled", ""} {
		s, _ := syscall.UTF16FromString(v)
		b = append(b, s...)
	}
	if a := pickedPaths(b); len(a) != 2 || a[0] != "C:\\example\\settings.json" {
		t.Fatal(a)
	}
}
func TestReviewCopyAndUndo(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	ctx := context.Background()
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	raw := []byte("{\"test\":true}\x00")
	p := put(t, live, "settings.json", raw)
	original := put(t, cp, "settings.json", raw)
	c, e := repairCopies(ctx, live, out, []copyInput{{cp, "settings.json", ""}}, nil)
	if e != nil || c.count() != 1 {
		t.Fatal(e, c)
	}
	proposed := c.ready(c.Files[0])
	choice := recoveryChoice{File: c.Files[0], Directory: c.Folder}
	b, e := reviewChoice(ctx, live, out, choice, repairBatch{})
	if e != nil || b.selected() != 0 || b.Root != live || b.ready(b.Items[0]) == proposed {
		t.Fatal(e, b)
	}
	if e = b.act(batchRestore, true, nil); e == nil {
		t.Fatal("unselected restore")
	}
	b.Items[0].Selected = true
	if e = b.act(batchRestore, false, nil); e == nil {
		t.Fatal("unapproved restore")
	}
	if e = b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if hash(read(t, p)) != c.Files[0].NewHash {
		t.Fatal("repair not installed")
	}
	if _, e = reviewChoice(ctx, live, out, choice, repairBatch{}); e == nil {
		t.Fatal("healthy target allowed")
	}
	if e = b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	if hash(read(t, proposed)) != c.Files[0].NewHash || hash(read(t, original)) != hash(raw) {
		t.Fatal("cleanup touched exported copy or source")
	}
	if e = b.act(batchUndo, true, nil); e != nil || hash(read(t, p)) != hash(raw) {
		t.Fatal("undo failed", e)
	}
	if e = os.WriteFile(proposed, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if verifySavedRepair(c, c.Files[0]) == nil {
		t.Fatal("changed copy still verified")
	}
	if _, e = reviewChoice(ctx, live, out, choice, repairBatch{}); e == nil {
		t.Fatal("tampered proposal accepted")
	}
	if path := filepath.Join(c.Folder, "Originals", "settings.json"); hash(read(t, path)) != hash(raw) {
		t.Fatal("original lost")
	}
}
