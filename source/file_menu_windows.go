//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

const (
	mSave = 401 + iota
	mTranscript
	mChats
	mChecks
	mRepairs
	mFull
	mProperties
	mOpenExport
	mUpdateReport
	mStopExport
	mGPT
	mCheckJSON
	mReopen
	mLastRestore
	mStartup
	mManual
	mPageHelp
	mAbout
	mFullScan
	mOpenIndex
	mShowChatSample
	mPickCopy
	mRecentCopies
	mCopiesHome
	mOpenBackup
	mExtractText
	mExit
	mRepairCopy
	mCompareCopy
	mReviewChoice
	mShowCopy
	mRowProperties
	mLocation
	mCopy
	mDeep
	mReadyFolder
	mCheckLocal
	mPrepareReview
	mVerifyTranscript
	mAskGPT
	mAskCounts
	mRescan
	mExplain
	mOnlyOriginal
	mMarkOK
	mShowRollout
)

func menuAdd(menu uintptr, id int, caption string) {
	flags := uintptr(0)
	if id == 0 {
		flags = 0x800
	}
	user32.NewProc("AppendMenuW").Call(menu, flags, uintptr(id), ptr(u16(caption)))
}
func menuEnabled(h uintptr, id int, enabled bool) {
	flags := uintptr(0)
	if !enabled {
		flags = 1
	}
	user32.NewProc("EnableMenuItem").Call(h, uintptr(id), flags)
}
func popup() uintptr { h, _, _ := user32.NewProc("CreatePopupMenu").Call(); return h }
func createFileMenu() {
	main, _, _ := user32.NewProc("CreateMenu").Call()
	ui.menu = popup()
	ui.exportMenu = popup()
	appendMenu := user32.NewProc("AppendMenuW")
	menuAdd(ui.menu, mOpenBackup, "Open &backup folder...")
	menuAdd(ui.menu, mPickCopy, "Choose individual files to &repair...")
	menuAdd(ui.menu, mExtractText, "Extract readable text...")
	menuAdd(ui.menu, mCopiesHome, "Open copies folder")
	menuAdd(ui.menu, mRecentCopies, "View last copy results")
	menuAdd(ui.menu, 0, "")
	menuAdd(ui.menu, mSave, "&Save report\tCtrl+S")
	menuAdd(ui.exportMenu, mTranscript, "Selected chat transcript…")
	menuAdd(ui.exportMenu, mChats, "All chats in one CSV…")
	menuAdd(ui.exportMenu, 0, "")
	menuAdd(ui.exportMenu, mChecks, "File checks as CSV…")
	menuAdd(ui.exportMenu, mRepairs, "Repairs and recovery as CSV…")
	menuAdd(ui.exportMenu, 0, "")
	menuAdd(ui.exportMenu, mFull, "Full export…")
	appendMenu.Call(ui.menu, 16, ui.exportMenu, ptr(u16("&Export")))
	menuAdd(ui.menu, mFullScan, "Full rescan")
	menuAdd(ui.menu, mOpenIndex, "Open scan index folder")
	menuAdd(ui.menu, mShowChatSample, "Show last ChatGPT sample")
	menuAdd(ui.menu, mCheckJSON, "Check JSON file…")
	menuAdd(ui.menu, mGPT, "Open ChatGPT export…")
	menuAdd(ui.menu, mLastRestore, "Undo last restore…")
	menuAdd(ui.menu, mReopen, "Reopen safety folder…")
	menuAdd(ui.menu, mStartup, "Fix Codex startup…")
	menuAdd(ui.menu, mOpenExport, "Open last export")
	menuAdd(ui.menu, mUpdateReport, "Open last backup report")
	menuAdd(ui.menu, mStopExport, "Cancel export\tEsc")
	menuAdd(ui.menu, 0, "")
	menuAdd(ui.menu, mProperties, "&Properties…")
	menuAdd(ui.menu, 0, "")
	menuAdd(ui.menu, mExit, "E&xit")
	appendMenu.Call(main, 16, ui.menu, ptr(u16("&File")))
	help := popup()
	menuAdd(help, mManual, "&User manual\tF1")
	menuAdd(help, mPageHelp, "Help for the current &tab")
	menuAdd(help, 0, "")
	about := "&About"
	if _, link := ui.support.destination(); link != "" {
		about += " and support"
	}
	menuAdd(help, mAbout, about)
	appendMenu.Call(main, 16, help, ptr(u16("&Help")))
	darkMenus(main)
	user32.NewProc("SetMenu").Call(ui.hwnd, main)
}
func requestFor(mode string) exportRequest {
	v := &ui.easy
	a := exportRequest{GPT: ui.gpt, Mode: mode, Root: textOf(ui.controls[idRoot]), Out: textOf(ui.controls[idOut]), Scan: v.scan}
	if v.separateBackup() && (mode == "" || mode == checkCSV || mode == saveReportMode) {
		a.Scan = v.solo.Scan
		a.BackupReport = true
		return a
	}
	if a.Scan.Root == "" {
		a.Scan = v.last
	}
	if v.hasBatch() {
		a.Batch = v.batch.clone()
	}
	for _, k := range []int{modeDeep, modeProject} {
		if r, ok := ui.salvageResults[k]; ok && r.Folder != "" {
			if k == modeDeep && !within(r.Source, a.Root) && !(a.Batch.Safety != "" && within(r.Source, a.Batch.Safety)) {
				continue
			}
			if k == modeProject && rootKey(r.Source) != rootKey(textOf(ui.controls[idProjectRoot])) {
				continue
			}
			a.Additional = append(a.Additional, r)
		}
	}
	return a
}
func updateFileMenu() {
	a := requestFor("")
	free := !ui.busy
	h := chatSelected()
	menuEnabled(ui.menu, mSave, free && (len(a.Additional) > 0 || a.Scan.Root != "" || len(a.Batch.Items) > 0))
	menuEnabled(ui.menu, mOpenBackup, free && !ui.easy.hasBatch())
	menuEnabled(ui.menu, mPickCopy, free)
	menuEnabled(ui.menu, mExtractText, free)
	menuEnabled(ui.menu, mCopiesHome, free)
	menuEnabled(ui.menu, mRecentCopies, free && len(ui.easy.copies.Files) > 0)
	menuEnabled(ui.menu, mGPT, free)
	menuEnabled(ui.menu, mCheckJSON, free)
	menuEnabled(ui.menu, mFullScan, free)
	menuEnabled(ui.menu, mShowChatSample, free && ui.lastChatSample != "")
	menuEnabled(ui.menu, mOpenIndex, free && ui.easy.indexFile() != "")
	menuEnabled(ui.menu, mReopen, free)
	menuEnabled(ui.menu, mLastRestore, free)
	menuEnabled(ui.menu, mStartup, free)
	menuEnabled(ui.menu, mOpenExport, free && ui.savedReport != "")
	menuEnabled(ui.menu, mUpdateReport, free && ui.easy.updateReport != "")
	menuEnabled(ui.menu, mStopExport, ui.exporting)
	menuEnabled(ui.menu, mProperties, free && ui.mode != modeSettings)
	label := "Selected chat transcript…"
	if ui.gptView {
		label = "Open saved ChatGPT transcript"
	}
	user32.NewProc("ModifyMenuW").Call(ui.exportMenu, mTranscript, 0, mTranscript, ptr(u16(label)))
	menuEnabled(ui.exportMenu, mTranscript, free && h != nil && h.Messages > 0 && h.SHA256 != "")
	menuEnabled(ui.exportMenu, mChats, free)
	menuEnabled(ui.exportMenu, mFull, free)
	menuEnabled(ui.exportMenu, mChecks, free && a.Scan.Root != "")
	menuEnabled(ui.exportMenu, mRepairs, free && len(a.Batch.Items) > 0)
}
func runFileAction(id int) bool {
	if id < mSave || id > mExit {
		return false
	}
	if id == mStopExport && ui.exporting && ui.cancelSalvage != nil {
		ui.cancelSalvage()
		status("Stopping export…")
		return true
	}
	if id == mExit {
		postMessage.Call(ui.hwnd, wmClose, 0, 0)
		return true
	}
	if ui.busy {
		return true
	}
	switch id {
	case mManual, mPageHelp, mAbout:
		target := ui.mode
		if target == modeHelp {
			target = ui.helpBack
		}
		switchMode(modeHelp)
		ui.helpQuery = ""
		ui.helpTopic = 0
		if id == mPageHelp {
			for i, t := range guideTopics {
				if t.target == target {
					ui.helpTopic = i
					break
				}
			}
		}
		if id == mAbout {
			ui.helpTopic = aboutTopic
		}
		showTopic()
		setFocus.Call(ui.controls[idHelpFirst+ui.helpTopic])
	case mOpenBackup:
		pickManualFolder()
	case mFullScan:
		switchMode(modeChecks)
		if ui.easy.separateBackup() {
			checkBackupFolder(ui.easy.earlier, true, "", 0)
		} else {
			startScanWorkflow("Check", true)
		}
	case mShowChatSample:
		if ui.lastChatSample != "" {
			if err := revealCheckedFile(ui.lastChatSample); err != nil {
				status("The last sample is no longer available.")
			}
		}
	case mOpenIndex:
		if p := ui.easy.indexFile(); p != "" {
			showEasyFolder(filepath.Dir(p))
		}
	case mExtractText:
		command(idModeDeep, 0)
	case mPickCopy:
		repairPicked()
	case mCopiesHome:
		openCopiesHome()
	case mRecentCopies:
		showCopies()
	case mCheckJSON:
		pickJSONFile()
	case mGPT:
		switchMode(modeChats)
		chooseGPT()
	case mStartup:
		startConfigCheck()
	case mLastRestore:
		startUndoReview()
	case mReopen:
		folder := browse("Choose a CodexRecovery-Repairs folder that you created")
		if folder == "" {
			return true
		}
		if !strings.HasPrefix(filepath.Base(folder), "CodexRecovery-Repairs-") {
			if ui.easy.hasBatch() {
				notify("Recovery already open", "Use Add backup folder or Change backup in Recovery to compare a manual copy with this plan.", 0x40)
			} else if notify("Open as a backup?", "This isn't an app-created recovery folder. Check it as a read-only backup instead?\n\n"+folder, 0x24) == 6 {
				openPickedBackup(folder)
			}
			return true
		}
		root := textOf(ui.controls[idRoot])
		if notify("Reopen this safety folder?", "Use only folders you created. This will recheck paired copies and prepare a new plan for missing files. It closes any prior plan. No file will be installed.\n\n"+folder+"\n\nCodex folder\n"+root, 0x124) != 6 {
			return true
		}
		switchMode(modeRecovery)
		earlier := ui.easy.earlier
		begin("Verifying safety copies…")
		go func() {
			b, e := resumeSafety(context.Background(), root, folder, progress())
			result := &workflowResult{action: "Reopen", batch: b, err: e}
			if b.heldCount() > 0 {
				result.matches, _ = bestBackups(context.Background(), b.Root, b.Out, earlier, ScanResult{}, b, progress())
			}
			emit(event{kind: "workflow", workflow: result})
		}()
	case mProperties:
		switchMode(modeSettings)
	case mOpenExport:
		if ui.savedReport != "" {
			showEasyFolder(ui.savedReport)
		}
	case mUpdateReport:
		if ui.easy.updateReport != "" {
			if err := revealCheckedFile(ui.easy.updateReport); err != nil {
				notify("Report unavailable", err.Error(), 0x30)
			}
		}
	case mTranscript:
		if h := chatSelected(); h != nil && h.Messages > 0 {
			switchMode(modeChats)
			chatCommand(idSalvageStart, 0)
		}
	case mSave, mChats, mChecks, mRepairs, mFull:
		mode := map[int]string{mSave: saveReportMode, mChats: allChatMode, mChecks: checkCSV, mRepairs: repairCSV, mFull: fullMode}[id]
		a := requestFor(mode)
		if id == mSave && a.Scan.Root == "" && len(a.Batch.Items) == 0 && len(a.Additional) == 0 {
			status("Complete a check or export before saving a report.")
			return true
		}
		prompt := map[int]string{
			mSave:    "Save the completed check, repair and other available results as a JSON report?",
			mChats:   "Export every readable local chat message and its metadata to All-chats.csv? This includes archived sessions and ignores search filters.",
			mChecks:  "Export every row from your last completed file check to CSV, including hidden rows?",
			mRepairs: "Export all proposed repairs and recovery outcomes to CSV?",
			mFull:    "Export every local chat to All-chats.csv, including archived sessions and chats outside the search? Completed checks, repairs and project or salvage reports are included separately when available.",
		}[id]
		if id == mFull || id == mChats {
			if a.GPT != nil {
				prompt += "\n\nIncludes your last opened ChatGPT export as well as Codex."
			}
			prompt += "\n\nThe CSV contains private messages, dates and paths. It is a reading copy, not a raw session backup.\n\nSource\n" + a.Root
		}
		if notify("Save a separate copy?", prompt+"\n\nSave in\n"+a.Out, 0x24|0x100) != 6 {
			return true
		}
		ctx, cancel := context.WithCancel(context.Background())
		ui.cancelSalvage = cancel
		ui.exporting = true
		begin("Exporting to a new folder. Press Esc to cancel.")
		go func() {
			rec, e := exportResults(ctx, a, progress())
			emit(event{exported: &rec, kind: mode, err: e})
		}()
	}
	return true
}
func finishExport(e event) {
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	ui.exporting = false
	ui.busy = false
	refresh()
	if e.err != nil {
		if errors.Is(e.err, context.Canceled) {
			status("Export canceled. No completed export was published.")
			return
		}
		status("Export stopped.")
		notify("Export stopped", e.err.Error(), 0x30)
		return
	}
	r := e.exported
	ui.savedReport = r.Folder
	message := fmt.Sprintf("Saved %d report files.", len(r.SHA256))
	if e.kind == allChatMode || e.kind == fullMode {
		message = fmt.Sprintf("Saved %d messages from %d local sessions. %d gaps and %d skipped files.", r.Messages, r.Sessions, r.Gaps, r.Skipped)
	}
	if len(r.Notes) > 0 {
		message += " See Export-summary.json for notes."
	}
	status(message)
	if notify("Export saved", message+"\n\n"+r.Folder+"\n\nOpen the folder?", 0x24) == 6 {
		showEasyFolder(r.Folder)
	}
}

type rowInfo struct {
	digest                                string
	title, path, summary, rel, root, copy string
	chat, deep                            bool
}

func selectedInfo(id int) (rowInfo, bool) {
	var a rowInfo
	if ui.busy {
		return a, false
	}
	switch id {
	case idEasyList:
		if !simpleMode() {
			return a, false
		}
		v := &ui.easy
		n, _, _ := sendMessage.Call(ui.controls[id], lvmGetNext, ^uintptr(0), 2)
		row := int(int32(n))
		pos := v.page*resultsPageSize + row
		if row < 0 || pos >= len(v.order) {
			return a, false
		}
		i := v.order[pos]
		if v.copyView() {
			if i >= len(v.copies.Files) {
				return a, false
			}
			r := v.copies.Files[i]
			a.root, a.rel, a.digest = r.Input.Root, r.Input.Relative, r.OldHash
			a.path = r.Input.path()
			a.copy = v.copies.preserved(r)
			a.title = filepath.Base(a.rel)
			a.summary = copyDetails(r) + "\n\nOriginal SHA-256\n" + r.OldHash + "\nRepaired SHA-256\n" + r.NewHash
			a.deep = classify(a.rel) == "ROLLOUT" || classify(a.rel) == "JSONL"
			return a, within(a.path, a.root)
		}
		if v.plan() {
			if i >= len(v.batch.Items) {
				return a, false
			}
			r := v.batch.Items[i]
			a.root, a.rel = v.batch.Root, r.Name
			a.digest = r.OldHash
			if r.Held {
				a.root = v.batch.Safety
				if v.batch.Startup {
					a.root = filepath.Join(v.batch.Folder, "Originals")
				}
			}
			a.summary = fmt.Sprintf("Status    %s\nType    %s\nOriginal size    %s\nProposed size    %s\nRecords omitted    %d\n\n%s\n\nOriginal SHA-256\n%s\nReplacement SHA-256\n%s", r.State, r.Kind, fmtSpace(r.OldSize), fmtSpace(r.NewSize), r.Lost, r.Note, r.OldHash, r.NewHash)
			if r.DecodedSHA256 != "" {
				a.summary += "\n\nVerified decoded SHA-256\n" + r.DecodedSHA256
			}
			if r.Earlier != nil {
				a.summary += "\n\nChosen backup\n" + r.Earlier.description() + "\nSHA-256\n" + r.Earlier.SHA256
			} else if m := v.matches.lookup(r.Name, r.OldHash); r.Held && m.Summary != "" {
				a.summary += "\n\n" + m.description()
			}
			if r.OriginalSaved {
				a.copy = v.batch.original(r)
				a.summary += "\n\nOriginal saved in\n" + a.copy
			}
		} else {
			s := v.displayScan()
			if i >= len(s.Findings) {
				return a, false
			}
			f := s.Findings[i]
			a.root, a.rel = s.Root, f.Relative
			a.digest = f.SHA256
			a.summary = findingProperties(f)
			if f.approvedBackup() {
				a.summary += "\n\n" + f.approvalNote()
			}
			if f.IndexMark != nil {
				a.summary += "\n\n" + f.indexInfo()
				if id := f.IndexMark.Stamp.ID; id != "" {
					a.summary += "\nFile ID    " + id
				}
			}
			if c, ok := v.matches.Checks[f.Relative]; ok && !v.backupView() && c.Hash == f.SHA256 {
				a.summary += "\n\nOffline verification\n" + c.description()
			} else if f.JSON != nil {
				a.summary += "\n\n" + f.JSON.summary()
			}
			if entry, ok := v.matches.Plan.entry(f.Relative); ok {
				a.summary += "\n\n" + entry.Decision + "\n" + entry.Why
				other, label := entry.Backup, "Backup"
				if v.backupView() {
					other, label = entry.Live, "Current"
				}
				if other.Relative != "" {
					a.summary += "\n" + label + "    " + fileLabel(other) + "    " + other.indexInfo()
				}
			}
			if m := v.matches.lookup(f.Relative, f.SHA256); m.Summary != "" {
				a.summary += "\n\n" + m.description()
			}
		}
	case idChatList:
		h := chatSelected()
		if ui.mode != modeChats || h == nil {
			return a, false
		}
		a.root, a.rel = ui.chats.data.Root, h.Relative
		a.chat = true
		a.digest = h.SHA256
		a.title = h.Title
		a.summary = fmt.Sprintf("Location    %s\nSession ID    %s\nModified (UTC)    %s\nProject    %s\n\nMessages    %d\nMatching messages    %d\nUnreadable records    %d\nPaired copies hidden    %d\n\nSource SHA-256\n%s", h.Source, h.ID, h.Modified, h.Project, h.Messages, h.Matches, h.Gaps, h.Mirrors, h.SHA256)
		if !ui.gptView && h.Health != "" {
			a.summary = "File check    " + h.Health + "\n" + h.Evidence + "\n\n" + a.summary
		}
		if h.Issue != "" {
			a.summary += "\n\n" + h.Issue
		}
	case idList:
		if ui.mode != modeSessions && ui.mode != modeDeep {
			return a, false
		}
		f, _ := selected()
		if f == nil || !rootMatches() {
			return a, false
		}
		a.root, a.rel = ui.scan.Root, f.Relative
		a.digest = f.SHA256
		a.summary = findingProperties(*f)
	default:
		return a, false
	}
	if (checkKind(a.rel) == "" && !(a.chat && ui.gptView && ui.gpt != nil && ui.gpt.Chats.Root == a.root && filepath.Ext(a.rel) == ".txt")) || a.root == "" {
		return a, false
	}
	a.path = filepath.Join(a.root, a.rel)
	if a.title == "" {
		a.title = filepath.Base(a.rel)
	}
	a.deep = classify(a.rel) == "ROLLOUT" || classify(a.rel) == "JSONL"
	return a, within(a.path, a.root)
}
func findingProperties(f Finding) string {
	date := "Unavailable"
	if !f.Modified.IsZero() {
		date = f.Modified.Local().Format("2006-01-02 15:04:05")
	}
	if f.JSON != nil {
		return fmt.Sprintf("Status    %s\nType    %s\nModified    %s\nBytes    %d\nEncoding    %s\n\n%s\n\nSource SHA-256\n%s", fileLabel(f), f.Kind, date, f.Size, f.Encoding, f.Detail, f.SHA256)
	}
	return fmt.Sprintf("Status    %s\nType    %s\nModified    %s\nBytes    %d\nEncoding    %s\nReadable records    %d\nInvalid records    %d\n\n%s\n\nSource SHA-256\n%s", fileLabel(f), f.Kind, date, f.Size, f.Encoding, f.Valid, f.Invalid, f.Detail, f.SHA256)
}
func revealCheckedFile(p string) error {
	if _, e := safeExisting(p, false); e != nil {
		return e
	}
	return revealFile(p)
}
func showRowMenu(id int, x, y int32, keyboard bool) bool {
	if ui.busy || (id != idChatList && id != idList && id != idEasyList) {
		return false
	}
	hw := ui.controls[id]
	if !keyboard {
		pt := point{x, y}
		user32.NewProc("ScreenToClient").Call(hw, uintptr(unsafe.Pointer(&pt)))
		hit := struct {
			pt               point
			flags            uint32
			item, sub, group int32
		}{pt: pt}
		found, _, _ := sendMessage.Call(hw, lvmFirst+57, 0, uintptr(unsafe.Pointer(&hit)))
		if int32(found) < 0 {
			return true
		}
		item := lvitem{State: 3, StateMask: 3}
		sendMessage.Call(hw, lvmSetItemState, found, uintptr(unsafe.Pointer(&item)))
	} else {
		var box rect
		user32.NewProc("GetWindowRect").Call(hw, uintptr(unsafe.Pointer(&box)))
		x, y = box.Left+int32(scale(50)), box.Top+int32(scale(46))
	}
	a, ok := selectedInfo(id)
	if !ok {
		return true
	}
	menu := popup()
	defer user32.NewProc("DestroyMenu").Call(menu)
	localChat := a.chat && !ui.gptView && classify(a.rel) == "ROLLOUT"
	if localChat {
		menuAdd(menu, mShowRollout, "Show rollout in Explorer")
		menuAdd(menu, mCopy, "Copy rollout path")
		menuAdd(menu, mCheckLocal, "Verify rollout offline")
		menuAdd(menu, 0, "")
	}
	allowRepair := true
	if id == idEasyList {
		if f, yes := ui.easy.selectedFinding(); yes {
			menuAdd(menu, mExplain, "Explain result…")
			if label := approvalButton(f, a); label != "" {
				menuAdd(menu, mMarkOK, label)
			} else if ui.mode == modeChecks && blockedReviewReason(f) != "" {
				menuAdd(menu, mMarkOK, "Clear review (blocked)")
				menuEnabled(menu, mMarkOK, false)
			}
			if canSaveOriginal(f) {
				menuAdd(menu, mOnlyOriginal, "Save original only…")
			}
			allowRepair = copyEligible(f) && f.Size > 0
		}
	}
	if (copyInput{a.root, a.rel, a.digest}).supported() {
		v := &ui.easy
		if id == idEasyList && v.copyView() {
			if i := v.rowIndex(); i >= 0 && v.copies.Files[i].State == readyState {
				menuAdd(menu, mShowCopy, "Show repaired file")
			}
		}
		if allowRepair && checkKind(a.rel) != "SQLite" {
			menuAdd(menu, mRepairCopy, copyAction)
		}
		if a.deep {
			menuAdd(menu, mDeep, "Extract readable text...")
		}
		if repairAllowed(a.rel) {
			menuAdd(menu, mCompareCopy, findCopyAction+"...")
		}
		if id == idEasyList {
			if choice, ok := v.choice(); ok {
				caption := "Review repaired copy in Restore"
				if choice.Backup.Usable {
					caption = "Review backup in Restore"
				}
				menuAdd(menu, mReviewChoice, caption)
			}
		}
		menuAdd(menu, 0, "")
	}
	menuAdd(menu, mRowProperties, "Properties")
	if !localChat {
		menuAdd(menu, mLocation, "Open file location")
		menuAdd(menu, mCopy, "Copy path")
	}
	if canRescanRow(id, a) {
		menuAdd(menu, mRescan, "Rescan file")
	}
	if supportsQuestion(a.rel) {
		menuAdd(menu, 0, "")
		if !localChat && checkKind(a.rel) != "" {
			menuAdd(menu, mCheckLocal, "Verify offline")
		}
		menuAdd(menu, mAskCounts, "Ask with counts only…")
		menuAdd(menu, mAskGPT, "Ask with a masked sample…")
		if checkKind(a.rel) != "" {
			menuAdd(menu, mPrepareReview, "Prepare for ChatGPT…")
		}
	}
	if a.copy != "" {
		menuAdd(menu, mReadyFolder, "Show preserved original")
	}
	if a.chat || a.deep {
		menuAdd(menu, 0, "")
	}
	if a.chat {
		if ui.gptView {
			menuAdd(menu, mVerifyTranscript, "Check saved transcript")
		}
		caption := "Save transcript…"
		if ui.gptView {
			caption = "Open saved transcript"
		}
		menuAdd(menu, mTranscript, caption)
		menuEnabled(menu, mTranscript, chatSelected().Messages > 0 && chatSelected().SHA256 != "")
	}

	chosen, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, 0x100|2, uintptr(x), uintptr(y), 0, ui.hwnd, 0)
	var err error
	switch int(chosen) {
	case mExplain:
		openExplanation()
	case mMarkOK:
		startApproval(a)
	case mOnlyOriginal:
		startSaveOriginal(a)
	case mRepairCopy:
		repairRow(a, id)
	case mShowCopy:
		openCopy()
	case mReviewChoice:
		reviewSelectedCopy()
	case mCompareCopy:
		findHealthy(a)
	case mRescan:
		startRowRescan(a)
	case mVerifyTranscript:
		if hit := chatSelected(); ui.gptView && hit != nil {
			msg := "Needs review. The saved transcript is missing, incomplete or has changed since import."
			if sum, _, e := digestSalvagePath(context.Background(), a.path); e == nil && sum == hit.SHA256 && hit.Gaps == 0 {
				msg = "The transcript matches the saved import. There are no known gaps in its readable text."
			}
			notify("Local transcript check", msg, 0x40)
		}
	case mAskGPT:
		runReview(a, analysisAction)
	case mAskCounts:
		runReview(a, countsAction)
	case mCheckLocal, mPrepareReview:
		startLocalCheck(a, int(chosen) == mPrepareReview)
	case mRowProperties:
		notify("Properties", a.title+"\n\n"+a.summary+"\n\nFile\n"+a.path, 0x40)
	case mCopy:
		err = copyPath(a.path)
		if err == nil {
			status("Copied file path.")
		}
	case mShowRollout:
		showChatRollout()
	case mLocation:
		err = revealCheckedFile(a.path)
	case mReadyFolder:
		err = revealCheckedFile(a.copy)
	case mTranscript:
		runFileAction(mTranscript)
	case mDeep:
		ui.deepRoot, ui.deepRelative = a.root, a.rel
		if ui.mode == modeDeep {
			detail()
			refresh()
		} else {
			switchMode(modeDeep)
		}
	}
	if err != nil {
		notify("File unavailable", err.Error(), 0x30)
	}
	return true
}
func contextMenuFor(hw, loc uintptr) bool {
	for _, id := range []int{idEasyList, idChatList, idList} {
		if hw == ui.controls[id] {
			return showRowMenu(id, int32(int16(loc)), int32(int16(loc>>16)), uint32(loc) == 0xffffffff)
		}
	}
	return false
}
func pageKey(m msg) bool {
	if m.Message != 0x100 {
		return false
	}
	if m.WParam == 27 && ui.mode == modeExplain {
		return explanationCommand(idExplainBack, 0)
	}
	if m.WParam == 27 && ui.mode == modeAsk {
		if ui.busy {
			return questionCommand(idAskStop, 0)
		}
		return questionCommand(idAskBack, 0)
	}
	if m.WParam == 27 && ui.exporting {
		return runFileAction(mStopExport)
	}
	if ui.busy {
		return false
	}
	if m.WParam == 0x70 {
		runFileAction(mManual)
		return true
	}
	if ui.mode == modeHelp {
		switch m.WParam {
		case 27:
			switchMode(ui.helpBack)
			return true
		case 13:
			if m.Hwnd == ui.controls[idSearchHelp] || m.Hwnd == ui.labels["pageBody"] {
				findInGuide()
				return true
			}
		case 0x46:
			ctrl, _, _ := user32.NewProc("GetKeyState").Call(0x11)
			if ctrl&0x8000 != 0 {
				focusGuideSearch()
				return true
			}
		case 0x72:
			findInGuide()
			return true
		}
	}
	if m.WParam == 0x53 {
		ctrl, _, _ := user32.NewProc("GetKeyState").Call(0x11)
		if ctrl&0x8000 != 0 {
			if ui.mode == modeSettings {
				applySettings()
			} else {
				runFileAction(mSave)
			}
			return true
		}
	}
	if m.WParam == 27 && ui.mode == modeSettings {
		switchMode(ui.prevPage)
		return true
	}
	if m.WParam == 0x79 {
		shift, _, _ := user32.NewProc("GetKeyState").Call(0x10)
		if shift&0x8000 != 0 {
			return contextMenuFor(m.Hwnd, ^uintptr(0))
		}
	}
	return false
}
