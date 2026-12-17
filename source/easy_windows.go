//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

const (
	idModeChecks = 210 + iota
	idModeRecovery
	idEasyScan
	idEasyMain
	idEasyList
	idEasyFilter
	idEasyPrev
	idEasyNext
	idEasyFolder
	idEasyClean
	idEasyUndo
	idEasyStop
	idEasyBackup
	idEasyRetry
	idBackChats
	idModeRepair
	idPickPage
	idPickClear
	idScanMeter
	idReturnFiles
	idEarlier
	idAddEarlier
	idClearEarlier
	idUseEarlier
	idShowBackup
	idOffline
	idAskGPT
	idCopyPicker
	idCopyBack
	idFolders
	idMoveChecked
	idOtherOption
	idOpenBackup
	idReviewQueue
	idEasyEnd
)

type easyView struct {
	reviewQueue                        bool
	explain                            explanationPage
	rescanned                          rescanReceipt
	solo                               *readOnlyBackup
	copies                             copyResult
	viewCopies, expanded, backupOnly   bool
	backPicks                          repairSelection
	watchPending                       bool
	watchDigest                        string
	viewBackup, ignoreAuto, autoSource bool
	updateReport                       string
	picks                              repairSelection
	drag                               boxSelection
	earlier                            string
	matches                            earlierResults
	focusAfter                         int

	showingPlan                      bool
	last                             ScanResult
	scan                             ScanResult
	batch                            repairBatch
	backup                           string
	page                             int
	order                            []int
	onlyProblems, rendering, working bool
	live                             *liveCheck
}

func simpleMode() bool {
	return ui.mode == modeChecks || ui.mode == modeRecovery || ui.mode == modeRepair
}
func pageHint() string {
	switch ui.mode {
	case modeChecks:
		return tagline + "    /    Scan local Codex files or compare them with a backup."
	case modeRecovery:
		return "Review the checked copies before replacing any files in Codex."
	case modeRepair:
		return "Your originals stay in place. Only verified copies can go to Restore."
	case modeExplain:
		return "File explanation    /    This review runs locally and changes nothing."
	case modeAsk:
		return "File analysis    /    Choose Codex for an answer here or ChatGPT for a draft."
	case modeHelp:
		return "Help    /    Choose a topic or search all instructions offline."
	case modeSettings:
		return "File    /    Properties"
	case modeChats:
		return "Find a Codex session, save its text or recover chats from a ChatGPT export."
	case modeProject:
		return "Collect source files and earlier versions in a separate project folder."
	case modeDeep:
		return "Extract readable text and code without installing anything."
	default:
		return "Advanced tools    /    Inspect sessions, compare backups and review individual files."
	}
}

type drawControl struct {
	kind, id, index, action, state uint32
	window, dc                     uintptr
	area                           rect
	data                           uintptr
}

func makeEasyControls() {
	ui.easy = easyView{}
	label("earlier", "Backup source", ui.baseFont, false)
	control("EDIT", "", idEarlier, wsTabstop|esReadOnly|esAutoHscroll, 0x200, ui.baseFont)
	button(idAddEarlier, "Add backup folder…")
	button(idClearEarlier, "Clear")
	button(idUseEarlier, "Use backup")
	button(idShowBackup, "Backup files")
	button(idOffline, "Verify offline")
	button(idCopyPicker, "Choose individual files...")
	button(idOpenBackup, "Open backup folder...")
	button(idFolders, "Change folders")
	button(idCopyBack, "Back to files")
	button(idMoveChecked, "Move to Safety...")
	button(idOtherOption, "Repair a copy")
	button(idAskGPT, "Ask Codex or ChatGPT")
	ui.easy.setEarlier(ui.prefs.Earlier)
	control("STATIC", "Check files, repair separate copies, then choose what to restore.", idBadge, 13, 0, ui.baseFont)
	control("BUTTON", "Check all", idPickPage, wsTabstop|5, 0, ui.baseFont)
	button(idPickClear, "Clear all")
	control("msctls_progress32", "", idScanMeter, 1, 0, ui.baseFont)
	label("easyTitle", "Check your files", ui.titleFont, false)
	label("easyHelp", "", ui.baseFont, true)
	label("easyEmpty", "", ui.sectionFont, false)
	label("easyTip", "", ui.baseFont, true)
	label("easyPages", "", ui.smallFont, true)
	button(idEasyScan, "Check files")
	button(idEasyMain, "Repair copies")
	button(idEasyBackup, "Create backup…")
	button(idEasyStop, "Cancel")
	button(idEasyFilter, "Only issues")
	button(idReviewQueue, "Review")
	button(idEasyPrev, "Previous")
	button(idEasyNext, "Next")
	button(idEasyFolder, "Open copies")
	button(idEasyClean, "Clean up")
	button(idReturnFiles, "Return originals")
	button(idEasyUndo, "Undo restore")
	button(idEasyRetry, "New scan")
	button(idBackChats, "Back up all chats")
	list := control("SysListView32", "", idEasyList, wsTabstop|wsBorder|1|4|8, 0, ui.baseFont)
	hookSelection(list)
	sendMessage.Call(list, lvmSetExtended, 0, 0x20|0x10000)
	themeList(list)
	for i, s := range []string{"Status", "File", "Type", "What you can do"} {
		col := lvcol{Mask: 1 | 2 | 4 | 8, Cx: 100, Text: u16(s), SubItem: int32(i)}
		sendMessage.Call(list, lvmInsertColumn, uintptr(i), uintptr(unsafe.Pointer(&col)))
	}
}
func (v *easyView) hasBatch() bool {
	root, e := canonical(textOf(ui.controls[idRoot]))
	return e == nil && v.batch.Folder != "" && rootKey(root) == rootKey(v.batch.Root) && v.batch.Out == textOf(ui.controls[idOut])
}
func (v *easyView) plan() bool {
	return !v.copyView() && (ui.mode == modeRecovery || ui.mode == modeRepair) && v.hasBatch()
}
func (v *easyView) repairCount() int {
	n := 0
	for _, f := range v.scan.Findings {
		if canPick(f) {
			n++
		}
	}
	return n
}

// Informational layout differences stay visible in Show all. They
// never count as a failed scan or authorize writes to a backup.
func attention(f Finding) bool {
	return !f.approvedBackup() && f.Status != healthy && f.Status != readable && !f.FormatOnly && !(f.Database != nil && f.Database.Passed)
}
func (v *easyView) inReviewView(f Finding) bool {
	if v.reviewQueue {
		return f.mayApprove() && !f.approvedBackup()
	}
	if v.backupView() {
		return !v.backupOnly || attention(f)
	}
	return !v.onlyProblems || attention(f)
}
func hasIssues(s ScanResult) bool {
	for _, f := range s.Findings {
		if attention(f) {
			return true
		}
	}
	return false
}
func (v *easyView) totals() (bad, reviewed, good, eligible int) {
	for _, f := range v.scan.Findings {
		switch {
		case f.VerifiedIssue:
			bad++
		case !attention(f):
			good++
		default:
			reviewed++
		}
		if canPick(f) {
			eligible++
		}
	}
	reviewed += len(v.scan.Warnings)
	return
}
func (v *easyView) home() bool {
	return ui.mode == modeChecks && v.live == nil && v.scan.Root == "" && !v.hasBatch() && !v.separateBackup()
}
func (v *easyView) showFolders() bool { return v.home() || v.expanded && v.live == nil }
func layoutEasy(w, h int) {
	v := &ui.easy
	for _, hw := range ui.controls {
		visible(hw, false)
	}
	for k, hw := range ui.labels {
		visible(hw, k == "title" || k == "subtitle" || k == "status")
	}
	layoutModeHeader(w)
	m, right := 22, w-22
	c := func(id, x, y, width, height int) { move(ui.controls[id], x, y, width, height) }
	l := func(id string, x, y, width, height int) { move(ui.labels[id], x, y, width, height) }
	layoutFooter(w, h-29, 23)
	l("subtitle", m, 55, w-240, 23)
	c(idFolders, right-166, 50, 166, 30)
	end := h - 78
	top := 96
	home := v.home()
	if home {
		artH := min(246, max(140, h-435))
		c(idBadge, m, 92, w-44, artH)
		y := 92 + artH + 15
		c(idEasyScan, m, y, 238, 45)
		c(idOpenBackup, right-455, y+4, 226, 37)
		c(idExplainFolder, right-218, y+4, 218, 37)
		c(idEasyStop, m, y, 194, 45)
		l("easyTitle", m, y+71, w-255, 38)
		c(idFind, right-182, y+71, 182, 34)
		top = y + 120
		l("easyHelp", m, top+120, w-44, 40)
	}
	if v.showFolders() {
		l("root", m, top+5, 136, 23)
		l("out", m, top+43, 136, 23)
		c(idRoot, 159, top, w-305, 31)
		c(idBrowseRoot, right-114, top, 114, 31)
		c(idOut, 159, top+38, w-305, 31)
		c(idBrowseOut, right-114, top+38, 114, 31)
		top += 76
	}
	if v.showFolders() || ui.mode == modeRecovery && v.live == nil && v.batch.heldCount() > 0 {
		extra := 0
		if v.earlier != "" {
			extra = 82
		}
		l("earlier", m, top+5, 136, 23)
		c(idEarlier, 159, top, w-373-extra, 31)
		c(idAddEarlier, right-181-extra, top, 181, 31)
		c(idClearEarlier, right-72, top, 72, 31)
		top += 46
	}
	if home {
		refreshEasy()
		return
	}
	l("easyTitle", m, top+1, w-397, 39)
	l("easyHelp", m, top+45, w-45, 39)
	c(idEasyScan, right-344, top, 125, 38)
	c(idEasyMain, right-208, top, 208, 38)
	c(idEasyStop, right-150, top, 150, 38)

	c(idScanMeter, m, top+83, w-44, 6)
	listY := top + 92
	listH := max(85, (end-listY-90)*65/100)
	c(idEasyList, m, listY, w-44, listH)
	widths := []int{159, (w - 340) * 49 / 100, 93, (w - 340) * 51 / 100}
	for i, n := range widths {
		sendMessage.Call(ui.controls[idEasyList], lvmSetColumnWidth, uintptr(i), px(n))
	}
	y := listY + listH + 8
	c(idEasyFilter, m, y, 124, 29)
	left := m
	if ui.mode == modeChecks {
		left += 137
	}
	c(idPickPage, left, y, 137, 29)
	c(idPickClear, left+140, y, 95, 29)
	l("easyPages", left+249, y+4, right-192-left-249, 23)
	c(idEasyPrev, right-182, y, 88, 29)
	c(idEasyNext, right-88, y, 88, 29)
	l("detailLabel", m, y+43, w-764, 23)
	c(idExplain, right-707, y+37, 155, 29)
	c(idRevealOriginal, right-707, y+37, 155, 29)
	c(idOffline, right-542, y+37, 131, 29)
	c(idAskGPT, right-402, y+37, 191, 29)
	c(idUseEarlier, right-201, y+37, 201, 29)
	c(idOtherOption, right-201, y+37, 201, 29)
	// Keep the approval target away from backup and repair actions.
	c(idMarkOK, right-182, end, 182, 36)
	c(idReviewQueue, right-335, end, 143, 36)
	if v.plan() {
		c(idOtherOption, right-708, y+37, 157, 29)
		l("detailLabel", m, y+43, w-764, 23)
	}
	l("detail", m, y+73, w-44, max(36, end-y-84))
	l("easyEmpty", m+2, listY+16, w-55, 30)
	l("easyTip", m+2, listY+54, w-59, 100)
	c(idFind, m, end, 172, 36)
	c(idShowBackup, m, end, 172, 36)
	c(idEasyBackup, m+182, end, 186, 36)
	c(idOpenBackup, m+182, end, 223, 36)
	c(idEasyFolder, m+378, end, min(139, right-345-(m+378)), 36)
	c(idCopyPicker, right-200, end, 200, 36)
	if ui.mode == modeRepair {
		c(idCopyPicker, m, end, 185, 36)
		c(idOpenBackup, m+195, end, 220, 36)
		c(idCopyBack, m+194, end, 136, 36)
		c(idMoveChecked, m+194, end, 172, 36)
		c(idEasyFolder, m+377, end, 141, 36)
		c(idEasyRetry, right-120, end, 120, 36)
		c(idModeDeep, right-148, end, 148, 36)
	}
	if ui.mode == modeRecovery {
		c(idEasyFolder, m, end, 127, 36)
		c(idEasyUndo, m+135, end, 125, 36)
		c(idEasyClean, m+268, end, 102, 36)
		c(idReturnFiles, m+379, end, 150, 36)
		c(idEasyRetry, right-263, end, 106, 36)
		c(idModeSessions, right-149, end, 149, 36)
	}
	refreshEasy()
}
func fmtSpace(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	if n < 1<<30 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
}
func refreshEasy() {
	if !simpleMode() {
		return
	}
	v := &ui.easy
	if v.rendering {
		return
	}
	checks, repair, recovery := ui.mode == modeChecks, ui.mode == modeRepair, ui.mode == modeRecovery
	copies, plan, home := v.copyView(), v.plan(), v.home()
	scanned := v.scan.Root != ""
	rows := len(v.order) > 0
	idle := !ui.busy
	active := func(id int, show, on bool) { visible(ui.controls[id], show); setEnabled(id, idle && on) }
	reviewScreen := checks && !home && !v.hasBatch() && v.live == nil && !v.working && len(v.displayScan().Findings) > 0
	setText(ui.controls[idMarkOK], approveAction)
	active(idMarkOK, reviewScreen || checks && v.hasBatch() && !v.working && v.live == nil, false)
	active(idReviewQueue, false, false)
	active(idFolders, !home && v.live == nil, true)
	active(idExplainFolder, home, true)
	setText(ui.controls[idFolders], map[bool]string{true: "Hide folders", false: "Change folders"}[v.expanded])
	for _, id := range []int{idBrowseRoot, idBrowseOut, idRoot, idOut} {
		active(id, v.showFolders(), true)
	}
	for _, key := range []string{"root", "out"} {
		visible(ui.labels[key], v.showFolders())
	}
	earlier := (v.showFolders() || recovery && v.batch.heldCount() > 0) && v.live == nil
	for _, id := range []int{idEarlier, idAddEarlier} {
		active(id, earlier, true)
	}
	visible(ui.labels["earlier"], earlier)
	for _, k := range []string{"easyTitle", "easyHelp"} {
		visible(ui.labels[k], true)
	}
	v.earlierControls()
	visible(ui.controls[idClearEarlier], earlier && v.earlier != "")
	for _, id := range []int{idOpenBackup, idCopyPicker, idOtherOption, idMoveChecked, idCopyBack} {
		active(id, false, false)
	}
	if v.live != nil {
		liveVisibility()
		return
	}
	visible(ui.controls[idScanMeter], false)
	active(idEasyList, rows, true)
	for _, k := range []string{"detail", "detailLabel", "easyPages"} {
		visible(ui.labels[k], rows)
	}
	active(idBadge, home, true)
	active(idExplain, rows && !copies && !plan && !v.working, true)
	visible(ui.controls[idRevealOriginal], false)
	if copies {
		i := v.rowIndex()
		active(idRevealOriginal, i >= 0 && i < len(v.copies.Files) && v.copies.Files[i].Preserved, true)
	}
	for _, k := range []string{"easyEmpty", "easyTip"} {
		visible(ui.labels[k], !rows && !home)
	}
	pages := (len(v.order) + resultsPageSize - 1) / resultsPageSize
	active(idEasyNext, pages > 1, v.page+1 < pages)
	active(idEasyPrev, pages > 1, v.page > 0)
	s := v.displayScan()
	good, bad, info, eligible, cleared := 0, 0, 0, 0, 0
	reviewCount := 0
	for _, f := range s.Findings {
		if f.mayApprove() && !f.approvedBackup() {
			reviewCount++
		}
		if v.canSelect(f) {
			eligible++
		}
		if f.approvedBackup() {
			cleared++
		} else if f.Status == healthy {
			good++
		} else if !attention(f) {
			info++
		} else {
			bad++
		}
	}
	filtered := v.onlyProblems
	if v.backupView() {
		filtered = v.backupOnly
	}
	if checks && v.reviewQueue {
		filtered = true
	}
	active(idReviewQueue, reviewScreen && (reviewCount > 0 || v.reviewQueue), !v.reviewQueue && reviewCount > 0)
	setText(ui.controls[idReviewQueue], fmt.Sprintf("Review (%d)", reviewCount))
	active(idEasyFilter, checks && (filtered || good+info+cleared > 0 && bad > 0), true)
	setText(ui.controls[idEasyFilter], map[bool]string{true: "Show all", false: "Only issues"}[filtered])
	page := fmt.Sprintf("%d files", len(v.order))
	if len(v.order) == 1 {
		page = "1 file"
	}
	if v.picking() {
		selected, total := v.pageSelection()
		active(idPickPage, total > 0, total > 0)
		active(idPickClear, total > 0 || v.checkedCount() > 0, v.checkedCount() > 0)
		state := uintptr(0)
		if selected > 0 {
			state = 2
			if selected == total {
				state = 1
			}
		}
		sendMessage.Call(ui.controls[idPickPage], 0xf1, state, 0)
		cap := "Check all"
		if pages > 1 {
			cap = "Check page"
		}
		if state == 1 {
			cap = "Uncheck all"
			if pages > 1 {
				cap = "Uncheck page"
			}
		}
		setText(ui.controls[idPickPage], cap)
		if total > 0 || v.checkedCount() > 0 {
			page = fmt.Sprintf("%d selected", v.checkedCount())
		}
	} else {
		active(idPickPage, false, false)
		active(idPickClear, false, false)
	}
	if pages > 1 {
		page += fmt.Sprintf("   /   Page %d of %d", v.page+1, pages)
	}
	setText(ui.labels["easyPages"], page)
	audit := v.matches.Plan
	solo := checks && v.separateBackup()
	both := checks && scanned && audit != nil && audit.Backup.Root != ""
	active(idFind, checks && !both && !solo && !v.hasBatch(), true)
	active(idShowBackup, both || solo, true)
	if solo {
		setText(ui.controls[idShowBackup], "Back to folders")
	} else if both {
		caption := fmt.Sprintf("Backup files (%d)", len(audit.Backup.Findings))
		if v.backupView() {
			caption = fmt.Sprintf("Current files (%d)", len(v.scan.Findings))
		}
		setText(ui.controls[idShowBackup], caption)
	}
	update := checks && scanned && !v.backupView() && !v.hasBatch() && audit != nil && len(audit.Entries) > 0
	active(idEasyBackup, update, update && audit.Blocked == "" && !audit.nothingToCopy())
	if update {
		caption := "Create backup"
		if both && audit.Managed {
			caption = "Update backup"
		}
		if audit.nothingToCopy() {
			caption = "Up to date"
			if audit.Retained+audit.Review > 0 || len(audit.Live.Warnings)+len(audit.Backup.Warnings) > 0 {
				caption = "Nothing to copy"
			}
		} else if audit.Changes > 0 {
			caption = fmt.Sprintf("Back up changes (%d)", audit.Changes)
		}
		setText(ui.controls[idEasyBackup], caption)
	}
	active(idEasyFolder, copies || plan || checks && v.backup != "" && !home, true)
	active(idEasyRetry, (repair || recovery) && (scanned || plan) && !copies, true)
	active(idReturnFiles, recovery && plan && v.batch.heldCount() > 0, true)
	active(idEasyUndo, recovery && plan && v.batch.count(installedState) > 0, true)
	active(idEasyClean, recovery && plan && v.batch.reclaimable() > 0, true)
	active(idCopyPicker, false, false)
	active(idOpenBackup, !v.working && (home || solo || repair && !plan && !copies && !scanned), true)
	openCaption := "Open backup folder..."
	if home && v.earlier != "" {
		openCaption = "Check backup only"
	}
	setText(ui.controls[idOpenBackup], openCaption)
	active(idCopyBack, copies, true)
	active(idMoveChecked, false, false)
	visible(ui.controls[idEasyStop], v.working && ui.cancelSalvage != nil)
	setEnabled(idEasyStop, v.working && ui.cancelSalvage != nil)
	title, hint := "Your folders", "The backup folder is optional. You can use a .codex folder you copied yourself."
	empty, tip := "No supported files found", "Choose the folder containing config.toml or sessions, then check again."
	primary := ""
	enable := true
	if home && v.earlier != "" {
		hint = "Scan files compares both folders. Check backup only reads the backup on its own."
	}
	if checks && (scanned || solo) {
		title = "No repairs needed"
		total := len(s.Findings)
		if eligible > 0 {
			title = fmt.Sprintf("%d files to repair", eligible)
			if eligible == 1 {
				title = "1 file to repair"
			}
		} else if bad > 0 {
			title = fmt.Sprintf("%d files to review", bad)
			if bad == 1 {
				title = "1 file to review"
			}
		}
		if total == 0 {
			title = "No files checked"
		}
		hint = fmt.Sprintf("%d checked    /    %d passed    /    %d read-only    /    %d to review", total, good, info, bad-eligible)
		if cleared > 0 {
			hint += fmt.Sprintf("    /    %d cleared", cleared)
		}
		if eligible > 0 {
			if v.picks == nil {
				hint += "\r\nReview repairs selects confirmed problems only. Uncheck any files you want to leave out."
			} else {
				hint += "\r\nYour checkboxes carry over to Repair copies."
			}
		} else if reviewCount > 0 {
			hint += "\r\nSelect a file and read the finding. Use Clear review to allow that version into backups."
		} else if bad > 0 || info > 0 {
			hint += "\r\nSelect a file and choose Explain result to see what needs checking."
		}
		if solo {
			title = "Backup only"
			if bad > 0 {
				title += fmt.Sprintf("    /    %d to review", bad)
			} else if good > 0 {
				title += fmt.Sprintf("    /    %d passed", good)
			}
			hint = "Read-only    /    " + backupLabel(s.Root)
			empty = "No supported backup files found"
			tip = "Select the copy containing config.toml, sessions or a supported database. File also lets you choose individual files."
		} else if both {
			if v.backupView() {
				title = "Backup    /    " + title
				hint = "Work on copies from this backup. The source stays untouched."
				empty = "No supported backup files found"
				tip = "Choose the folder that contains the backed-up Codex files."
			} else {
				other := 0
				for _, f := range audit.Backup.Findings {
					if attention(f) {
						other++
					}
				}
				hint = strings.Split(hint, "\r\n")[0] + fmt.Sprintf("\r\nBackup   %d to check    /    %d new or changed", other, audit.Changes)
			}
		}
		if audit != nil && audit.Blocked != "" {
			hint = audit.Blocked
		}
		if n := len(s.Warnings); n > 0 {
			hint = fmt.Sprintf("Incomplete check. %d paths could not be read. Review the report.", n)
		}
		if v.backupView() {
			primary = v.rowAction()
		} else if eligible > 0 {
			primary = "Review repairs"
		}
	}
	if reviewScreen && v.reviewQueue {
		title = fmt.Sprintf("Review for backup (%d)", reviewCount)
		hint = "Clear review lets this version enter backup checks. Read the details first."
		if cleared > 0 {
			hint = fmt.Sprintf("%d cleared.  %s", cleared, hint)
		}
	}
	if reviewScreen && filtered && !rows && (cleared > 0 || v.reviewQueue) {
		title = "Review complete"
		empty = "No more files in this list"
		tip = "Choose Show all to see cleared files or reopen a review."
		if cleared > 0 {
			hint = fmt.Sprintf("%d cleared. Saved decisions apply only to those exact files.", cleared)
		}
		if !v.backupView() && audit != nil && audit.Blocked == "" && audit.Changes > 0 {
			tip = "Choose Back up changes to save eligible files. Show all lets you reopen a review."
		}
		if v.reviewQueue && bad > 0 {
			title = "No more files to clear"
			tip = "Other files still need attention. Choose Show all to check them."
		}
	}
	if reviewScreen && (v.reviewQueue || !rows && filtered) {
		if len(s.Warnings) > 0 {
			hint += fmt.Sprintf("\r\nIncomplete check. %d paths could not be read. Review the report.", len(s.Warnings))
		}
		if audit != nil && audit.Blocked != "" {
			tip = audit.Blocked
			if rows {
				hint += "\r\n" + audit.Blocked
			}
		}
	}
	if repair {
		title = "Repair copies"
		empty = "Scan your files first"
		tip = "Check files finds what can be repaired. You can also open a backup folder from File."
		hint = "No live files will be changed during repair."
		if rows {
			n := v.checkedCount()
			title = fmt.Sprintf("%d of %d selected", n, len(v.order))
			hint = "Untouched files go in Originals. Repaired files go in Ready.\r\n" + copiesHome(textOf(ui.controls[idOut]))
			primary = fmt.Sprintf("Repair copies (%d)", n)
			enable = n > 0
		} else {
			primary = "Go to Check files"
			if scanned {
				empty = "No eligible files"
				tip = "No safe repair was found. Check files shows the reasons for each result."
			}
		}
		if v.backupView() {
			title = "Repair backup files"
			if rows {
				primary = v.rowAction()
				enable = primary != ""
			}
			hint = "Select files from this backup to repair separate copies. The source stays in place."
			if !rows {
				empty = "No damaged backup files to repair"
				tip = "Return to Check Files or choose a file directly."
			}
		}
		if plan {
			title = fmt.Sprintf("%d copies ready", v.batch.count(readyState))
			enable = true
			hint = "Open copies to see both sets of files. Restore lets you review what will go back into Codex."
			primary = reviewCopyAction
		}
		if copies {
			title = copySummary(v.copies)
			enable = true
			hint = copyLocationHint(v.copies)
			primary = ""
			if i := v.rowIndex(); i >= 0 && i < len(v.copies.Files) && v.copies.Files[i].State == readyState {
				primary = "Show repaired file"
			}
			setText(ui.controls[idCopyBack], map[bool]string{true: "Back to plan", false: "Back to files"}[v.hasBatch()])
			setText(ui.labels["easyPages"], fmt.Sprintf("%d checked", len(v.copies.Files))+func() string {
				if pages > 1 {
					return fmt.Sprintf("   /   Page %d of %d", v.page+1, pages)
				}
				return ""
			}())
		}
	}
	if recovery {
		title = "Restore to Codex"
		hint = "Only the replacements you check and confirm can be installed."
		empty = "No copies ready yet"
		tip = "Use Repair copies first. Only verified copies will appear here for approval.\r\nTo resume a previous move, choose File > Reopen safety folder."
		primary = "Go to Check files"
		if v.repairCount() > 0 {
			primary = "Go to Repair copies"
		}
		if !plan && len(v.copies.Files) > 0 {
			primary = "View copy results"
		}
		if plan {
			n := v.batch.selected()
			ready := v.batch.count(readyState)
			done := v.batch.count(installedState)
			title = fmt.Sprintf("%d ready    /    %d selected", ready, n)
			if done > 0 {
				title = fmt.Sprintf("%d restored    /    %d ready", done, ready)
			}
			hint = "Check only the files you want to replace. Close Codex and ChatGPT before restoring.\r\n" + v.batch.Root
			for _, item := range v.batch.Items {
				if item.State == readyState && (item.Lost > 0 || item.FromBackup != "") {
					hint = "Check omissions and older backups before selecting them. Close Codex and ChatGPT first.\r\n" + v.batch.Root
					break
				}
			}
			primary = fmt.Sprintf("Restore selected (%d)", n)
			enable = n > 0
			if v.batch.heldCount() > 0 {
				hint = fmt.Sprintf("%d outside Codex. Restore checked copies or return the remaining originals with their previous damage.", v.batch.heldCount())
			}
			if done > 0 && n == 0 {
				hint = "Keep your safety copies. Undo is available while this recovery is open."
			}
			if ready == 0 {
				primary = "Open copies"
				if done == 0 {
					title = "No verified replacement"
					hint = "Your files are unchanged. Select a row for the reason."
				}
				enable = true
			}
			if v.batch.Startup && len(v.batch.Items) == 1 {
				if done == 1 {
					title = "config.toml restored"
					hint = "Check your settings before resuming. Both safety copies are retained."
				} else if waitingConfig(v.batch) && v.batch.Items[0].Earlier == nil {
					title = "Waiting for config.toml"
					hint = "Reopen the app to try fresh settings or choose a verified backup."
				} else if v.batch.Items[0].State == "New config" {
					title = "New config.toml detected"
					hint = v.batch.Items[0].Note
				}
			}
		}
	}
	if checks && v.hasBatch() {
		title = "Restore plan open"
		primary = "Return to Restore"
		hint = "To clear a file for backup, choose Scan again. This closes the restore plan and keeps your saved copies."
		if v.batch.heldCount() > 0 {
			hint = "Some originals are still outside Codex. Return to Restore to review them before starting a new scan."
		}
		empty = "Your copies are saved"
		tip = v.batch.Folder
	}
	if primary == copyAction {
		primary = checkedCaption(v.checkedCount())
	}
	if v.working {
		title = "Checking your files"
		if repair {
			title = "Preparing copies"
		} else if recovery {
			title = "Checking replacements"
		}
		hint = "Follow progress at the bottom of the window."
	}
	if rows && !v.working {
		if f, ok := v.selectedFinding(); ok && f.mayApprove() && checks {
			if a, ok := selectedInfo(idEasyList); ok {
				if label := approvalButton(f, a); label != "" {
					setText(ui.controls[idMarkOK], label)
					active(idMarkOK, true, true)
				}
			}
		}
		if choice, yes := v.choice(); yes && (copies || v.checkedCount() == 0) && primary != "Review backup" {
			caption := "Review backup"
			if !choice.Backup.Usable {
				caption = reviewCopyAction
			}
			setText(ui.controls[idOtherOption], caption)
			active(idOtherOption, true, true)
		} else if plan && (v.batch.heldCount() > 0 || v.rowIndex() >= 0 && v.rowIndex() < len(v.batch.Items) && v.batch.Items[v.rowIndex()].State != readyState && v.batch.Items[v.rowIndex()].State != installedState) {
			if s, ok := v.selectedSource(); ok && checkKind(s.Relative) != "SQLite" {
				setText(ui.controls[idOtherOption], copyAction)
				active(idOtherOption, true, true)
			}
		}
	}
	active(idEasyScan, checks && !v.working, solo || strings.TrimSpace(textOf(ui.controls[idRoot])) != "")
	active(idEasyMain, !home && !v.working && primary != "", enable)
	setText(ui.controls[idEasyMain], primary)
	setText(ui.controls[idEasyScan], map[bool]string{true: "Scan files", false: "Scan again"}[home])
	setText(ui.labels["easyTitle"], title)
	if !home && !copies && !plan && !v.working && v.rescanned.root != "" && v.rescanned.root == v.displayScan().Root {
		hint = v.rescanned.line + "\r\n" + v.rescanned.detail
	}
	setText(ui.labels["easyHelp"], hint)
	setText(ui.labels["easyEmpty"], empty)
	setText(ui.labels["easyTip"], tip)
	setText(ui.labels["detailLabel"], map[bool]string{true: "Repair details", false: "File details"}[copies])
	setText(ui.controls[idOffline], "Verify offline")
	if copies {
		i := v.rowIndex()
		if i >= 0 && i < len(v.copies.Files) && v.copies.Files[i].State == readyState {
			setText(ui.controls[idOffline], "Verify copy")
		}
		supported := i >= 0 && i < len(v.copies.Files) && checkKind(v.copies.Files[i].Input.Relative) != ""
		active(idAskGPT, i >= 0 && i < len(v.copies.Files) && supportsQuestion(v.copies.Files[i].Input.Relative), true)
		active(idOffline, supported || i >= 0 && i < len(v.copies.Files) && v.copies.Files[i].State == readyState, true)
	}
}
func plainAction(f Finding) string {
	switch {
	case f.approvedBackup():
		return "Approved for backup"
	case f.Status == readable:
		return "Layout differs. Leave unchanged."
	case f.RepairBlock != "":
		return "Format error. Repair blocked."
	case fileLabel(f) == "Format valid":
		return "Format only • view details"
	case f.Status == healthy:
		return "No action needed"
	case needsRepair(f) && !canPick(f):
		return "Review only • see details"
	case f.Pattern == "Trailing NUL bytes":
		return "Trailing NULs • review copy"
	case f.Size == 0 && f.SHA256 != "":
		return "Check for an earlier copy"
	case f.VerifiedIssue && f.Kind == "SQLite":
		return "Look for a backup"
	case f.VerifiedIssue:
		if ui.mode == modeRepair {
			switch f.Kind {
			case "TOML", "JSON":
				return "Check for padding or a backup"
			case "ROLLOUT", "JSONL":
				return "Keep intact records or use a backup"
			}
		}
		return "Review in Repair copies"
	case f.Kind == "SQLite":
		return "Explain result before changing"
	case f.Status == review:
		return "Review before changing"
	default:
		return "Check again when idle"
	}
}
func renderEasy() {
	if !simpleMode() {
		return
	}
	v := &ui.easy
	v.rendering = true
	list := ui.controls[idEasyList]
	sendMessage.Call(list, wmSetRedraw, 0, 0)
	sendMessage.Call(list, lvmDeleteAll, 0, 0)
	plan := v.plan()
	v.order = nil
	v.showingPlan = plan
	if v.copyView() {
		for i := range v.copies.Files {
			v.order = append(v.order, i)
		}
	} else if plan {
		for i := range v.batch.Items {
			v.order = append(v.order, i)
		}
	} else {
		for i, f := range v.displayScan().Findings {
			if ui.mode == modeRecovery || ui.mode == modeRepair && !v.canSelect(f) {
				continue
			}
			if ui.mode == modeChecks && !v.inReviewView(f) {
				continue
			}
			v.order = append(v.order, i)
		}
	}
	if v.page*resultsPageSize >= len(v.order) {
		v.page = 0
	}
	style := uintptr(0)
	if v.picking() {
		style = 4
	}
	oldStyle, _, _ := sendMessage.Call(list, lvmSetExtended, 4, style)
	if style != 0 && oldStyle&4 == 0 {
		themeChecks(list)
	}
	start := v.page * resultsPageSize
	for j, idx := range v.order[start:min(start+resultsPageSize, len(v.order))] {
		var row []string
		state := uint32(0)
		if v.copyView() {
			r := v.copies.Files[idx]
			label := r.State
			if r.State == readyState && r.Omitted > 0 {
				label = "Check omissions"
			}
			row = []string{label, filepath.Base(r.Name), r.Kind, r.Note}
		} else if plan {
			r := v.batch.Items[idx]
			if ui.mode == modeRecovery && r.State == readyState {
				state = 0x1000
				if r.Selected {
					state = 0x2000
				}
			}
			row = []string{r.State, filepath.Base(r.Name), r.Kind, r.Note}
			if r.State == readyState && r.Lost > 0 {
				row[0] = "Check omissions"
			}
			if r.Held {
				if r.Earlier != nil {
					row[0] = "Backup ready"
					row[3] = "Backup   " + r.Earlier.date()
				} else if m := v.matches.lookup(r.Name, r.OldHash); m.Summary != "" {
					if m.Usable || r.State != readyState {
						row[3] = m.label()
					}
				}
			}
		} else {
			f := v.displayScan().Findings[idx]
			row = []string{fileLabel(f), filepath.Base(f.Relative), f.Kind, plainAction(f)}
			if entry, ok := v.matches.Plan.entry(f.Relative); ok && ui.mode == modeChecks {
				row[3] = entry.Decision
				if v.backupView() && entry.Decision == retainGood {
					row[3] = "Keep this copy"
				}
			}
			if m := v.matches.lookup(f.Relative, f.SHA256); !v.backupView() && m.Summary != "" && (m.Usable || ui.mode != modeChecks || m.Detail != "") {
				row[3] = m.label()
			}
			if f.Size == 0 && f.SHA256 != "" {
				row[3] = "Look for a healthy backup"
				if m := v.matches.lookup(f.Relative, f.SHA256); !v.backupView() && m.InspectOnly && m.Usable {
					row[3] = "Earlier copy available · review only"
				}
			} else if copyEligible(f) {
				row[3] = "Repair a copy"
			} else if f.Status != healthy && !f.VerifiedIssue {
				row[3] = "Review or recheck this file"
			}
			if f.Database != nil && f.Database.Passed {
				row[0] = "Check only"
				row[3] = "Snapshot passed · see limits"
			}
			if f.RepairBlock != "" {
				row[3] = plainAction(f)
			}
			if f.FormatOnly {
				row[3] = "Format check only • see details"
				if f.Status == readable {
					row[3] = plainAction(f)
				}
			}
			if f.approvedBackup() {
				row[3] = "Approved for backup"
				if entry, ok := v.matches.Plan.entry(f.Relative); ok && !v.backupView() {
					row[3] += "  /  " + entry.Decision
				}
			} else if f.mayApprove() {
				row[3] = "Clear review to allow backup"
				if v.hasBatch() {
					row[3] = "Review after a new scan"
				}
			}
			if f.Reused {
				row[3] = "Indexed • " + row[3]
			}
			if v.picking() && v.canSelect(f) {
				state = 0x1000
				if v.selection().selected(f) {
					state = 0x2000
				}
			}
		}
		for col, text := range row {
			item := lvitem{Mask: 1, Item: int32(j), SubItem: int32(col), Text: u16(text)}
			if col == 0 {
				sendMessage.Call(list, lvmInsertItem, 0, uintptr(unsafe.Pointer(&item)))
			} else {
				sendMessage.Call(list, lvmSetItemText, uintptr(j), uintptr(unsafe.Pointer(&item)))
			}
		}
		if v.picking() {
			item := lvitem{State: state, StateMask: 0xf000}
			sendMessage.Call(list, lvmSetItemState, uintptr(j), uintptr(unsafe.Pointer(&item)))
		}
	}
	if len(v.order) > 0 {
		item := lvitem{State: 3, StateMask: 3}
		row := v.focusAfter
		if row < 0 || row >= resultsPageSize || row+start >= len(v.order) {
			row = 0
		}
		sendMessage.Call(list, lvmSetItemState, uintptr(row), uintptr(unsafe.Pointer(&item)))
		if row > 0 {
			sendMessage.Call(list, 0x1013, uintptr(row), 0)
		}
	}
	v.focusAfter = 0
	sendMessage.Call(list, wmSetRedraw, 1, 0)
	invalidateRect.Call(list, 0, 1)
	v.rendering = false
	easyDetails()
	refresh()
}
func easyDetails() {
	v := &ui.easy
	if v.rendering || v.live != nil {
		return
	}
	n, _, _ := sendMessage.Call(ui.controls[idEasyList], lvmGetNext, ^uintptr(0), 2)
	idx := int(int32(n))
	if idx < 0 || idx+v.page*resultsPageSize >= len(v.order) {
		setText(ui.labels["detail"], "Choose a row to see the details.")
		return
	}
	j := v.order[idx+v.page*resultsPageSize]
	var text string
	if v.copyView() {
		if j < len(v.copies.Files) {
			setText(ui.labels["detail"], copyDetails(v.copies.Files[j]))
		}
		return
	}
	if v.plan() {
		if j >= len(v.batch.Items) {
			return
		}
		r := v.batch.Items[j]
		text = r.Name + "\r\n" + r.Note
		if r.State == readyState {
			text += "\r\nProposed copy    " + v.batch.ready(r)
		}
		if r.Held && r.Earlier == nil {
			if m := v.matches.lookup(r.Name, r.OldHash); m.Summary != "" {
				text += "\r\n" + m.description()
			}
		}
		if r.Held {
			text += "\r\nMoved to   " + v.batch.heldPath(r)
		}
		if r.FromBackup != "" {
			text += "\r\nBackup   " + r.FromBackup
		}
		if r.OriginalSaved {
			text += "\r\nUntouched copy    " + v.batch.original(r)
		}
	} else {
		activeScan := v.displayScan()
		if j >= len(activeScan.Findings) {
			return
		}
		f := activeScan.Findings[j]
		text = f.Relative + "    /    " + fmtSpace(f.Size)
		if f.IndexMark != nil {
			text += "    /    " + f.indexInfo()
		}
		if f.approvedBackup() {
			text += "\r\n" + f.approvalNote()
		} else if ui.mode == modeChecks {
			if v.hasBatch() {
				text += "\r\nFinish reviewing the restore plan before clearing files for backup."
			} else if f.mayApprove() {
				text += "\r\nClear review allows this exact file into backup checks. It does not change the file."
			} else if why := blockedReviewReason(f); why != "" {
				text += "\r\n" + why
			}
		}
		text += "\r\n" + f.Detail + "\r\n" + shortExplanation(f)
		if entry, ok := v.matches.Plan.entry(f.Relative); ok && ui.mode == modeChecks {
			if !v.backupView() {
				text += "\r\nBackup update    " + entry.Decision + "    /    " + entry.Why
			}
		}
		if v.rescanned.root == activeScan.Root && v.rescanned.name == f.Relative {
			text = v.rescanned.line + "\r\n" + text
		}
		if v.backupView() {
			text += "\r\nBackup source    " + filepath.Join(activeScan.Root, f.Relative)
			setText(ui.labels["detail"], text)
			return
		}
		if m := v.matches.lookup(f.Relative, f.SHA256); m.Summary != "" {
			text += "\r\n" + m.description()
		}
		if f.Relative == configName && f.Status != healthy {
			text += "\r\nStartup error? Choose File > Fix Codex startup to check this configuration separately."
		}
		if needsRepair(f) && !canPick(f) {
			text += "\r\nOutside the supported file types or size limit for moving. Inspect a separate backup."
		}
		if d, ok := v.matches.Checks[f.Relative]; ok && d.Hash == f.SHA256 {
			text += "\r\n" + d.description()
		} else if canPick(f) && compressed(f.Relative) {
			text += "\r\nZstandard session. Only decoded records are repaired. The compressed result is verified before restoration."
		}
		if len(v.scan.Warnings) > 0 {
			text += "\r\nAccess warning   " + v.scan.Warnings[0]
		}
	}
	setText(ui.labels["detail"], text)
}
func onEasySelection(c *listChange) {
	v := &ui.easy
	if v.rendering || ui.layingOut || ui.busy || v.live != nil {
		return
	}
	j := int(c.Item) + v.page*resultsPageSize
	if v.picking() && c.Item >= 0 && j < len(v.order) && (c.NewState^c.OldState)&0xf000 != 0 {
		v.setChecked(j, c.NewState&0xf000 == 0x2000)
		v.paintCheck(j)
	}
	easyDetails()
	refreshEasy()
}
