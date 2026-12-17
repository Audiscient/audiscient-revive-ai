//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	modeSessions = iota
	modeDeep
	modeProject
	modeChats
	modeChecks
	modeRecovery
	modeRepair
	modeHelp
	modeSettings
	modeAsk
	modeExplain
)

const (
	idModeSessions = 160 + iota
	idModeDeep
	idModeProject
	idProjectRoot
	idBrowseProject
	idProjectGit
	idSalvageStart
	idSalvageCancel
	idSalvageReport
	idSalvageFolder
	idDeepSource
	idChooseDeep
	idProjectCopy
	idOpenProjectCopy
)

// Modes share the selected export folder. Project selection is deliberately
// separate from Codex discovery, and the export engines never write to sources.
func makeModeControls() {
	ui.mode = modeChecks
	ui.salvageResults = map[int]SalvageResult{}
	ui.salvageMessages = map[int]string{}
	ui.projectCopies = map[string]string{}
	for _, m := range []struct {
		id      int
		caption string
	}{{idModeChecks, "1   Check files"}, {idModeRepair, "2   Repair copies"}, {idModeRecovery, "3   Restore"}, {idModeChats, "Chats"}, {idModeProject, "Project Files"}} {
		style := uintptr(wsTabstop | 11)
		if m.id == idModeChecks {
			style |= 0x20000 // WS_GROUP begins the accessible mode group.
		}
		control("BUTTON", m.caption, m.id, style, 0, ui.baseFont)
	}
	button(idModeSessions, "Advanced tools")
	button(idModeDeep, "Extract text")
	makeEasyControls()
	makeQuestionControls()
	makeExplanationControls()
	label("projectRoot", "Project folder", ui.baseFont, false)
	edit(idProjectRoot, "")
	button(idBrowseProject, "Choose project...")
	control("BUTTON", "Include local Git history (up to 10 recent commits)", idProjectGit, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	sendMessage.Call(ui.controls[idProjectGit], 0xf1, 1, 0)
	label("salvageHeading", "EXTRACT READABLE TEXT", ui.sectionFont, false)
	label("salvageHint", "", ui.baseFont, true)
	label("deepSource", "Selected session", ui.baseFont, false)
	control("EDIT", "", idDeepSource, wsTabstop|esReadOnly|esAutoHscroll, 0x200, ui.baseFont)
	button(idChooseDeep, "Choose session file...")
	button(idSalvageStart, "Export surviving text and code")
	button(idSalvageCancel, "Cancel")
	button(idSalvageReport, "Open review report")
	button(idSalvageFolder, "Open export folder")
	button(idProjectCopy, "Create project copy...")
	button(idOpenProjectCopy, "Open project copy")
	label("projectCopyHint", "Whole files with original names, in a separate folder.", ui.smallFont, true)
	makeChatControls()
	makeExtraPages()
	createFileMenu()
}

func salvageOnlyControl(id int) bool {
	return id >= idProjectRoot && id <= idOpenProjectCopy || id >= idChatQuery && id <= idChatLast || id >= idEasyScan && id <= idEasyEnd || id >= idExtraFirst
}

func salvageOnlyLabel(key string) bool {
	if strings.HasPrefix(key, "easy") || strings.HasPrefix(key, "page") {
		return true
	}
	switch key {
	case "projectRoot", "salvageHeading", "salvageHint", "deepSource", "projectCopyHint", "chatPrompt", "chatSummary", "chatHint":
		return true
	}
	return false
}

func layoutModeHeader(w int) {
	right := w - 22
	x := 192
	visible(ui.labels["title"], true)
	move(ui.labels["title"], 22, 11, 165, 37)
	avail := right - x - 20
	for i, id := range []int{idModeChecks, idModeRepair, idModeRecovery, idModeChats, idModeProject} {
		n := avail * []int{19, 27, 19, 14, 21}[i] / 100
		if id == idModeProject {
			n = right - x
		}
		visible(ui.controls[id], true)
		move(ui.controls[id], x, 10, n, 38)
		invalidateRect.Call(ui.controls[id], 0, 1)
		x += n + 5
	}
	visible(ui.controls[idModeSessions], ui.mode == modeRecovery)
	visible(ui.controls[idModeDeep], false)
	setText(ui.labels["subtitle"], pageHint())
	subtitleWidth := w - 44
	if ui.mode == modeSessions {
		subtitleWidth -= 178
		move(ui.controls[idGuideToggle], right-168, 51, 168, 26)
	}
	move(ui.labels["subtitle"], 22, 54, subtitleWidth, 21)
}

func layoutSalvageMode(w, h int) {
	if ui.mode == modeSettings || ui.mode == modeHelp || ui.mode == modeAsk || ui.mode == modeExplain {
		layoutExtra(w, h)
		return
	}
	if simpleMode() {
		layoutEasy(w, h)
		return
	}
	if ui.mode == modeChats {
		layoutChats(w, h)
		return
	}
	m, right := 22, w-22
	show := map[int]bool{idModeChats: true}
	for _, id := range []int{idModeSessions, idModeDeep, idModeProject, idOut, idBrowseOut, idSalvageStart, idSalvageCancel, idSalvageReport, idSalvageFolder} {
		show[id] = true
	}
	labels := map[string]bool{"title": true, "subtitle": true, "out": true, "salvageHeading": true, "salvageHint": true, "detailLabel": true, "detail": true, "status": true}
	if ui.mode == modeDeep {
		for _, id := range []int{idRoot, idBrowseRoot, idFind, idScan, idDeepSource, idChooseDeep, idList, idSearch, idPending, idView, idReveal, idCopyPath, idPrevPage, idNextPage} {
			show[id] = true
		}
		labels["root"], labels["deepSource"], labels["stats"], labels["filter"] = true, true, true, true
	} else {
		for _, id := range []int{idProjectRoot, idBrowseProject, idProjectGit, idProjectCopy, idOpenProjectCopy} {
			show[id] = true
		}
		labels["projectRoot"] = true
		labels["projectCopyHint"] = true
	}
	for id, hw := range ui.controls {
		visible(hw, show[id])
	}
	for key, hw := range ui.labels {
		visible(hw, labels[key])
	}
	l := func(key string, x, y, width, height int) { move(ui.labels[key], x, y, width, height) }
	c := func(id, x, y, width, height int) { move(ui.controls[id], x, y, width, height) }
	layoutModeHeader(w)
	l("out", m, 123, 180, 22)
	c(idOut, 210, 119, w-504, 28)
	c(idBrowseOut, right-263, 119, 91, 28)
	l("salvageHeading", m, 162, w-44, 26)
	l("salvageHint", m, 194, w-44, 44)
	if ui.mode == modeDeep {
		l("root", m, 86, 180, 22)
		c(idRoot, 210, 82, w-504, 28)
		c(idBrowseRoot, right-263, 82, 91, 28)
		c(idFind, right-162, 82, 162, 28)
		c(idScan, right-162, 119, 162, 28)
		l("deepSource", m, 247, 180, 22)
		c(idDeepSource, 210, 243, w-422, 28)
		c(idChooseDeep, right-180, 243, 180, 28)
		l("stats", m, 281, w-44, 24)
		l("filter", m, 315, 90, 22)
		c(idSearch, m+95, 311, w-300, 28)
		c(idPending, right-145, 311, 145, 28)
		listY, bottom := 350, h-108
		listH := (bottom - listY) / 2
		if listH < 88 {
			listH = 88
		}
		if listH > 210 {
			listH = 210
		}
		c(idList, m, listY, w-44, listH)
		widths := []int{168, w - 44 - 168 - 157 - 100 - 84 - 50 - 50 - 22, 157, 100, 84, 50, 50}
		for i, width := range widths {
			if i == 1 && width < 85 {
				width = 85
			}
			sendMessage.Call(ui.controls[idList], lvmSetColumnWidth, uintptr(i), px(width))
		}
		dy := listY + listH + 8
		if ui.viewer != nil {
			visible(ui.controls[idList], false)
			dy = listY
			setText(ui.labels["detailLabel"], "READ-ONLY SOURCE VIEWER")
			setText(ui.controls[idView], "Back to results")
		} else {
			setText(ui.labels["detailLabel"], "SELECTED SOURCE / LAST EXPORT")
			setText(ui.controls[idView], "Read source")
		}
		l("detailLabel", m, dy, w-44, 23)
		l("detail", m, dy+26, w-44, bottom-dy-34)
		c(idView, m, bottom, 124, 28)
		c(idReveal, m+130, bottom, 143, 28)
		c(idCopyPath, m+279, bottom, 100, 28)
		c(idPrevPage, m+385, bottom, 120, 28)
		c(idNextPage, m+511, bottom, 120, 28)
	} else {
		l("projectRoot", m, 86, 180, 22)
		c(idProjectRoot, 210, 82, w-422, 28)
		c(idBrowseProject, right-180, 82, 180, 28)
		// The project mode does not need scan/discovery buttons beside output.
		c(idOut, 210, 119, w-422, 28)
		c(idBrowseOut, right-180, 119, 180, 28)
		c(idProjectGit, m, 247, w-44, 29)
		l("detailLabel", m, 296, w-44, 25)
		setText(ui.labels["detailLabel"], "PROJECT FILES / EXPORT RESULTS")
		l("detail", m, 326, w-44, h-462)
		c(idProjectCopy, m, h-112, 210, 30)
		c(idOpenProjectCopy, m+218, h-112, 176, 30)
		l("projectCopyHint", m+406, h-108, w-44-406, 22)
	}
	startWidth := w - 44 - 112 - 168 - 168 - 18
	c(idSalvageStart, m, h-69, startWidth, 36)
	c(idSalvageCancel, m+startWidth+6, h-69, 112, 36)
	c(idSalvageReport, m+startWidth+124, h-69, 168, 36)
	c(idSalvageFolder, right-168, h-69, 168, 36)
	layoutFooter(w, h-23, 21)
}

func deepTarget() (string, string, error) {
	r, err := canonical(textOf(ui.controls[idRoot]))
	if err != nil {
		return "", "", err
	}
	if ui.deepRelative != "" && (classify(ui.deepRelative) == "ROLLOUT" || classify(ui.deepRelative) == "JSONL") {
		if p := ui.easy.matches.Plan; p != nil && ui.deepRoot == p.Backup.Root && ui.deepRoot != "" {
			if _, ok := findRow(p.Backup, ui.deepRelative); ok {
				return ui.deepRoot, ui.deepRelative, nil
			}
		}
		for _, row := range ui.easy.copies.Files {
			if row.Input.Root == ui.deepRoot && row.Input.Relative == ui.deepRelative {
				return ui.deepRoot, ui.deepRelative, nil
			}
		}
	}
	if ui.deepRelative != "" && ui.easy.hasBatch() && ui.easy.batch.Safety != "" && ui.deepRoot == ui.easy.batch.Safety {
		for _, it := range ui.easy.batch.Items {
			if it.Held && it.Name == ui.deepRelative && (it.Kind == "ROLLOUT" || it.Kind == "JSONL") {
				return ui.deepRoot, it.Name, nil
			}
		}
	}
	if ui.deepRelative != "" && rootKey(r) == rootKey(ui.deepRoot) {
		if k := classify(ui.deepRelative); k == "ROLLOUT" || k == "JSONL" {
			return r, ui.deepRelative, nil
		}
	}
	if rootMatches() {
		if f, _ := selected(); f != nil && (f.Kind == "ROLLOUT" || f.Kind == "JSONL") {
			return r, f.Relative, nil
		}
	}
	return "", "", errors.New("Choose a JSONL session file, or scan and select a rollout, history or session-index file")
}

func refreshModes() {
	for _, id := range []int{idModeSessions, idModeDeep, idModeProject, idModeChats, idModeChecks, idModeRecovery, idModeRepair} {
		setEnabled(id, !ui.busy)
	}
	setEnabled(idList, !ui.busy)
	if ui.mode == modeSettings || ui.mode == modeHelp || ui.mode == modeAsk || ui.mode == modeExplain {
		return
	}
	if simpleMode() {
		refreshEasy()
		return
	}
	if ui.mode == modeChats {
		refreshChats()
		return
	}
	setText(ui.controls[idSalvageReport], "Open review report")
	if ui.mode == modeSessions {
		return
	}
	for _, id := range []int{idProjectRoot, idBrowseProject, idProjectGit, idChooseDeep} {
		setEnabled(id, !ui.busy)
	}
	setEnabled(idDeepSource, !ui.busy)
	setEnabled(idSalvageCancel, ui.cancelSalvage != nil)
	setText(ui.controls[idSalvageCancel], "Cancel export")
	if ui.projectCopyBusy {
		setText(ui.controls[idSalvageCancel], "Cancel")
	}
	result, have := ui.salvageResults[ui.mode]
	setEnabled(idSalvageReport, !ui.busy && have && result.ReportPath != "")
	setEnabled(idSalvageFolder, !ui.busy && have && result.Folder != "")
	setEnabled(idProjectCopy, ui.mode == modeProject && !ui.busy && have && result.Folder != "")
	setEnabled(idOpenProjectCopy, ui.mode == modeProject && !ui.busy && have && ui.projectCopies[result.Folder] != "")
	if ui.mode == modeDeep {
		setText(ui.labels["salvageHeading"], "DEEP SALVAGE / SESSION TEXT AND CODE")
		setText(ui.labels["salvageHint"], "Choose a session file, or scan and select one below. Export readable records, damaged fragments and code candidates for review. Nothing is installed into Codex.")
		root, rel, err := deepTarget()
		if err == nil {
			setText(ui.controls[idDeepSource], filepath.Join(root, rel))
		} else {
			setText(ui.controls[idDeepSource], "Choose a file, or select a scanned session below")
		}
		setEnabled(idSalvageStart, !ui.busy && err == nil && strings.TrimSpace(textOf(ui.controls[idOut])) != "")
		for _, id := range []int{idView, idReveal, idCopyPath} {
			setEnabled(id, !ui.busy && err == nil)
		}
		setText(ui.controls[idSalvageStart], "Export text and code")
	} else {
		setText(ui.labels["salvageHeading"], "PROJECT FILES / SOURCE, BACKUPS AND GIT")
		setText(ui.labels["salvageHint"], "Choose one project folder. Export readable source files, supported backup copies and available Git versions. Recovered text is saved separately; your project is unchanged.")
		setEnabled(idSalvageStart, !ui.busy && strings.TrimSpace(textOf(ui.controls[idProjectRoot])) != "" && strings.TrimSpace(textOf(ui.controls[idOut])) != "")
		setText(ui.controls[idSalvageStart], "Find and export files")
	}
	if ui.cancelSalvage != nil {
		setText(ui.controls[idSalvageStart], "Export in progress...")
		if ui.projectCopyBusy {
			setText(ui.controls[idSalvageStart], "Project copy in progress...")
		}
	}
}

func salvageDetails() {
	if ui.mode == modeSettings || ui.mode == modeHelp || ui.mode == modeAsk || ui.mode == modeExplain {
		return
	}
	if simpleMode() {
		easyDetails()
		return
	}
	if ui.mode == modeChats {
		chatDetails()
		return
	}
	if ui.viewer != nil && ui.mode == modeDeep {
		return
	}
	var b strings.Builder
	if ui.mode == modeDeep {
		if root, rel, err := deepTarget(); err == nil {
			fmt.Fprintf(&b, "SOURCE\r\n%s\r\n", filepath.Join(root, rel))
			if rootMatches() {
				if f, _ := selected(); f != nil && f.Relative == rel {
					fmt.Fprintf(&b, "Last scan: %s | %d readable records | %d rejected records\r\n%s\r\n", f.Status, f.Valid, f.Invalid, f.Detail)
				}
			}
		} else {
			b.WriteString("Choose session file lets you inspect one file without waiting for a full scan. The file must be under the selected Codex folder's supported session, archive, history or index paths.\r\n")
		}
		b.WriteString("\r\nWhole records, surviving fragments and reconstruction candidates are kept distinct. A NUL-removal candidate is not proof that the original content has been recovered. Zero-filled regions contain no recoverable text.\r\n")
	} else {
		b.WriteString("1. Choose the project folder you want to recover from.\r\n2. Choose an export folder outside that project.\r\n3. Export, then open the review report to compare the recovered material.\r\n\r\nGit history can supply committed versions and files missing from the current folder when a usable local Git repository and Git installation are available. Current readable files and nearby supported backups can be inspected without Git.\r\n\r\nBinary/media files, credentials, linked paths and dependency/build folders are excluded. This does not recover deleted disk sectors or unsaved files. Code saved in Codex conversations can be extracted in File > Extract readable text mode.\r\n")
	}
	if message := ui.salvageMessages[ui.mode]; message != "" {
		fmt.Fprintf(&b, "\r\nLATEST OPERATION\r\n%s\r\n", message)
	}
	if r, ok := ui.salvageResults[ui.mode]; ok {
		fmt.Fprintf(&b, "\r\nLAST SAVED EXPORT\r\nSource: %s\r\nFolder: %s\r\nArtifacts: %d\r\n", r.Source, r.Folder, len(r.Artifacts))
		if !r.Complete {
			b.WriteString("Partial processing: review warnings and limits before using the exports.\r\n")
		}
		for _, s := range r.Summary {
			fmt.Fprintf(&b, "- %s\r\n", s)
		}
		for i, s := range r.Warnings {
			if i == 8 {
				b.WriteString("More warnings are included in the review report.\r\n")
				break
			}
			fmt.Fprintf(&b, "Review: %s\r\n", s)
		}
		b.WriteString("\r\nOpen review report to inspect artifact previews, source locations and uncertainty. Open export folder to access saved files.\r\n")
		for i, a := range r.Artifacts {
			if i == 10 {
				b.WriteString("More artifacts in the review report.\r\n")
				break
			}
			fmt.Fprintf(&b, "%s | %s | %s\r\n", a.Kind, a.Confidence, a.Path)
		}
		if ui.mode == modeProject {
			b.WriteString("\r\nCREATE PROJECT COPY\r\nReview a plan that restores eligible whole files to their original relative names in a separate folder. Fragments and NUL-removal candidates are excluded. Your original project is not overwritten.\r\n")
			if folder := ui.projectCopies[r.Folder]; folder != "" {
				fmt.Fprintf(&b, "Saved project copy: %s\r\nThis copy may combine recovered versions and has not been tested as a working build.\r\n", folder)
			}
		}
	}
	setText(ui.labels["detail"], b.String())
}

func selectRelative(rel string) {
	if rel == "" || !ui.hasScan {
		return
	}
	pending, _, _ := sendMessage.Call(ui.controls[idPending], 0xf0, 0, 0)
	indices := pendingMatches(ui.scan, textOf(ui.controls[idSearch]), pending == 1)
	for pos, idx := range indices {
		if ui.scan.Findings[idx].Relative != rel {
			continue
		}
		ui.resultPage = pos / resultsPageSize
		renderList()
		wasRendering := ui.rendering
		ui.rendering = true
		item := lvitem{State: 0, StateMask: 3}
		sendMessage.Call(ui.controls[idList], lvmSetItemState, ^uintptr(0), uintptr(unsafe.Pointer(&item)))
		item.State = 3
		sendMessage.Call(ui.controls[idList], lvmSetItemState, uintptr(pos%resultsPageSize), uintptr(unsafe.Pointer(&item)))
		sendMessage.Call(ui.controls[idList], lvmFirst+19, uintptr(pos%resultsPageSize), 0)
		ui.rendering = wasRendering
		break
	}
}

func switchMode(mode int) {
	if ui.busy || mode == ui.mode {
		return
	}
	rel := ""
	if f, _ := selected(); f != nil {
		rel = f.Relative
	}
	stopDiscovery()
	ui.viewer = nil
	if mode == modeSettings {
		if ui.mode != modeHelp || ui.helpBack != modeSettings {
			ui.prevPage = ui.mode
			if ui.mode == modeHelp {
				ui.prevPage = ui.helpBack
			}
			loadSettingsForm()
		}
	}
	if mode == modeHelp {
		ui.helpTopic, ui.helpBack, ui.helpQuery = 0, ui.mode, ""
		setText(ui.controls[idSearchHelp], "")
	}
	finishBox(ui.controls[idEasyList], false)
	returningWhy := ui.mode == modeExplain
	returningAsk := ui.mode == modeAsk
	ui.mode = mode
	if mode == modeRepair && !ui.easy.backupView() && !ui.easy.hasBatch() && !ui.easy.copyView() && ui.easy.picks == nil && ui.easy.scan.Root != "" {
		ui.easy.picks = confirmedPicks(ui.easy.scan)
	}
	if simpleMode() {
		if returningWhy && ui.easy.explain.back == mode {
			ui.easy.focusAfter = ui.easy.explain.row
		} else if returningAsk && ui.ask.back == mode && ui.ask.row >= 0 {
			ui.easy.focusAfter = ui.ask.row
		} else {
			ui.easy.page = 0
		}
		renderEasy()
	}
	sendMessage.Call(ui.controls[idClosed], 0xf1, 0, 0)
	if mode == modeDeep && ui.hasScan {
		// Healthy sessions may contain useful code too; do not hide them.
		sendMessage.Call(ui.controls[idPending], 0xf1, 0, 0)
		renderList()
		// A manually chosen source remains selected when returning from another
		// mode. Programmatic table updates must not silently replace that path.
		if ui.deepRelative == "" {
			selectRelative(rel)
		}
	}
	detail()
	layout()
	refresh()
	switch mode {
	case modeExplain:
		status("Read-only explanation. Choose Back to return to the same file.")
	case modeAsk:
		status(ui.ask.message)
	case modeSettings:
		status("Save changes to use these settings next time.")
		setFocus.Call(ui.controls[idPrefRoot])
	case modeHelp:
		status("Search all topics with Ctrl+F. Press Esc to go back.")
		setFocus.Call(ui.controls[idHelpFirst])
	case modeRepair:
		if ui.easy.backupView() {
			status("Repair a copy saves a separate file and leaves the selected backup unchanged.")
		} else {
			status("Only checked files get copies. Originals stay in place until you approve a restore.")
		}
		setFocus.Call(ui.controls[idEasyMain])
	case modeChecks:
		if ui.easy.separateBackup() {
			status("Checking only the selected backup. Use Back to folders to compare it with Codex.")
		} else {
			status("Check files reads local data. Your files stay in place.")
		}
		setFocus.Call(ui.controls[idEasyScan])
	case modeRecovery:
		status("Keep Codex closed when restoring files. Nothing is replaced without confirmation.")
		setFocus.Call(ui.controls[idEasyMain])
	case modeSessions:
		status("Session Recovery: scan, compare earlier copies, and review any proposed installation.")
	case modeDeep:
		status("Choose a session to extract readable text. Nothing will be installed.")
	case modeProject:
		status("Project Files: choose one project folder and an external export folder.")
	case modeChats:
		status("Find Chats reads local session files only. Saving a transcript is optional.")
		setFocus.Call(ui.controls[idChatQuery])
	}
}

func chooseSalvageSession() string {
	var buf [32768]uint16
	filter := []uint16{}
	for _, s := range []string{"Codex session files (*.jsonl; *.jsonl.zst)", "*.jsonl;*.jsonl.zst", ""} {
		v, _ := syscall.UTF16FromString(s)
		filter = append(filter, v...)
	}
	of := openFileName{Size: uint32(unsafe.Sizeof(openFileName{})), Owner: ui.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16("Choose a session inside the selected Codex folder"), Flags: 0x1000 | 0x800 | 0x8 | 0x80000 | 0x4 | 0x02000000}
	root := textOf(ui.controls[idRoot])
	if root != "" {
		of.InitialDir = u16(root)
	}
	r, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

func modeCommand(id, code int) bool {
	if id == idModeChats {
		if code == 0 && !ui.busy {
			switchMode(modeChats)
		}
		return true
	}
	if ui.mode == modeChats && chatCommand(id, code) {
		return true
	}
	if ui.mode == modeDeep && (id == idView || id == idReveal || id == idCopyPath) {
		if code == 0 && !ui.busy {
			deepNavigation(id)
		}
		return true
	}
	if id < idModeSessions || id > idOpenProjectCopy {
		return false
	}
	if id == idProjectRoot {
		if code == 0x300 && !ui.busy {
			detail()
			refresh()
		}
		return true
	}
	if id == idDeepSource {
		return true
	}
	if code != 0 {
		return true
	}
	if id == idSalvageCancel && ui.cancelSalvage != nil {
		ui.cancelSalvage()
		status("Cancel requested. Finishing the current read without changing source files.")
		return true
	}
	if ui.busy {
		return true
	}
	switch id {
	case idModeSessions:
		switchMode(modeSessions)
	case idModeDeep:
		if ui.mode == modeRepair {
			if a, ok := selectedInfo(idEasyList); ok && a.deep {
				ui.deepRoot, ui.deepRelative = a.root, a.rel
			}
		}
		switchMode(modeDeep)
	case idModeProject:
		switchMode(modeProject)
	case idBrowseProject:
		if p := browse("Choose one project folder to inspect (read-only)"); p != "" {
			setText(ui.controls[idProjectRoot], p)
		}
	case idChooseDeep:
		p := chooseSalvageSession()
		if p == "" {
			return true
		}
		root, err := canonical(textOf(ui.controls[idRoot]))
		if err == nil {
			var rel string
			rel, err = filepath.Rel(root, p)
			if err == nil {
				kind := classify(rel)
				if kind != "ROLLOUT" && kind != "JSONL" {
					err = errors.New("Choose a rollout under sessions or archived_sessions, or history.jsonl/session_index.jsonl directly under the selected Codex folder. Select the correct Codex folder above first")
				} else {
					ui.deepRoot, ui.deepRelative = root, rel
				}
			}
		}
		if err != nil {
			notify("Choose a supported session", err.Error(), 0x30)
		} else {
			ui.viewer = nil
			detail()
			layout()
			refresh()
			status("Session selected. Export text and code creates review files outside Codex.")
		}
	case idSalvageStart:
		beginSalvage()
	case idSalvageReport:
		if r, ok := ui.salvageResults[ui.mode]; ok {
			if err := openSalvageReport(r); err != nil {
				notify("Open review report", err.Error(), 0x30)
			}
		}
	case idSalvageFolder:
		if r, ok := ui.salvageResults[ui.mode]; ok && r.Folder != "" {
			if _, err := safeExisting(r.Folder, true); err != nil {
				notify("Open export folder", err.Error(), 0x30)
			} else if err = openFolder(r.Folder); err != nil {
				notify("Open export folder", err.Error(), 0x30)
			}
		}
	case idProjectCopy:
		beginProjectCopyPlan()
	case idOpenProjectCopy:
		if r, ok := ui.salvageResults[modeProject]; ok {
			folder := ui.projectCopies[r.Folder]
			if folder != "" {
				if _, err := safeExisting(folder, true); err != nil {
					notify("Open project copy", err.Error(), 0x30)
				} else if err = openFolder(folder); err != nil {
					notify("Open project copy", err.Error(), 0x30)
				}
			}
		}
	}
	return true
}

func deepNavigation(id int) {
	if id == idView && ui.viewer != nil {
		ui.viewer = nil
		detail()
		layout()
		refresh()
		return
	}
	root, rel, err := deepTarget()
	if err != nil {
		notify("Choose a session", err.Error(), 0x30)
		return
	}
	path := filepath.Join(root, rel)
	if id == idCopyPath {
		if err = copyPath(path); err != nil {
			notify("Copy path", err.Error(), 0x30)
		} else {
			status("Copied source path: " + path)
		}
		return
	}
	if id == idReveal {
		_, _, err = statePath(root, rel)
		if err == nil {
			err = revealFile(path)
		} else if os.IsNotExist(err) {
			if _, e := safeExisting(filepath.Dir(path), true); e == nil {
				err = openFolder(filepath.Dir(path))
			}
		}
		if err != nil {
			notify("Reveal source", err.Error(), 0x30)
		}
		return
	}
	f := Finding{Relative: rel, Kind: classify(rel), Status: notValidated}
	if rootMatches() {
		for _, candidate := range ui.scan.Findings {
			if candidate.Relative == rel {
				f = candidate
				break
			}
		}
	}
	s := ScanResult{Root: root}
	begin("Opening the selected source in the read-only viewer...")
	go func() { v, e := loadTextView(s, f); emit(event{kind: "view", view: v, err: e}) }()
}

func beginSalvage() {
	if ui.busy || ui.mode == modeSessions || ui.mode == modeChats {
		return
	}
	mode := ui.mode
	out := textOf(ui.controls[idOut])
	root, rel := "", ""
	var err error
	if mode == modeDeep {
		root, rel, err = deepTarget()
		if err == nil && root != textOf(ui.controls[idRoot]) {
			_, err = safeOutput(out, textOf(ui.controls[idRoot]))
		}
	} else {
		root = textOf(ui.controls[idProjectRoot])
	}
	if err != nil {
		notify("Choose a source", err.Error(), 0x30)
		return
	}
	git, _, _ := sendMessage.Call(ui.controls[idProjectGit], 0xf0, 0, 0)
	opts := ProjectSalvageOptions{IncludeGit: git == 1, HistoryCommits: 10}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.salvageMessages[mode] = "Export in progress. Source files are read without being modified."
	ui.viewer = nil
	begin("Inspecting source and saving a separate review export...")
	detail()
	layout()
	go func() {
		var r SalvageResult
		var e error
		if mode == modeDeep {
			r, e = deepSalvage(ctx, root, rel, out, progress())
		} else {
			r, e = projectSalvage(ctx, root, out, opts, progress())
		}
		emit(event{kind: "salvage", salvage: r, salvageMode: mode, err: e})
	}()
}

func finishSalvage(e event) {
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	ui.busy = false
	message := "Export saved. Open the review report to inspect what survived and what remains uncertain."
	if e.err != nil {
		if errors.Is(e.err, context.Canceled) || errors.Is(e.err, context.DeadlineExceeded) {
			message = "Export canceled. This operation did not modify source files."
		} else {
			message = "Export stopped: " + e.err.Error() + ". This operation did not modify source files."
		}
	} else if !e.salvage.Complete {
		message = "A partial export was saved. Review its warnings before using recovered material."
	}
	ui.salvageMessages[e.salvageMode] = message
	if e.err == nil && e.salvage.ReportPath != "" && e.salvage.Folder != "" {
		ui.salvageResults[e.salvageMode] = e.salvage
		ui.lastFolder = e.salvage.Folder
	}
	status(message)
	detail()
	layout()
	refresh()
	if e.err == nil && e.salvage.ReportPath != "" {
		setFocus.Call(ui.controls[idSalvageReport])
	}
}

func beginProjectCopyPlan() {
	if ui.busy || ui.mode != modeProject {
		return
	}
	r, ok := ui.salvageResults[modeProject]
	if !ok || r.Folder == "" {
		notify("Export project files first", "Create a Project Files export, then review which whole files can be assembled into a separate project copy.", 0x40)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.projectCopyBusy = true
	ui.salvageMessages[modeProject] = "Verifying the saved export and preparing a read-only project-copy plan."
	begin("Checking whole-file exports before showing a project-copy plan...")
	detail()
	go func() {
		p, e := planProjectCopyContext(ctx, r)
		emit(event{kind: "project-copy-plan", projectCopy: p, err: e})
	}()
}

func projectCopySummary(p ProjectCopyPlan, fullWarnings bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Source project:\r\n%s\r\n\r\nNew project-copy folder:\r\n%s\r\n\r\nWhole files to include: %d\r\n", p.Source, p.Destination, len(p.Entries))
	b.WriteString("\r\nOnly eligible whole-file snapshots are included. Fragments and NUL-removal candidates are excluded. The original project is not overwritten.\r\n")
	if len(p.Entries) > 0 {
		b.WriteString("\r\nPlanned files")
		if len(p.Entries) > 10 {
			fmt.Fprintf(&b, " (first 10 of %d)", len(p.Entries))
		}
		b.WriteString(":\r\n")
		for i, entry := range p.Entries {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&b, "- %s\r\n", entry.Relative)
		}
	}
	if len(p.Warnings) > 0 {
		b.WriteString("\r\nVersion selection and limits:\r\n")
		for i, warning := range p.Warnings {
			if !fullWarnings && i >= 8 {
				fmt.Fprintf(&b, "- %d more warnings are shown in the application details. Choose No to review them before continuing.\r\n", len(p.Warnings)-i)
				break
			}
			fmt.Fprintf(&b, "- %s\r\n", warning)
		}
	}
	b.WriteString("\r\nA separate tree is created, or an identical existing copy is verified and reused. Changed existing copy files are never overwritten. Recovered versions may differ, and this copy has not been tested as a working project.")
	return b.String()
}

func finishProjectCopy(e event) {
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	ui.busy = false
	ui.projectCopyBusy = false
	if e.err != nil {
		message := "Project copy stopped: " + e.err.Error() + ". The original project was not modified by this operation."
		if errors.Is(e.err, context.Canceled) || errors.Is(e.err, context.DeadlineExceeded) {
			message = "Project-copy operation canceled. The original project was not modified by this operation."
		}
		ui.salvageMessages[modeProject] = message
		status(message)
		detail()
		refresh()
		return
	}
	p := e.projectCopy
	r, have := ui.salvageResults[modeProject]
	if !have || ui.mode != modeProject || rootKey(r.Folder) != rootKey(p.ExportFolder) {
		status("The project-copy plan no longer matches the displayed export. Prepare a new plan.")
		refresh()
		return
	}
	if e.kind == "project-copy" {
		if e.path == "" || rootKey(e.path) != rootKey(p.Destination) {
			message := "The operation did not return the expected project-copy location. The saved export and review report remain available."
			ui.salvageMessages[modeProject] = message
			status(message)
			detail()
			refresh()
			return
		}
		ui.projectCopies[r.Folder] = e.path
		ui.salvageMessages[modeProject] = fmt.Sprintf("Project copy saved and verified: %s\r\n%d whole files assembled. This operation did not modify the original project. This copy has not been tested as a working build.", e.path, len(p.Entries))
		status("Separate project copy verified. Use Open project copy; the review report remains available.")
		detail()
		refresh()
		setFocus.Call(ui.controls[idOpenProjectCopy])
		return
	}
	ui.salvageMessages[modeProject] = "PROJECT COPY PLAN — no project copy created by this step.\r\n\r\n" + projectCopySummary(p, true)
	detail()
	refresh()
	if len(p.Entries) == 0 {
		status("No eligible whole files to assemble. Read the export report for fragments and candidates.")
		return
	}
	message := projectCopySummary(p, false) + "\r\n\r\nCreate or verify this separate project copy?"
	if notify("Review project-copy plan", message, 0x4|0x20|0x100) != 6 {
		status("Plan reviewed. No project copy was created; the original export is still available.")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.projectCopyBusy = true
	ui.salvageMessages[modeProject] = "Creating the approved separate project copy. The source project remains read-only."
	begin("Rechecking the approved plan and creating a separate project copy...")
	detail()
	go func() {
		folder, err := createProjectCopy(ctx, p, true)
		emit(event{kind: "project-copy", projectCopy: p, path: folder, err: err})
	}()
}

func openSalvageReport(r SalvageResult) error {
	if r.ReportPath == "" || r.Folder == "" {
		return errors.New("No saved review report")
	}
	p, err := canonical(r.ReportPath)
	if err != nil {
		return err
	}
	folder, err := canonical(r.Folder)
	if err != nil {
		return err
	}
	if !within(p, folder) || !strings.EqualFold(filepath.Ext(p), ".html") {
		return errors.New("Report path does not belong to this export")
	}
	if _, err := safeExisting(p, false); err != nil {
		return err
	}
	v, _, _ := shell.NewProc("ShellExecuteW").Call(ui.hwnd, ptr(u16("open")), ptr(u16(p)), 0, ptr(u16(folder)), 1)
	if v <= 32 {
		return fmt.Errorf("Windows could not open the review report (code %d). Open the export folder instead", v)
	}
	return nil
}
