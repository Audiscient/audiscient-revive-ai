//go:build windows

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

var guidedOnly = []int{idGuideNext, idGuideMore, idGuideNextIssue, idGuidePrepared, idGuideUndo}
var guidedLabels = []string{"guideStep", "guideHint"}

func visible(h uintptr, show bool) {
	v := uintptr(0)
	if show {
		v = 5
	}
	showWindow.Call(h, v)
}
func showAdvancedControls() {
	for id, h := range ui.controls {
		v := !salvageOnlyControl(id)
		for _, x := range guidedOnly {
			if id == x {
				v = false
			}
		}
		visible(h, v)
	}
	for k, h := range ui.labels {
		v := !salvageOnlyLabel(k)
		for _, x := range guidedLabels {
			if k == x {
				v = false
			}
		}
		visible(h, v)
	}
	setText(ui.controls[idGuideToggle], "Guided recovery")
}
func layoutGuided(w, h int) {
	m := 22
	right := w - m
	show := map[int]bool{idModeChats: true}
	for _, id := range []int{idRoot, idOut, idBrowseRoot, idBrowseOut, idScan, idFind, idSearch, idPending, idList, idView, idReveal, idVSCode, idVisualStudio, idCopyPath, idPrevPage, idNextPage, idPass, idUndo, idDefer, idVerify, idBackupAll, idReport, idOpen, idClosed, idGuideToggle, idGuideNext, idGuideMore, idGuideNextIssue, idGuidePrepared, idGuideUndo, idModeSessions, idModeDeep, idModeProject} {
		show[id] = true
	}
	for id, hw := range ui.controls {
		visible(hw, show[id])
	}
	for k, hw := range ui.labels {
		visible(hw, k != "scope" && k != "live" && k != "confirm" && !salvageOnlyLabel(k))
	}
	l := func(k string, x, y, ww, hh int) { move(ui.labels[k], x, y, ww, hh) }
	c := func(id, x, y, ww, hh int) { move(ui.controls[id], x, y, ww, hh) }
	setText(ui.controls[idGuideToggle], "Advanced controls")
	layoutModeHeader(w)
	l("root", m, 86, 180, 22)
	c(idRoot, 210, 82, w-504, 28)
	c(idBrowseRoot, right-263, 82, 91, 28)
	c(idFind, right-162, 82, 162, 28)
	l("out", m, 123, 185, 22)
	c(idOut, 210, 119, w-504, 28)
	c(idBrowseOut, right-263, 119, 91, 28)
	c(idScan, right-162, 119, 162, 28)
	l("guideStep", m, 160, w-44, 28)
	l("guideHint", m, 190, w-44, 44)
	l("stats", m, 237, w-44, 25)
	l("filter", m, 272, 88, 22)
	c(idSearch, m+95, 268, w-300, 28)
	c(idPending, right-145, 268, 145, 28)
	// Adaptive two-pane workflow. A single large primary button advances the
	// selected issue; the file table and inspection controls remain available.
	listY := 303
	bottom := h - 148
	listH := (bottom - listY) / 2
	if listH < 96 {
		listH = 96
	}
	if listH > 230 {
		listH = 230
	}
	c(idList, m, listY, w-44, listH)
	widths := []int{168, w - 44 - 168 - 157 - 100 - 84 - 50 - 50 - 22, 157, 100, 84, 50, 50}
	for i, v := range widths {
		if i == 1 && v < 85 {
			v = 85
		}
		sendMessage.Call(ui.controls[idList], lvmSetColumnWidth, uintptr(i), px(v))
	}
	dy := listY + listH + 7
	if ui.viewer != nil {
		visible(ui.controls[idList], false)
		dy = listY
		setText(ui.labels["detailLabel"], "READ-ONLY FILE VIEWER")
		setText(ui.controls[idView], "Back to list")
	} else {
		setText(ui.labels["detailLabel"], "SELECTED FILE  /  WHAT HAPPENED AND WHAT TO DO")
		setText(ui.controls[idView], "Read file")
	}
	l("detailLabel", m, dy, w-44, 23)
	l("detail", m, dy+25, w-44, bottom-dy-29)
	y := bottom
	c(idView, m, y, 90, 28)
	c(idReveal, m+94, y, 135, 28)
	c(idVSCode, m+233, y, 80, 28)
	c(idVisualStudio, m+317, y, 105, 28)
	c(idCopyPath, m+426, y, 85, 28)
	c(idPrevPage, m+515, y, 105, 28)
	c(idNextPage, m+624, y, 105, 28)
	y += 31
	c(idVerify, m, y, 115, 28)
	c(idPass, m+119, y, 148, 28)
	c(idDefer, m+271, y, 65, 28)
	c(idUndo, m+340, y, 103, 28)
	c(idBackupAll, m+447, y, 125, 28)
	c(idReport, m+576, y, 108, 28)
	c(idOpen, m+688, y, 103, 28)
	y += 32
	c(idGuideMore, m, y, 170, 29)
	c(idGuideNextIssue, m+175, y, 160, 29)
	c(idGuidePrepared, m+340, y, 150, 29)
	c(idClosed, m+500, y, 155, 29)
	c(idGuideUndo, m+659, y, 135, 29)
	y += 34
	c(idGuideNext, m, y, w-44, 32)
	layoutFooter(w, h-19, 19)
}
func guideKey(f Finding) string { return f.Relative + "|" + f.SHA256 }
func guideDetails(f Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\r\n%s\r\n", shortAction(f), actionText(f))
	if f.Kind != "TOML" && f.Diagnostics.TextAnalyzed {
		fmt.Fprintf(&b, "Intact records: %d | Zero-filled/padding-only damaged lines: %d | Other invalid lines: %d | Rejected bytes: %d\r\n", f.Valid, f.DestroyedRecords, f.DamagedRecords, f.RejectedBytes)
	}
	for i, d := range f.Damage {
		if i >= 8 {
			b.WriteString("More damaged lines in scan report.\r\n")
			break
		}
		fmt.Fprintf(&b, "Line %d: %d bytes, %d NUL bytes, byte offset %d. %s\r\n", d.Line, d.Bytes, d.NULBytes, d.Offset, func() string {
			if d.PaddingOnly {
				return "No readable record content; find another copy."
			}
			return "Invalid record; preserve original, do not guess missing bytes."
		}())
	}
	if f.Compressed {
		b.WriteString("The Zstandard container was decoded; NUL statistics refer to the decoded records.\r\n")
	}
	if r, ok := ui.guideResults[guideKey(f)]; ok {
		fmt.Fprintf(&b, "Earlier-copy search: %d candidate(s), %d inaccessible/skipped paths; %d directories checked.\r\n", len(r.Copies), r.Skipped, r.Checked)
		if r.Incomplete {
			b.WriteString("Search incomplete/canceled or capped. No conclusion that a backup does not exist.\r\n")
		}
		if len(r.Copies) == 0 {
			b.WriteString("No matching copy found in the searched locations. Search more or preserve intact records.\r\n")
		}
		for i, c := range r.Copies {
			if i >= 10 {
				b.WriteString("More candidates available during preparation.\r\n")
				break
			}
			fmt.Fprintf(&b, "%s (%d records): %s\r\n%s\r\n", func() string {
				if c.Eligible {
					return "Eligible"
				}
				return "Not eligible"
			}(), c.Records, c.Path, c.Note)
		}
	}
	if p, ok := ui.plans[guideKey(f)]; ok {
		fmt.Fprintf(&b, "\r\nPrepared recovery: %s\r\n%s\r\nOriginal: %s\r\nIntact-record export: %s\r\n", p.Mode, p.Note, p.Original, p.Export)
		if p.Installable {
			fmt.Fprintf(&b, "Ready for explicit approval: %d records; %d damaged lines supplied by matching copy; prepared bytes: %d\r\n%s\r\nSHA-256: %s\r\n", p.Records, p.Restored, p.Size, p.Prepared, p.PreparedHash)
		}
	}
	return b.String()
}
func guideRefresh() {
	if !ui.ready {
		return
	}
	setEnabled(idGuideToggle, !ui.busy)
	if !ui.guided || ui.mode != modeSessions {
		return
	}
	f, _ := selected()
	ok := !ui.busy && rootMatches() && f != nil && ui.viewer == nil
	setEnabled(idGuideMore, false)
	setEnabled(idGuidePrepared, false)
	setEnabled(idGuideUndo, !ui.busy && ui.lastPlan != nil && rootMatches() && ui.lastPlan.Root == ui.scan.Root && ui.lastPlan.OutputRoot == textOf(ui.controls[idOut]))
	setEnabled(idGuideNextIssue, !ui.busy && ui.hasScan && ui.issues > 0 && ui.viewer == nil)
	setEnabled(idGuideNext, !ui.busy && ui.viewer == nil)
	step, hint, caption := "STEP 1 / 5  |  Find and scan", "Confirm the folders above. Scanning is read-only and excludes media and uploads.", "1. Scan Codex files"
	if ui.hasScan {
		step = "STEP 2 / 5  |  Review findings"
		hint = "Select an unresolved file. Healthy files need no repair; unreadable and unverified files need a retry, not recovery."
		caption = "2. Verify selected file"
		if f == nil {
			caption = "Show next unresolved file"
			if ui.issues == 0 {
				caption = "Scan again"
				hint = "No unresolved findings in this scan. Optional: Backup all valid."
			}
		}
		if f != nil && f.Status == healthy {
			caption = "Next unresolved file"
			hint = "This file passed validation. Do not repair it."
			if ui.issues == 0 {
				caption = "Scan again"
			}
		}
		if f != nil && (reviewBlocks(*f) || f.Decision == "DEFERRED THIS SCAN") {
			caption = "Next unresolved file"
			hint = "Your saved review blocks recovery. Undo review if needed."
			if ui.issues == 0 {
				caption = "Scan again"
			}
		}
		if f != nil && eligibleGuided(*f) {
			k := guideKey(*f)
			r, searched := ui.guideResults[k]
			p, prepared := ui.plans[k]
			step = "STEP 3 / 5  |  Find earlier copies"
			hint = "Search the selected Codex folder, backup store, Documents, Desktop and Downloads for the matching session."
			caption = "3. Find earlier copies (read-only)"
			setEnabled(idGuideMore, ok && f.Kind == "ROLLOUT")
			if searched {
				step = "STEP 4 / 5  |  Preserve and prepare"
				hint = "Choose a validated matching copy if available, or export intact records. The original stays untouched."
				caption = "4. Prepare verified recovery"
				if r.Incomplete {
					hint = "The search was incomplete. Search more locations or continue with intact-record salvage."
				}
			}
			if prepared {
				setEnabled(idGuidePrepared, !ui.busy && p.Original != "")
				step = "STEP 5 / 5  |  Review and install"
				hint = "Review the plan and close Codex. Check the box, then explicitly approve the exact live replacement."
				caption = "5. Review and install prepared file"
				if !p.Installable {
					caption = "Next unresolved file"
					hint = "Original preserved; live installation unavailable. See details for export or backup requirements."
					if ui.issues == 0 {
						caption = "Scan again"
					}
				}
			}
		}
	}
	if ui.cancelGuide != nil {
		caption = "Cancel copy search"
		setEnabled(idGuideNext, true)
		hint = "Searching matching state filenames only. No live files are being modified."
	}
	if ui.busy && ui.cancelGuide == nil {
		caption = "Operation in progress..."
		setEnabled(idGuideNext, false)
	}
	setText(ui.labels["guideStep"], step)
	setText(ui.labels["guideHint"], hint)
	setText(ui.controls[idGuideNext], caption)
}
func nextUnresolved() {
	if !ui.hasScan {
		return
	}
	_, current := selected()
	n := len(ui.scan.Findings)
	for i := 1; i <= n; i++ {
		j := (current + i + n) % n
		if j == current && n > 1 {
			continue
		}
		if pendingAction(ui.scan.Findings[j]) {
			sendMessage.Call(ui.controls[idPending], 0xf1, 1, 0)
			setText(ui.controls[idSearch], "")
			matches := pendingMatches(ui.scan, "", true)
			for pos, idx := range matches {
				if idx == j {
					ui.resultPage = pos / resultsPageSize
					renderList()
					row := pos % resultsPageSize
					item := lvitem{State: 3, StateMask: 3}
					sendMessage.Call(ui.controls[idList], lvmSetItemState, uintptr(row), uintptr(unsafe.Pointer(&item)))
					sendMessage.Call(ui.controls[idList], lvmFirst+19, uintptr(row), 0)
					detail()
					return
				}
			}
		}
	}
	status("No other unresolved file. Rescan or select a file manually.")
}
func startGuideSearch(f Finding, extra []string, deep bool) {
	s := ui.scan
	out := textOf(ui.controls[idOut])
	key := guideKey(f)
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelGuide = cancel
	begin("Finding earlier copies (read-only)...")
	go func() {
		r := findEarlier(ctx, s, f, out, extra, deep, progress())
		emit(event{kind: "guide-search", guideKey: key, copies: r, source: f})
	}()
}
func guideCommand(id int) {
	if id == idGuideUndo {
		if ui.lastPlan == nil || !rootMatches() {
			return
		}
		p := *ui.lastPlan
		if p.Root != ui.scan.Root || p.OutputRoot != textOf(ui.controls[idOut]) {
			return
		}
		checked, _, _ := sendMessage.Call(ui.controls[idClosed], 0xf0, 0, 0)
		if checked != 1 {
			notify("Close Codex first", "Close Codex, then tick 'Codex is fully closed'.", 0x40)
			return
		}
		if e := checkCodexClosed(); e != nil {
			notify("Close Codex first", e.Error(), 0x30)
			return
		}
		if notify("Undo last installation", "This restores the exact previous (possibly corrupted) bytes, not a healthy backup. The installed copy will also be preserved. If Codex has changed the file since installation, undo is blocked.\n\n"+filepath.Join(p.Root, p.Relative)+"\n\nRestore the original?", 0x4|0x30|0x100) != 6 {
			return
		}
		begin("Checking and restoring original bytes...")
		go func() {
			m, g, e := undoGuided(p, true)
			emit(event{kind: "guide-undo", label: m, source: g, plan: p, err: e})
		}()
		return
	}
	if id == idGuideNextIssue {
		nextUnresolved()
		return
	}
	if id == idGuideNext && !rootMatches() {
		command(idScan, 0)
		return
	}
	f, _ := selected()
	if f == nil {
		if id == idGuideNext {
			if ui.issues == 0 {
				command(idScan, 0)
			} else {
				nextUnresolved()
			}
		}
		return
	}
	ff := *f
	k := guideKey(ff)
	s := ui.scan
	out := textOf(ui.controls[idOut])
	p, prepared := ui.plans[k]
	r, searched := ui.guideResults[k]
	if id == idGuidePrepared {
		if prepared && p.Original != "" {
			path := p.Original
			if p.Prepared != "" {
				path = p.Prepared
			} else if p.Export != "" {
				path = p.Export
			}
			if e := revealFile(path); e != nil {
				notify("Open recovery files", e.Error(), 0x30)
			}
		}
		return
	}
	if id == idGuideMore {
		if !eligibleGuided(ff) || ff.Kind != "ROLLOUT" {
			return
		}
		which := notify("Search more locations", "Yes = choose an additional folder. No = search all accessible local drives (can be slow). Cancel = return. Only matching rollout filenames are opened.", 0x3|0x20|0x100)
		if which == 2 {
			return
		}
		var extra []string
		if which == 6 {
			q := browse("Choose folder containing older Codex copies")
			if q == "" {
				return
			}
			extra = []string{q}
		}
		startGuideSearch(ff, extra, which == 7)
		return
	}
	if id != idGuideNext {
		return
	}
	if ff.Status == healthy || reviewBlocks(ff) || ff.Decision == "DEFERRED THIS SCAN" {
		if ui.issues == 0 {
			command(idScan, 0)
		} else {
			nextUnresolved()
		}
		return
	}
	if !eligibleGuided(ff) {
		reviewAction(ff, "VERIFY")
		return
	}
	if !searched {
		startGuideSearch(ff, nil, false)
		return
	}
	if prepared {
		if !p.Installable {
			nextUnresolved()
			return
		}
		checked, _, _ := sendMessage.Call(ui.controls[idClosed], 0xf0, 0, 0)
		if checked != 1 {
			notify("Close Codex first", "Close all Codex/ChatGPT app and CLI processes, then tick 'Codex is fully closed'. No files changed.", 0x40)
			return
		}
		if e := checkCodexClosed(); e != nil {
			notify("Close Codex first", e.Error(), 0x30)
			return
		}
		loss := fmt.Sprintf("Current intact records: %d; invalid lines: %d (%d rejected bytes). Prepared records: %d.", p.Valid, p.Missing, p.RejectedBytes, p.Records)
		if p.Mode == "Salvage intact records only" {
			loss += fmt.Sprintf("\n\nWARNING: %d invalid record(s) will be excluded. Their missing contents are NOT restored. A syntactically valid file may still have incomplete session history.", p.Missing)
		} else {
			loss += "\n\nAn earlier validated snapshot will be installed. Historical completeness and application compatibility are not guaranteed."
		}
		if notify("FINAL CONFIRMATION - change live Codex file", fmt.Sprintf("%s\n\n%s\n\n%s\n\nOriginal verified copy:\n%s\nPrepared SHA-256:\n%s\n\nKeep Codex closed. Install exactly this prepared file?", filepath.Join(s.Root, ff.Relative), p.Mode, loss, p.Original, p.PreparedHash), 0x4|0x30|0x100) != 6 {
			return
		}
		begin("Rechecking original and prepared data; installing only the approved file...")
		go func() {
			m, g, e := applyGuided(s, ff, p, out, true)
			emit(event{kind: "guide-install", guideKey: k, label: m, source: g, err: e, plan: p})
		}()
		return
	}
	var choice *EarlierCopy
	for _, c := range r.Copies {
		if !c.Eligible {
			continue
		}
		v := notify("Validated earlier copy", fmt.Sprintf("%s\n\n%d records | %d bytes\n%s\nSHA-256: %s\n\nUse this copy? Yes = prepare it, No = next candidate or salvage, Cancel = return.", c.Path, c.Records, c.Size, c.Note, c.SHA256), 0x3|0x20|0x100)
		if v == 2 {
			return
		}
		if v == 6 {
			cc := c
			choice = &cc
			break
		}
	}
	message := fmt.Sprintf("Preserve the exact damaged original outside Codex and prepare recovery for:\n%s\n\n%d intact records; %d invalid lines.\n", ff.Relative, ff.Valid, ff.Invalid)
	if choice == nil {
		message += "No earlier copy selected. Only intact records can be salvaged. Missing information requires a backup."
	} else {
		message += "Use the selected earlier validated copy. All surviving records must match in position if any are present."
	}
	message += "\n\nThis writes external copies only. No live Codex file is changed. Continue?"
	if notify("Prepare recovery", message, 0x4|0x20|0x100) != 6 {
		return
	}
	begin("Preserving original and preparing verified recovery...")
	go func() {
		p, e := prepareGuided(s, ff, out, choice, progress())
		emit(event{kind: "guide-plan", guideKey: k, plan: p, err: e, source: ff})
	}()
}
func finishGuide(e event) {
	ui.busy = false
	switch e.kind {
	case "guide-search":
		if ui.cancelGuide != nil {
			ui.cancelGuide()
			ui.cancelGuide = nil
		}
		// Merge additional search results without reintroducing duplicates. Fresh
		// preparation independently checks the exact hash before it can be used.
		old := ui.guideResults[e.guideKey]
		r := e.copies
		seen := map[string]bool{}
		for _, c := range r.Copies {
			seen[rootKey(c.Path)] = true
		}
		for _, c := range old.Copies {
			if !seen[rootKey(c.Path)] {
				r.Copies = append(r.Copies, c)
			}
		}
		ui.guideResults[e.guideKey] = r
		delete(ui.plans, e.guideKey)
		status(fmt.Sprintf("Earlier-copy search complete: %d candidate(s), %d skipped. Review details.", len(r.Copies), r.Skipped))
	case "guide-plan":
		if e.plan.Store != "" {
			ui.lastFolder = e.plan.Store
		}
		if e.err == nil {
			ui.plans[e.guideKey] = e.plan
			status("Recovery preparation finished. Original unchanged.")
			notify("Recovery prepared", e.plan.Note+"\n\nOriginal: "+e.plan.Original+"\nExport: "+e.plan.Export, 0x40)
		}
	case "guide-install":
		delete(ui.plans, e.guideKey)
		sendMessage.Call(ui.controls[idClosed], 0xf1, 0, 0)
		if e.err == nil {
			pp := e.plan
			ui.lastPlan = &pp
			for i := range ui.scan.Findings {
				if ui.scan.Findings[i].Relative == e.source.Relative {
					ui.scan.Findings[i] = e.source
					break
				}
			}
			renderList()
			status("Installed file passed post-install structural validation.")
			notify("Installation verified", e.label+"\n\nReplacement passes structural validation. Reopen Codex and confirm the session opens. Missing history may still be absent.", 0x40)
		} else {
			clearScan()
			status("Installation stopped or could not be verified. Keep Codex closed and rescan.")
		}
	case "guide-undo":
		sendMessage.Call(ui.controls[idClosed], 0xf1, 0, 0)
		if e.err == nil {
			ui.lastPlan = nil
			for i := range ui.scan.Findings {
				if ui.scan.Findings[i].Relative == e.source.Relative {
					ui.scan.Findings[i] = e.source
					break
				}
			}
			renderList()
			status("Original bytes restored; previous issue may be present again.")
			notify("Undo verified", e.label, 0x40)
		} else {
			clearScan()
			status("Undo stopped. Rescan; check preserved files.")
		}
	}
	if e.err != nil {
		status("Operation stopped: " + e.err.Error())
		notify("Operation stopped", e.err.Error()+"\n\n"+e.label+"\nPreserved copy (if created): "+e.plan.Original, 0x30)
	}
	if ui.viewer == nil {
		detail()
	}
	refresh()
	layout()
}
