//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	idExplain = 350 + iota
	idRevealOriginal
	idExplainBack
	idExplainRescan
	idExplainFolder
	idExplainSave
	idMarkOK
)

type explanationPage struct {
	back, row          int
	canRescan, canSave bool
	file               rowInfo
	reviewCaption      string
}

func makeExplanationControls() {
	label("pageWhyTitle", "", ui.titleFont, false)
	label("pageWhyNext", "", ui.baseFont, true)
	label("pageWhyFile", "", ui.sectionFont, false)
	ui.labels["pageWhyBody"] = control("EDIT", "", 0, esMultiline|esReadOnly|esAutoVscroll|wsVscroll|wsTabstop, 0, ui.baseFont)
	for i, s := range []string{"Explain result", "Show original", "Back", "Rescan file", "Open copies folder", "Save original only…", approveAction} {
		button(idExplain+i, s)
	}
}
func (v *easyView) selectedFinding() (Finding, bool) {
	if !simpleMode() || v.plan() || v.copyView() || v.live != nil || ui.busy {
		return Finding{}, false
	}
	i, s := v.rowIndex(), v.displayScan()
	if i < 0 || i >= len(s.Findings) {
		return Finding{}, false
	}
	return s.Findings[i], true
}
func canSaveOriginal(f Finding) bool {
	return f.Database == nil && f.SHA256 != "" && f.Size <= maxFile && (f.Kind != "TOML" || f.Size <= maxTOML) && f.Kind == checkKind(f.Relative) && f.Kind != ""
}
func openExplanation() {
	v := &ui.easy
	f, ok := v.selectedFinding()
	if !ok {
		return
	}
	file, ok := selectedInfo(idEasyList)
	if !ok {
		return
	}
	p := explanationPage{back: ui.mode, row: 0, canRescan: canRescanRow(idEasyList, file), canSave: canSaveOriginal(f), file: file}
	selection := v.rowIndex()
	for j, idx := range v.order {
		if idx == selection {
			p.row = j % resultsPageSize
			break
		}
	}
	p.reviewCaption = approvalButton(f, file)
	v.explain = p
	a := explainFinding(f)
	var match earlierMatch
	if !v.backupView() {
		match = v.matches.lookup(f.Relative, f.SHA256)
	}
	body := a.body(f, file.root, textOf(ui.controls[idOut]), match)
	if why := blockedReviewReason(f); why != "" {
		body = why + "\r\n\r\n" + body
	}
	if v.rescanned.root == file.root && v.rescanned.name == file.rel {
		body = v.rescanned.line + "\r\n\r\n" + body
	}
	setText(ui.labels["pageWhyTitle"], a.heading)
	setText(ui.labels["pageWhyNext"], a.action)
	setText(ui.labels["pageWhyFile"], filepath.Base(f.Relative)+"    /    "+f.Kind)
	setText(ui.labels["pageWhyBody"], body)
	switchMode(modeExplain)
	edit := ui.labels["pageWhyBody"]
	sendMessage.Call(edit, 0xb1, 0, 0)
	sendMessage.Call(edit, 0xb7, 0, 0)
	setFocus.Call(edit)
}
func layoutExplanation(w, h int) {
	p := ui.easy.explain
	l := func(name string, x, y, width, height int) {
		hw := ui.labels[name]
		visible(hw, true)
		move(hw, x, y, width, height)
	}
	c := func(id, x, y, width int, show bool) {
		hw := ui.controls[id]
		visible(hw, show)
		setEnabled(id, show && !ui.busy)
		if show {
			move(hw, x, y, width, 35)
		}
	}
	l("pageWhyTitle", 22, 87, w-202, 39)
	l("pageWhyNext", 22, 131, w-44, 45)
	l("pageWhyFile", 22, 183, w-44, 28)
	l("pageWhyBody", 22, 220, w-44, h-326)
	c(idExplainBack, w-139, 87, 117, true)
	c(idExplainRescan, 22, h-88, 160, p.canRescan)
	c(idExplainSave, 194, h-88, 193, p.canSave)
	c(idExplainFolder, w-226, h-88, 204, true)
	setText(ui.controls[idMarkOK], p.reviewCaption)
	c(idMarkOK, 399, h-88, 173, p.reviewCaption != "")
}
func explanationCommand(id, code int) bool {
	if id < idExplain || id > idMarkOK {
		return false
	}
	if code != 0 || ui.busy {
		return true
	}
	switch id {
	case idExplain:
		openExplanation()
	case idRevealOriginal:
		if a, ok := selectedInfo(idEasyList); ok && a.copy != "" {
			if e := revealCheckedFile(a.copy); e != nil {
				notify("Original unavailable", e.Error(), 0x30)
			}
		}
	case idExplainFolder:
		if ui.mode == modeExplain || ui.mode == modeChecks {
			openCopiesHome()
		}
	case idExplainBack, idExplainRescan, idExplainSave, idMarkOK:
		if id == idMarkOK && ui.mode == modeChecks {
			if a, ok := selectedInfo(idEasyList); ok {
				startApproval(a)
			}
			return true
		}
		if ui.mode != modeExplain {
			return true
		}
		p := ui.easy.explain
		switchMode(p.back)
		if id == idExplainBack {
			return true
		}
		a, ok := selectedInfo(idEasyList)
		if !ok || a.root != p.file.root || a.rel != p.file.rel || a.digest != p.file.digest {
			status("The selected file changed. Select it again.")
			return true
		}
		if id == idMarkOK && p.reviewCaption != "" {
			startApproval(a)
		}
		if id == idExplainRescan && p.canRescan {
			startRowRescan(a)
		}
		if id == idExplainSave && p.canSave {
			startSaveOriginal(a)
		}
	}
	return true
}
func approvalButton(f Finding, a rowInfo) string {
	if ui.mode != modeChecks || ui.easy.hasBatch() || !canRescanRow(idEasyList, a) ||
		a.root != ui.easy.displayScan().Root || a.rel != f.Relative || a.digest != f.SHA256 {
		return ""
	}
	return f.approvalCaption()
}

// The focused file is the only target. Repair checkboxes are independent.
func startApproval(a rowInfo) {
	f, ok := ui.easy.selectedFinding()
	if !ok || approvalButton(f, a) == "" {
		return
	}
	refreshOne(a, &f)
}
func startSaveOriginal(a rowInfo) {
	f, ok := ui.easy.selectedFinding()
	if !ok || !canSaveOriginal(f) || f.Relative != a.rel || f.SHA256 != a.digest || ui.easy.displayScan().Root != a.root {
		return
	}
	startCopyJob([]copyInput{{a.root, a.rel, a.digest}}, true)
}

func openCopiesHome() {
	out, root := textOf(ui.controls[idOut]), textOf(ui.controls[idRoot])
	p, e := safeOutput(out, root)
	if e != nil {
		notify("Choose a save folder", e.Error()+"\n\nSet Save copies in under File > Properties.", 0x30)
		return
	}
	v := &ui.easy
	folder := copiesHome(p)
	if v.copyView() && v.copies.Folder != "" {
		folder = filepath.Dir(v.copies.Folder)
	}
	if _, e = safeExisting(folder, true); os.IsNotExist(e) {
		notify("Copies folder", "The first copy creates this folder\n\n"+folder+"\n\nTo choose another location, use File > Properties > Save copies in.", 0x40)
		return
	}
	showEasyFolder(folder)
}
func shortExplanation(f Finding) string {
	a := explainFinding(f)
	label := a.heading
	if f.Status == healthy {
		label = "No format error found"
	}
	return label + "    /    " + strings.Split(a.alternatives, "\r\n")[0] + "\r\nRisk    " + a.risk
}
func copyLocationHint(c copyResult) string {
	if c.savedCount() == 0 {
		return "No verified originals saved. No repair made. Open the folder for the report."
	}
	return fmt.Sprintf("%d of %d originals verified. Choose Show original to find a saved file.\r\n%s", c.savedCount(), len(c.Files), backupLabel(c.Folder))
}
