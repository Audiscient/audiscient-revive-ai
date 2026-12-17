//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const copyAction = "Repair a copy"
const reviewCopyAction = "Review for restore"
const findCopyAction = "Find healthy backup"

func (v *easyView) copyView() bool {
	return ui.mode == modeRepair && v.viewCopies && len(v.copies.Files) > 0
}
func (v *easyView) rowIndex() int {
	n, _, _ := sendMessage.Call(ui.controls[idEasyList], lvmGetNext, ^uintptr(0), 2)
	row := int(int32(n))
	at := v.page*resultsPageSize + row
	if row < 0 || at >= len(v.order) {
		return -1
	}
	return v.order[at]
}
func (v *easyView) selection() *repairSelection {
	if v.backupView() {
		return &v.backPicks
	}
	return &v.picks
}
func (v *easyView) canSelect(f Finding) bool {
	if v.backupView() {
		return copyEligible(f)
	}
	return canPick(f)
}
func copyEligible(f Finding) bool {
	return needsRepair(f) && f.Size <= maxFile && f.DecodedBytes <= maxFile && f.Kind == checkKind(f.Relative) && f.Kind != "SQLite"
}
func (v *easyView) selectedSource() (copyInput, bool) {
	i := v.rowIndex()
	if i < 0 {
		return copyInput{}, false
	}
	if v.copyView() {
		if i >= len(v.copies.Files) {
			return copyInput{}, false
		}
		r := v.copies.Files[i]
		s := r.Input
		s.Expected = r.OldHash
		return s, true
	}
	if v.plan() {
		if i >= len(v.batch.Items) {
			return copyInput{}, false
		}
		r := v.batch.Items[i]
		if r.Held {
			p := v.batch.heldPath(r)
			rel, e := filepath.Rel(v.batch.Safety, p)
			return copyInput{v.batch.Safety, rel, r.OldHash}, e == nil
		}
		if r.OriginalSaved {
			return copyInput{filepath.Join(v.batch.Folder, "Originals"), r.Name, r.OldHash}, true
		}
		return copyInput{}, false
	}
	s := v.displayScan()
	if i >= len(s.Findings) {
		return copyInput{}, false
	}
	f := s.Findings[i]
	return copyInput{s.Root, f.Relative, f.SHA256}, true
}
func (v *easyView) choice() (recoveryChoice, bool) {
	i := v.rowIndex()
	if i < 0 {
		return recoveryChoice{}, false
	}
	if v.copyView() && i < len(v.copies.Files) {
		r := v.copies.Files[i]
		return recoveryChoice{Directory: v.copies.Folder, File: r}, r.State == readyState && repairAllowed(r.Name)
	}
	if v.backupView() {
		back := v.displayScan()
		if i < len(back.Findings) {
			f := back.Findings[i]
			if f.Status == healthy {
				for _, m := range v.matches.Items {
					if m.Usable && m.Relative == f.Relative && m.SHA256 == f.SHA256 && rootKey(m.Root) == rootKey(back.Root) {
						return recoveryChoice{Backup: m}, true
					}
				}
			}
		}
		return recoveryChoice{}, false
	}
	if v.plan() || i >= len(v.scan.Findings) {
		return recoveryChoice{}, false
	}
	f := v.scan.Findings[i]
	m := v.matches.lookup(f.Relative, f.SHA256)
	return recoveryChoice{Backup: m}, m.Usable && canPick(f)
}
func repairPicked() {
	if ui.busy {
		return
	}
	buf := make([]uint16, 65536)
	var filter []uint16
	for _, s := range []string{"Settings, chats and databases", "*.toml;*.toml.disabled;*.json;*.jsonl;*.ndjson;*.zst;*.sqlite;*.sqlite3;*.db", "All files", "*.*", ""} {
		u, _ := syscall.UTF16FromString(s)
		filter = append(filter, u...)
	}
	of := openFileName{Size: uint32(unsafe.Sizeof(openFileName{})), Owner: ui.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16("Repair copies from a backup, Safety or another folder"), Flags: 0x1000 | 0x800 | 8 | 0x80000 | 4 | 0x02000000 | 0x200}
	ok, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	if ok == 0 {
		return
	}
	paths := pickedPaths(buf)
	var items []copyInput
	for _, path := range paths {
		s, e := pickedCopy(path, "")
		if e != nil || !s.supported() {
			notify("Choose supported files", "Cannot repair "+filepath.Base(path)+". Choose JSON, JSON Lines, TOML or a supported log. Databases can be checked only.", 0x30)
			return
		}
		items = append(items, s)
	}
	if len(items) > 0 {
		startCopies(items)
	}
}
func pickedPaths(buf []uint16) []string {
	var values []string
	for len(buf) > 0 && buf[0] != 0 {
		i := 0
		for i < len(buf) && buf[i] != 0 {
			i++
		}
		if i == len(buf) {
			return nil
		}
		values = append(values, syscall.UTF16ToString(buf[:i]))
		buf = buf[i+1:]
	}
	if len(values) < 2 {
		return values
	}
	for i := 1; i < len(values); i++ {
		if !filepath.IsLocal(values[i]) || filepath.Base(values[i]) != values[i] {
			return nil
		}
		values[i] = filepath.Join(values[0], values[i])
	}
	return values[1:]
}
func repairRow(a rowInfo, id int) {
	s := copyInput{a.root, a.rel, a.digest}
	if id == idEasyList {
		var ok bool
		s, ok = ui.easy.selectedSource()
		if !ok {
			return
		}
	}
	if s.supported() {
		startCopies([]copyInput{s})
	}
}
func repairMarked() {
	v := &ui.easy
	p := *v.selection()
	if len(p) == 0 || v.plan() || v.copyView() {
		if s, ok := v.selectedSource(); ok {
			startCopies([]copyInput{s})
		}
		return
	}
	scan := v.displayScan()
	var items []copyInput
	for _, f := range scan.Findings {
		if p.selected(f) && v.canSelect(f) {
			items = append(items, copyInput{scan.Root, f.Relative, f.SHA256})
		}
	}
	if len(items) != len(p) {
		status("A selection changed. Clear the checkboxes and choose files again.")
		return
	}
	startCopies(items)
}

var approveCopies = func(prompt string) bool { return notify("Confirm save location", prompt, 0x124) == 6 }

func startCopies(items []copyInput) { startCopyJob(items, false) }
func startCopyJob(items []copyInput, keepOnly bool) {
	if ui.busy || len(items) == 0 {
		return
	}
	root, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	if _, e := copyOutput(root, out, items); e != nil {
		if notify("Choose a different save folder", e.Error()+"\n\nChoose a different folder now?", 0x24) != 6 {
			return
		}
		out = browse("Save the repaired copies outside the source and Safety folders")
		if out == "" {
			return
		}
		if _, e = copyOutput(root, out, items); e != nil {
			notify("Cannot save here", e.Error(), 0x30)
			return
		}
		if ui.easy.separateBackup() {
			setText(ui.controls[idOut], out)
		}
	}
	base, e := copyOutput(root, out, items)
	if e != nil {
		notify("Cannot save here", e.Error(), 0x30)
		return
	}
	planned := proposeRun(base, "Copies")
	prompt := copyPrompt(items, planned)
	if keepOnly {
		if len(items) != 1 {
			return
		}
		prompt = "Save one exact copy without repairing or moving the source?\n\nSource\n" + items[0].path() + "\n\nVerified original\n" + filepath.Join(planned, "Originals", items[0].Relative) + "\n\nThe copy may contain private data. Keep it in a trusted location."
	}
	if !approveCopies(prompt) {
		status("Canceled. No copies were made.")
		return
	}
	if !simpleMode() {
		switchMode(modeRepair)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.easy.working = true
	begin("Checking the selected files and writing separate copies.")
	go func() {
		c, e := writeCopies(ctx, root, out, items, progress(), keepOnly, planned)
		emit(event{kind: "workflow", workflow: &workflowResult{action: copyAction, copies: c, err: e}})
	}()
}
func reviewSelectedCopy() {
	if ui.busy {
		return
	}
	v := &ui.easy
	choice, ok := v.choice()
	if !ok {
		return
	}
	var prior repairBatch
	if v.hasBatch() {
		prior = v.batch.clone()
	}
	if prior.heldCount() == 0 && prior.count(installedState) == 0 && prior.count(readyState) > 0 {
		if notify("Review a different copy?", "Replace the current review list? Files already prepared will stay on disk. Nothing in Codex will change.", 0x124) != 6 {
			return
		}
	}
	root, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	v.working = true
	begin("Comparing the copy with the current file. Nothing will be installed.")
	go func() {
		b, e := reviewChoice(ctx, root, out, choice, prior)
		emit(event{kind: "workflow", workflow: &workflowResult{action: reviewCopyAction, batch: b, err: e, rescanName: choice.name()}})
	}()
}
func showCopies() {
	v := &ui.easy
	if len(v.copies.Files) == 0 {
		return
	}
	v.viewCopies = true
	v.page = 0
	if ui.mode != modeRepair {
		switchMode(modeRepair)
	} else {
		renderEasy()
		layout()
	}
}
func openCopy() {
	v := &ui.easy
	i := v.rowIndex()
	if !v.copyView() || i < 0 || i >= len(v.copies.Files) {
		return
	}
	r := v.copies.Files[i]
	if r.State != readyState {
		showEasyFolder(v.copies.Folder)
		return
	}
	if err := revealCheckedFile(v.copies.ready(r)); err != nil {
		notify("Repaired file unavailable", err.Error(), 0x30)
	}
}
func copyDetails(r copyRecord) string {
	s := "Source    " + r.Input.path() + "\r\n" + r.Note
	if r.Preserved {
		s += "\r\nVerified original    " + ui.easy.copies.preserved(r)
	} else {
		s += "\r\nNo verified original was saved. No repair made."
	}
	if r.State == readyState {
		s += "\r\nSaved copy    " + ui.easy.copies.ready(r)
	}
	return s
}
func findHealthy(a rowInfo) {
	if ui.busy {
		return
	}
	v := &ui.easy
	if !v.copyView() && !v.backupView() && !v.plan() && a.root == v.scan.Root {
		if ch, ok := v.choice(); ok && ch.Backup.Usable {
			if notify("Matching backup", resultMessage(ch.Backup)+"\n\nShow this file in Explorer?", 0x24) == 6 {
				_ = revealCheckedFile(ch.Backup.path())
			}
			return
		}
	}
	source := copyInput{a.root, a.rel, a.digest}
	if v.copyView() || v.plan() {
		var ok bool
		source, ok = v.selectedSource()
		if !ok {
			return
		}
	}
	path := browseBackup("Choose a backup folder to check for the selected file", v.earlier)
	if path == "" {
		return
	}
	if !simpleMode() {
		switchMode(modeRepair)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	v.working = true
	begin("Checking the matching backup.")
	go func() {
		m, err := findMatchingCopy(ctx, source, path)
		emit(event{kind: "workflow", workflow: &workflowResult{action: findCopyAction, match: m, err: err}})
	}()
}
func findMatchingCopy(ctx context.Context, s copyInput, dir string) (earlierMatch, error) {
	resolved, e := manualBackupPath(dir)
	if e != nil {
		return earlierMatch{}, e
	}
	dir = resolved
	if sameFolder(s.Root, dir) {
		return earlierMatch{}, errors.New("Choose a different backup folder")
	}
	name, kind, _ := s.format()
	if !repairAllowed(name) || name != s.Relative {
		return earlierMatch{}, errors.New("Use the original Codex folder layout to compare a matching file")
	}
	f := checkedFile(ctx, s.Root, name)
	if f.SHA256 == "" || s.Expected != "" && s.Expected != f.SHA256 {
		return earlierMatch{}, errors.New("The selected source changed or could not be read")
	}
	r := repairItem{Name: name, Kind: kind, OldHash: f.SHA256, OldSize: f.Size}
	m, _ := inspectEarlier(ctx, s.Root, dir, r, name)
	if !m.Usable && kind == "ROLLOUT" {
		alt := name + ".zst"
		if compressed(name) {
			alt = name[:len(name)-4]
		}
		if other, _ := inspectEarlier(ctx, s.Root, dir, r, alt); other.Usable {
			m = other
		}
	}
	return m, ctx.Err()
}
func copySummary(c copyResult) string {
	n := c.count()
	if len(c.Files) == 1 {
		r := c.Files[0]
		if r.State == readyState && r.Omitted != 0 {
			return "Copy ready with omissions"
		}
		if r.State == readyState {
			return "Repaired copy ready"
		}
		if r.State == "Saved" {
			return "Original saved"
		}
		if r.State == "Passed" {
			return "No repair needed"
		}
		return "Review this file"
	}
	if n == 1 {
		return fmt.Sprintf("1 copy ready    /    %d files checked", len(c.Files))
	}
	return fmt.Sprintf("%d copies ready    /    %d files checked", n, len(c.Files))
}
func checkedCaption(n int) string {
	if n < 2 {
		return copyAction
	}
	return fmt.Sprintf("Repair %d copies", n)
}
func (v *easyView) rowAction() string {
	if v.copyView() {
		return "Show repaired file"
	}
	if v.plan() {
		return ""
	}
	if v.checkedCount() > 0 {
		return copyAction
	}
	i := v.rowIndex()
	s := v.displayScan()
	if i < 0 || i >= len(s.Findings) {
		return ""
	}
	f := s.Findings[i]
	if f.Size == 0 && needsRepair(f) {
		if m := v.matches.lookup(f.Relative, f.SHA256); !v.backupView() && m.Usable && canPick(f) {
			return "Review backup"
		}
		return findCopyAction
	}
	if copyEligible(f) {
		return copyAction
	}
	if m := v.matches.lookup(f.Relative, f.SHA256); !v.backupView() && m.Usable && canPick(f) {
		return "Review backup"
	}
	if f.Kind == "SQLite" && f.VerifiedIssue {
		return findCopyAction
	}
	if f.Status != healthy && canRescanRow(idEasyList, rowInfo{root: s.Root, rel: f.Relative}) {
		return "Recheck file"
	}
	return ""
}
func directAction(action string) {
	switch action {
	case copyAction:
		repairMarked()
	case "Review backup", reviewCopyAction:
		reviewSelectedCopy()
	case "Recheck file":
		if a, ok := selectedInfo(idEasyList); ok {
			startRowRescan(a)
		}
	case findCopyAction:
		if a, ok := selectedInfo(idEasyList); ok {
			findHealthy(a)
		}
	case "Show repaired file":
		openCopy()
	}
}
func resultMessage(m earlierMatch) string {
	if !m.Usable {
		return strings.TrimSpace(m.Summary + ". " + m.Detail)
	}
	return "A compatible copy passed the checks. Verify its date and profile.\n\n" + m.path() + "\n" + m.date() + "\n\n" + m.Detail
}
