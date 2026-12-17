//go:build windows

package main

import (
	"context"
	"fmt"
)

const scanBackupAction = "Check backup folder"

func (v *easyView) separateBackup() bool {
	return v.solo != nil && v.solo.Scan.Root != "" && v.viewBackup && !v.hasBatch()
}

func (v *easyView) indexFile() string {
	if v.separateBackup() {
		return v.solo.IndexFile
	}
	if v.matches.Plan != nil {
		return v.matches.Plan.IndexFile
	}
	return ""
}

func pickManualFolder() {
	if ui.busy || ui.easy.hasBatch() {
		return
	}
	p := browseBackup("Open a copied .codex folder or the folder containing it", ui.easy.earlier)
	if p == "" {
		return
	}
	openPickedBackup(p)
}

func openPickedBackup(p string) {
	dir, err := manualBackupPath(p)
	if err != nil {
		notify("Cannot open this backup", err.Error(), 0x30)
		return
	}
	checkBackupFolder(dir, false, "", 0)
}

// Only publish the new source once a complete check succeeds. Cancel, an
// unplugged drive or a refused path must leave the previous selection intact.
func checkBackupFolder(dir string, full bool, name string, row int) {
	checkBackupWithReview(dir, full, name, row, nil)
}
func checkBackupWithReview(dir string, full bool, name string, row int, decision *Finding) {
	v := &ui.easy
	if ui.busy || v.hasBatch() || dir == "" {
		return
	}
	active, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	if err := checkSeparation(active, "", dir); err != nil {
		notify("Choose a separate backup", err.Error()+"\n\nUse Check files for the current folder. Use Open backup folder for a separate copy.", 0x30)
		return
	}
	old, settings := v.solo, ui.settingsPath
	if name != "" && (!v.separateBackup() || old.Scan.Root != dir || checkKind(name) == "") {
		return
	}
	stopDiscovery()
	if ui.mode != modeChecks && name == "" {
		switchMode(modeChecks)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	v.working = true
	if name == "" {
		beginLiveCheck()
	}
	begin("Checking only this backup    " + dir)
	layout()
	go func() {
		r := &workflowResult{action: scanBackupAction, rescanName: name, row: row}
		if decision != nil {
			r.approval = decision.approvalCaption()
			if r.err = changeApproval(ctx, out, dir, active, *decision, !decision.approvedBackup()); r.err != nil {
				emit(event{kind: "workflow", workflow: r})
				return
			}
		}
		b := new(readOnlyBackup)
		ix := backupIndex(settings, active, out, dir, full || name != "")
		if name != "" {
			var f Finding
			b.Scan, f, r.err = refreshPath(ctx, ix, old.Scan, name)
			if r.err == nil && f.Relative != "" && f.Status != healthy {
				i, ok := findRow(b.Scan, name)
				if ok {
					one := ScanResult{Root: dir, Findings: b.Scan.Findings[i : i+1]}
					r.err = verifySuspects(ctx, one, &earlierResults{}, nil)
				}
			}
		} else {
			if old != nil && old.Scan.Root == dir && ix.path == "" && !full {
				ix.remember(old.indexRows())
			}
			b.Scan, r.err = runLiveCheck(ctx, dir, ix)
			if r.err == nil {
				r.err = verifySuspects(ctx, b.Scan, &earlierResults{}, progress())
			}
		}
		if r.err == nil {
			loadApprovals(out).apply(b.Scan)
			b.saveIndex(ctx, ix)
			r.err = ctx.Err()
			r.solo = b
		}
		emit(event{kind: "workflow", workflow: r})
	}()
}

func (v *easyView) finishBackupCheck(r *workflowResult) string {
	if r.err != nil || r.solo == nil {
		return ""
	}
	s := r.solo.Scan
	if r.rescanName == "" {
		v.setEarlier(s.Root)
		v.reviewQueue = false
		v.scan, v.last = ScanResult{}, ScanResult{}
		v.picks = nil
		v.backup, v.updateReport = "", ""
		v.page = 0
		v.onlyProblems = false
		v.backupOnly = ui.prefs.OnlyIssues && hasIssues(s)
		v.viewCopies, v.expanded = false, false
		v.ignoreAuto = false
	} else {
		v.focusAfter = r.row
		i, ok := findRow(s, r.rescanName)
		if !ok || !copyEligible(s.Findings[i]) || !v.backPicks.selected(s.Findings[i]) {
			delete(v.backPicks, r.rescanName)
		}
		if !hasIssues(s) && r.approval != approveAction {
			v.backupOnly = false
		}
	}
	v.solo = r.solo
	v.viewBackup = true
	if r.solo.Warning != "" {
		return r.solo.Warning
	}
	if len(s.Warnings) > 0 {
		return "Incomplete backup check. " + s.Warnings[0]
	}
	if r.rescanName != "" {
		return "Rechecked only the selected backup file. Other results are unchanged."
	}
	return fmt.Sprintf("Backup only    /    %d files checked    /    %s", len(s.Findings), s.Root)
}

func (v *easyView) backToFolders() {
	if !v.separateBackup() || ui.busy {
		return
	}
	v.solo = nil
	v.reviewQueue = false
	v.viewBackup, v.backupOnly = false, false
	v.backPicks = nil
	v.page = 0
	v.expanded = false
	renderEasy()
	layout()
	status("Your backup is still selected. Check files compares both folders.")
}
