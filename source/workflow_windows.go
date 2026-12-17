//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const repairCopiesAction = "Repair copies"

type workflowResult struct {
	undoInfo                               undoReview
	historyMessage                         string
	approval                               string
	solo                                   *readOnlyBackup
	copies                                 copyResult
	match                                  earlierMatch
	assistant                              assistantResult
	rescanName                             string
	startup                                startupReview
	watchDigest, watchMessage, watchFolder string
	review                                 fileReview
	receipt                                updateReceipt
	matches                                earlierResults
	row                                    int
	action                                 string
	scan                                   ScanResult
	batch                                  repairBatch
	snapshot                               snapshotResult
	err                                    error
}

func showEasyFolder(path string) {
	if _, e := safeExisting(path, true); e != nil {
		notify("Folder unavailable", e.Error(), 0x30)
		return
	}
	if e := openFolder(path); e != nil {
		notify("Folder unavailable", e.Error(), 0x30)
	}
}
func easyCommand(id, code int) bool {
	if id < idModeChecks || id > idEasyEnd {
		return false
	}
	if code != 0 {
		return true
	}
	if id == idEasyStop && ui.cancelSalvage != nil {
		ui.cancelSalvage()
		status("Stopping after the current file…")
		return true
	}
	if ui.busy {
		return true
	}
	v := &ui.easy
	switch id {
	case idFolders:
		v.expanded = !v.expanded
		layout()
	case idOpenBackup:
		if v.home() && v.earlier != "" {
			openPickedBackup(v.earlier)
		} else {
			pickManualFolder()
		}
	case idCopyPicker:
		repairPicked()
	case idCopyBack:
		v.viewCopies = false
		v.page = 0
		if v.hasBatch() {
			switchMode(modeRecovery)
		} else {
			switchMode(modeChecks)
		}
	case idMoveChecked:
		// A stale accelerator from an earlier build must never move files.
		return true
	case idOtherOption:
		if v.plan() {
			if a, ok := selectedInfo(idEasyList); ok {
				repairRow(a, idEasyList)
			}
		} else {
			reviewSelectedCopy()
		}
	case idOffline, idAskGPT:
		if id == idOffline && v.copyView() {
			i := v.rowIndex()
			if i >= 0 && i < len(v.copies.Files) && v.copies.Files[i].State == readyState {
				startCopyCheck(v.copies, v.copies.Files[i], i)
				return true
			}
		}
		if a, ok := selectedInfo(idEasyList); ok {
			runReview(a, map[bool]string{true: countsAction, false: localAction}[id == idAskGPT])
		}
	case idShowBackup:
		v.reviewQueue = false
		if ui.mode == modeChecks && v.separateBackup() {
			v.backToFolders()
		} else if ui.mode == modeChecks && v.matches.Plan != nil && v.matches.Plan.Backup.Root != "" {
			v.viewBackup = !v.viewBackup
			if v.viewBackup {
				v.backupOnly = ui.prefs.OnlyIssues && hasIssues(v.displayScan())
			}
			v.page = 0
			renderEasy()
			if v.backupView() {
				status("Repair copies directly from this backup. The backup stays in place.")
			} else {
				status(v.scanSummary())
			}
		}
	case idAddEarlier:
		if simpleMode() {
			if dir := browseBackup("Choose a copied .codex folder to compare", v.earlier); dir != "" {
				if v.separateBackup() {
					openPickedBackup(dir)
				} else {
					chooseEarlier(dir)
				}
			}
		}
	case idClearEarlier:
		if simpleMode() {
			chooseEarlier("")
		}
	case idUseEarlier:
		startEarlier(true)
	case idModeRepair:
		if ui.mode != modeRepair {
			v.viewCopies = false
		}
		switchMode(modeRepair)
	case idPickPage:
		v.togglePage()
	case idPickClear:
		v.clearSelection()
	case idModeChecks:
		switchMode(modeChecks)
	case idModeRecovery:
		switchMode(modeRecovery)
	case idEasyPrev, idEasyNext:
		if id == idEasyPrev && v.page > 0 {
			v.page--
		}
		if id == idEasyNext && (v.page+1)*resultsPageSize < len(v.order) {
			v.page++
		}
		renderEasy()
	case idReviewQueue:
		if ui.mode == modeChecks && !v.hasBatch() {
			v.reviewQueue = true
			v.page, v.focusAfter = 0, 0
			v.rescanned = rescanReceipt{}
			renderEasy()
			status("Select a file and choose Clear review if you trust this version.")
		}
	case idEasyFilter:
		if v.reviewQueue {
			v.reviewQueue = false
			if v.backupView() {
				v.backupOnly = false
			} else {
				v.onlyProblems = false
			}
		} else if v.backupView() {
			v.backupOnly = !v.backupOnly
		} else {
			v.onlyProblems = !v.onlyProblems
		}
		v.page = 0
		renderEasy()
	case idEasyFolder:
		if v.copyView() {
			showEasyFolder(v.copies.Folder)
		} else if v.plan() {
			showEasyFolder(v.batch.Folder)
		} else if v.backup != "" {
			showEasyFolder(v.backup)
		}
	case idEasyScan, idEasyRetry:
		if v.separateBackup() {
			checkBackupFolder(v.earlier, false, "", 0)
			return true
		}
		if ui.mode != modeChecks {
			switchMode(modeChecks)
		}
		startWorkflow("Check")
	case idEasyBackup:
		startWorkflow(updateAction)
	case idBackChats:
		startWorkflow("Back up chats")
	case idEasyClean:
		if v.plan() {
			startWorkflow(batchClean)
		}
	case idReturnFiles:
		if ui.mode == modeRecovery && v.plan() {
			startWorkflow(batchReturn)
		}
	case idEasyUndo:
		if v.plan() {
			startWorkflow(batchUndo)
		}
	case idEasyMain:
		if !simpleMode() {
			return true
		}
		switch ui.mode {
		case modeChecks:
			if v.hasBatch() {
				switchMode(modeRecovery)
			} else if !v.backupView() && v.repairCount() > 0 {
				v.expanded = false
				switchMode(modeRepair)
			} else {
				directAction(v.rowAction())
			}
		case modeRepair:
			if v.copyView() {
				openCopy()
			} else if v.plan() {
				switchMode(modeRecovery)
			} else if len(v.order) > 0 && !v.backupView() {
				if len(v.picks) > 0 {
					startWorkflow(repairCopiesAction)
				}
			} else if len(v.order) > 0 {
				directAction(v.rowAction())
			} else {
				switchMode(modeChecks)
			}
		case modeRecovery:
			if !v.plan() && len(v.copies.Files) > 0 {
				showCopies()
			} else if !v.plan() {
				if _, _, _, n := v.totals(); n > 0 {
					switchMode(modeRepair)
				} else {
					switchMode(modeChecks)
				}
			} else if v.batch.selected() > 0 {
				startWorkflow(batchRestore)
			} else if v.batch.count(installedState) > 0 || v.batch.count(readyState) == 0 {
				showEasyFolder(v.batch.Folder)
			}
		}
	}
	return true
}
func batchPrompt(b repairBatch, action string) string {
	var files []string
	n, lost, back := 0, 0, 0
	for _, r := range b.Items {
		if !applies(r, action) {
			continue
		}
		n++
		lost += r.Lost
		if r.FromBackup != "" {
			back++
		}
		if len(files) < 8 {
			name := r.Name
			if action == batchRestore {
				name = backupPromptItem(r)
			}
			files = append(files, name)
		}
	}
	if n > len(files) {
		files = append(files, fmt.Sprintf("… and %d more in the list", n-len(files)))
	}
	var header string
	switch action {
	case batchRestore:
		header = fmt.Sprintf("Restore %d selected files to this folder?\n%s\n\nThe app will check each file again and keep the originals. File > Undo last restore covers this run, replacing the previous undo record.", n, b.Root)
		if lost > 0 {
			header += fmt.Sprintf("\nThese copies omit %d unreadable line(s). Zeros alone cannot tell us if content was lost.", lost)
		}
		if back > 0 {
			header += fmt.Sprintf("\n%d files will use older backups. Recent changes may be missing.", back)
		}
	case batchClean:
		header = "Free up to " + fmtSpace(b.reclaimable()) + " by removing only the verified staged duplicates?\n\nRestored files, originals and source backups will stay in place. File > Undo last restore remains available."
	case batchReturn:
		header = fmt.Sprintf("Return all %d originals still outside Codex, including their damage?\n\nThis skips installed repairs. Both safety copies will be kept. Existing files block the return.", n)
	case batchUndo:
		header = fmt.Sprintf("Put back all %d original files from this recovery?\n\nThis also brings back their previous damage. Files edited since restoration are protected.", n)
	}
	if action == batchRestore || action == batchUndo {
		header += "\n\nData loss is possible. Before replacing a file, Revive AI saves and verifies its current contents in\n" + filepath.Join(b.Folder, beforeChanges) + "\nIf a copy fails, replacements stop."
	}
	return header + "\n\n" + strings.Join(files, "\n") + "\n\nVerified originals\n" + filepath.Join(b.Folder, "Originals") + "\n\nClose Codex and ChatGPT before continuing."
}
func startWorkflow(action string) { startScanWorkflow(action, false) }
func startScanWorkflow(action string, full bool) {
	if ui.busy {
		return
	}
	v := &ui.easy
	root, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	var planned string
	earlier := v.earlier
	auto := !v.ignoreAuto
	audit := v.matches.Plan
	gpt := ui.gpt
	settings, existing := ui.settingsPath, v.matches
	s, b := v.scan, v.batch.clone()
	var picks repairSelection
	var prompt string
	actionTitle := action
	live := false
	switch action {
	case "Check":
		if b.heldCount() > 0 {
			prompt = fmt.Sprintf("%d files are still outside Codex. A new check closes this recovery. File > Undo last restore remains available for installed copies. Return to Recovery first if you want to put them back. You can also reopen this safety folder later.\n\n%s\n\nStart a new check?", b.heldCount(), b.Folder)
		} else if len(b.Items) > 0 && (b.count(installedState) > 0 || b.count(readyState) > 0 || b.heldCount() > 0) {
			prompt = "Start a new check and close the current repair plan?\n\nUse File > Undo last restore later. Cleanup for this run closes. Your saved copies will still be here.\n\n" + b.Folder
		}
	case "Back up chats":
		prompt = "Copy all readable active and archived sessions plus the chat index to a new backup? This includes chats outside the current search. The raw files may contain private text and tool data.\n\nSave in\n" + out
	case updateAction:
		if ui.mode != modeChecks || audit == nil || len(audit.Entries) == 0 || audit.Blocked != "" || rootKey(audit.Live.Root) != rootKey(root) || rootKey(audit.Backup.Root) != rootKey(earlier) || v.hasBatch() {
			status("Check the current folder and backup source again before updating.")
			return
		}
		if audit.nothingToCopy() {
			status("Nothing to copy. Review flagged files separately.")
			return
		}
		if !audit.Managed {
			actionTitle = "Create backup"
		}
		prompt = audit.prompt(out)
	case repairCopiesAction:
		if ui.mode != modeRepair || v.backupView() || v.copyView() || s.Root == "" {
			return
		}
		if v.hasBatch() || rootKey(s.Root) != rootKey(root) {
			status("Check the current folder and choose files first.")
			return
		}
		picks = v.picks.clone()
		_, err := picks.subset(s)
		if err != nil {
			status(err.Error())
			return
		}
		live = false
		base, e := safeOutput(out, s.Root)
		if e != nil {
			notify("Choose a safe folder", e.Error(), 0x30)
			return
		}
		planned = proposeRun(base, "Repairs")
		if e := validateDestination(s.Root); e != nil {
			status(e.Error())
			return
		}
	case batchRestore, batchClean, batchUndo, batchReturn:
		if ui.mode != modeRecovery || !v.plan() {
			return
		}
		live = true
		prompt = batchPrompt(b, action)
	default:
		return
	}
	if prompt != "" && notify(actionTitle+"?", prompt, 0x24|0x100) != 6 {
		return
	}
	ctx := context.Background()
	if !live {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		ui.cancelSalvage = cancel
	}
	v.working = true
	if action == "Check" {
		beginLiveCheck()
	}
	begin(actionTitle + ".")
	if action == "Check" {
		layout()
	}
	go func() {
		r := &workflowResult{action: action}
		switch action {
		case "Check":
			ix := loadScanIndex(settings, root, out, earlier, full)
			if settings == "" {
				ix.remember(audit)
			}
			r.scan, r.err = runLiveCheck(ctx, root, ix)
			if r.err == nil {
				r.matches, r.err = scanDesktop(ctx, r.scan, out, earlier, auto, gpt, progress(), ix)
				if r.err == nil {
					r.startup = startupAfterScan(ctx, r.scan, out, r.matches)
					r.historyMessage = historyNotice(r.scan.Root, out)
					r.err = ctx.Err()
				}
			}
		case "Back up chats":
			r.snapshot, r.err = saveAllChats(ctx, root, out, progress())
		case updateAction:
			current := *audit
			if r.err = current.checkExport(ctx, gpt, progress(), current.exportIndex()); r.err == nil {
				r.receipt, r.err = updateBackup(ctx, &current, out, true, progress())
			}
			if r.err == nil && managedBackup(out, s.Root, r.receipt.Folder) {
				existing.Plan = &current
				r.scan, r.matches, r.err = afterBackup(ctx, settings, out, existing, r.receipt)
			}
		case repairCopiesAction:
			r.batch, r.err = prepareCopies(ctx, s, out, progress(), picks, existing, planned)
			r.matches = existing
		default:
			r.err = b.act(action, true, progress())
			r.batch = b
		}
		emit(event{kind: "workflow", workflow: r})
	}()
}
func finishWorkflow(r *workflowResult) {
	if r.action == startupWatch {
		observeConfig(r)
		return
	}
	v := &ui.easy
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	v.working = false
	v.live = nil
	ui.busy = false
	if r.action == inspectUndoAction {
		refresh()
		layout()
		finishUndoReview(r.undoInfo, r.err)
		return
	}
	msg := ""
	var priorScan ScanResult
	if r.err == nil && (r.action == "Check" || r.action == scanBackupAction || r.action == rescanAction) {
		if r.rescanName != "" {
			priorScan = v.displayScan()
		} else {
			v.rescanned = rescanReceipt{}
		}
	}
	switch r.action {
	case scanBackupAction:
		msg = v.finishBackupCheck(r)
	case checkCopyAction:
		v.focusAfter = r.row % resultsPageSize
		if r.err == nil {
			msg = "Repaired file verified. Its bytes match the saved result."
		} else if r.row >= 0 && r.row < len(v.copies.Files) {
			item := &v.copies.Files[r.row]
			item.State = "Review"
			item.Note = "The saved file changed or is unavailable. Repair the original again."
		}
	case copyAction:
		if len(r.copies.Files) > 0 {
			v.copies = r.copies
			showCopies()
			msg = fmt.Sprintf("%d of %d originals verified. Sources unchanged. Saved in %s", r.copies.savedCount(), len(r.copies.Files), r.copies.Folder)
			if ui.prefs.OpenPrepared {
				showEasyFolder(r.copies.Folder)
			}
		}
	case reviewCopyAction:
		if r.err == nil {
			v.batch = r.batch
			v.viewCopies = false
			if ui.mode != modeRecovery {
				switchMode(modeRecovery)
			}
			for j, x := range v.batch.Items {
				if x.Name == r.rescanName {
					v.page = j / resultsPageSize
					v.focusAfter = j % resultsPageSize
				}
			}
			msg = "Review the proposed copy. Tick it only if you want to restore it to Codex."
		}
	case findCopyAction:
		if r.err == nil {
			msg = resultMessage(r.match)
			if r.match.Usable {
				if notify("Backup found", msg+"\n\nShow the file in Explorer?", 0x24) == 6 {
					_ = revealCheckedFile(r.match.path())
				}
			} else {
				notify("Backup check", msg, 0x40)
			}
		}
	case rescanAction:
		v.focusAfter = r.row
		if r.err == nil {
			v.matches = r.matches
			v.scan, v.last = r.scan, r.scan
			if i, ok := findRow(v.scan, r.rescanName); !ok || !canPick(v.scan.Findings[i]) || !v.picks.selected(v.scan.Findings[i]) {
				delete(v.picks, r.rescanName)
			}
			if !hasIssues(v.scan) && r.approval != approveAction {
				v.onlyProblems = false
			}
			if v.matches.Plan != nil {
				back := v.matches.Plan.Backup
				if i, ok := findRow(back, r.rescanName); !ok || !v.backPicks.selected(back.Findings[i]) || !copyEligible(back.Findings[i]) {
					delete(v.backPicks, r.rescanName)
				}
				if !hasIssues(back) && r.approval != approveAction {
					v.backupOnly = false
				}
			}
			msg = v.matches.Plan.rescanSummary(r.rescanName)
			if warn := v.matches.Plan.IndexWarning; warn != "" {
				msg += "   " + warn
			}
		}
	case checkJSONAction:
		if r.err == nil {
			c := r.review.Chain
			msg = c.Verdict + ". JSON check finished. No files changed."
			detail := c.description() + "\n\nRead-only check. The original was left in place. No data was sent."
			if c.Verdict == chainPass {
				notify("JSON file check", detail, 0x40)
			} else if notify("JSON file check", detail+"\n\nPreview a diagnostic for Codex or ChatGPT? You can review it before sharing.", 0x124) == 6 {
				msg = openAnalysis(r.review, false, -1)
			}
		}
	case startupInspect:
		if r.err == nil {
			if approveConfigMove(r.startup, false) {
				return
			}
			msg = "Startup check complete. No file was moved."
		}
	case pasteAction, directActionName:
		ui.ask.message = r.assistant.status
		if r.assistant.reply != "" {
			ui.ask.answer = r.assistant.reply
			ui.ask.result = true
		}
		msg = ui.ask.message
		updateQuestion()
	case localAction, prepareAction, analysisAction, countsAction:
		v.focusAfter = r.row
		if r.err == nil {
			if r.action == analysisAction || r.action == countsAction {
				msg = openAnalysis(r.review, r.action == analysisAction, r.row)
			} else {
				msg = finishLocalCheck(r.review)
			}
		}
	case updateAction:
		msg = v.showUpdate(r)
	case compareAction:
		if r.err == nil {
			v.matches = r.matches
			if r.scan.Root != "" {
				v.scan = r.scan
				v.last = r.scan
				for _, f := range v.scan.Findings {
					if !canPick(f) {
						delete(v.picks, f.Relative)
					}
				}
			}
			v.focusAfter = r.row
			msg = v.matches.report()
		}
	case stageAction:
		v.focusAfter = r.row
		if r.err == nil {
			v.batch = r.batch
			msg = "Backup checked. Tick the file and choose Restore selected to put it back."
		}
	case "Check":
		if r.err == nil {
			v.solo = nil
			v.reviewQueue = false
			v.viewBackup = false
			v.viewCopies = false
			v.expanded = false
			v.backPicks = nil
			if p := r.matches.Plan; v.earlier == "" && p != nil && p.Backup.Root != "" {
				v.setEarlier(p.Backup.Root)
				v.autoSource = true
			}
			v.matches = r.matches
			v.picks = nil
			v.scan = r.scan
			v.last = r.scan
			v.batch = repairBatch{}
			v.page = 0
			v.onlyProblems = ui.prefs.OnlyIssues && hasIssues(v.scan)
			msg = v.scanSummary()
			if extra := v.matches.Plan.exportSummary(); extra != "" {
				msg = extra + "   " + msg
			}
			if len(r.scan.Warnings) > 0 {
				msg = fmt.Sprintf("Partial check. %d access warnings. First warning   %s", len(r.scan.Warnings), r.scan.Warnings[0])
			}
		}
	case repairCopiesAction, "Prepare", "Reopen", startupApply, startupRestore:
		v.viewCopies = false
		if r.err == nil || r.batch.heldCount() > 0 || r.action == startupRestore && len(r.batch.Items) > 0 {
			if r.action == "Reopen" {
				setText(ui.controls[idOut], r.batch.Out)
			}
			if r.batch.heldCount() > 0 || r.action == startupRestore {
				v.scan = ScanResult{}
				clearChats()
				ui.deepRoot, ui.deepRelative = "", ""
				clearScan()
			}
			v.picks = nil
			v.batch = r.batch
			v.matches = r.matches
			v.page = 0
			if ui.prefs.Manual {
				for i := range v.batch.Items {
					v.batch.Items[i].Selected = false
				}
			}
			msg = fmt.Sprintf("%d originals in Safety. Open Restore to review copies or return the originals.", v.batch.heldCount())
			if r.action == repairCopiesAction {
				v.expanded = false
				v.rescanned = rescanReceipt{}
				switchMode(modeRecovery)
				msg = fmt.Sprintf("%d ready. Your Codex files are unchanged. Copies saved in %s", v.batch.count(readyState), v.batch.Folder)
			}
			if r.action == startupRestore {
				switchMode(modeRecovery)
				if r.batch.count(installedState) == 1 {
					msg = "config.toml restored and verified. Both safety copies are retained. Check your settings before resuming work."
				}
			}
			if waitingConfig(v.batch) {
				watchConfig()
				switchMode(modeRecovery)
				msg = "Invalid settings saved. Reopen the app for new settings, choose Use backup if available, or Return originals to undo."
			}
			if ui.prefs.OpenPrepared && v.batch.Folder != "" {
				showEasyFolder(v.batch.Folder)
			}
		}
	case "Back up chats":
		if r.err == nil {
			v.backup = r.snapshot.Folder
			msg = fmt.Sprintf("Saved %d files (%s). Skipped %d.", len(r.snapshot.Files), fmtSpace(r.snapshot.Bytes), len(r.snapshot.Skipped))
			if notify("Backup saved", msg+"\n\n"+v.backup+"\n\nOpen the backup folder now?", 0x24) == 6 {
				showEasyFolder(v.backup)
			}
		}
	case batchRestore, batchUndo, batchClean, batchReturn:
		v.batch = r.batch
		v.page = 0
		if r.action != batchClean {
			v.scan = ScanResult{}
			clearChats()
			ui.deepRoot = ""
			ui.deepRelative = ""
			clearScan()
		}
		switch r.action {
		case batchRestore:
			msg = "Restored and checked. The untouched originals are saved. Use File > Undo last restore even after reopening."
		case batchUndo:
			msg = "Your original files are back in place. Check again before another recovery."
		case batchReturn:
			msg = "Originals returned. The safety copies are still on disk."
		case batchClean:
			msg = "Cleanup complete. The original files and recovery reports are still available."
		}
	}
	if r.err == nil && (r.action == rescanAction || r.action == scanBackupAction) && r.rescanName != "" {
		v.rescanned = rescanMessage(priorScan, v.displayScan(), r.rescanName, time.Now())
		msg = v.rescanned.line + "    /    " + msg
		if r.approval != "" {
			s := v.displayScan()
			v.rescanned = rescanReceipt{}
			msg = "The file changed during review. Check the new result."
			if i, ok := findRow(s, r.rescanName); ok {
				f := s.Findings[i]
				if f.approvedBackup() && r.approval == approveAction {
					// Leave the reviewed row out, even when it was the last issue.
					if !v.reviewQueue && (v.backupView() && !v.backupOnly || !v.backupView() && !v.onlyProblems) {
						v.reviewQueue = true
					}
					msg = "Cleared for backup. "
					if v.separateBackup() {
						msg += "Use this folder as Backup source to include this copy."
					} else if entry, ok := v.matches.Plan.entry(f.Relative); ok {
						if entry.writesLive() {
							msg += "Ready for the next backup."
						} else {
							msg += entry.Decision + ". " + entry.Why
						}
					}
					msg += " Show all to reopen."
				} else if r.approval == revokeAction && !f.approvedBackup() {
					msg = "Approval removed. Original scan result restored. Saved files were left in place."
				}
				// A filter can hide the last reviewed file. If visible, keep it focused.
				pos := 0
				for j, x := range s.Findings {
					if !v.inReviewView(x) {
						continue
					}
					if j == i {
						v.page = pos / resultsPageSize
						v.focusAfter = pos % resultsPageSize
						break
					}
					pos++
				}
			}
		}
	}
	if r.err != nil {
		msg = r.err.Error()
		if r.action == copyAction && r.copies.Folder != "" {
			msg += "\n\nCheck any saved originals in\n" + r.copies.Folder
		}
		if (r.action == "Prepare" || r.action == repairCopiesAction) && r.batch.Folder != "" {
			msg += "\n\nAny copies already saved remain in\n" + r.batch.Folder
		}
		if r.action == updateAction {
			msg += "\n\nCheck both folders again. Completed backup writes and previous versions have been kept."
			if r.receipt.Report != "" {
				msg += "\nReport\n" + r.receipt.Report
			}
			notify("Backup stopped", msg, 0x30)
		} else if errors.Is(r.err, context.Canceled) {
			msg = "Canceled. The source folder was left unchanged. " + strings.TrimPrefix(msg, "context canceled")
		} else {
			title := "Could not finish " + strings.ToLower(r.action)
			if r.approval != "" {
				title = "Review could not be refreshed"
			}
			notify(title, msg, 0x30)
		}
	}
	if simpleMode() {
		renderEasy()
	} else {
		detail()
		refresh()
	}
	layout()
	status(strings.ReplaceAll(msg, "\n", " "))
	// Scanning and rescanning must never invite a file move. The separate
	// startup assistant remains available from File for explicit requests.
	if (r.action == "Check" || r.action == rescanAction) && r.err == nil && r.startup.MayMove {
		status("A backup for config.toml is available. Review it in Repair copies. No files moved.")
	}
	if r.historyMessage != "" {
		status(r.historyMessage)
	}
	if r.err != nil && (r.action == batchRestore || r.action == batchUndo || r.action == startupRestore) {
		if hint := historyNotice(r.batch.Root, r.batch.Out); hint != "" {
			status(hint)
		}
	}
}
