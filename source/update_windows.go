//go:build windows

package main

import (
	"fmt"
	"path/filepath"
)

const updateAction = "Update backup"

func (v *easyView) backupView() bool {
	return (ui.mode == modeChecks || ui.mode == modeRepair && !v.hasBatch() && !v.copyView()) && v.viewBackup && (v.separateBackup() || v.matches.Plan != nil && v.matches.Plan.Backup.Root != "")
}
func (v *easyView) displayScan() ScanResult {
	if v.backupView() {
		if v.separateBackup() {
			return v.solo.Scan
		}
		return v.matches.Plan.Backup
	}
	return v.scan
}
func (v *easyView) showUpdate(r *workflowResult) string {
	receipt := r.receipt
	if receipt.Report != "" {
		v.updateReport = receipt.Report
	}
	if r.err != nil {
		v.matches.Plan = nil
		v.viewBackup = false
		v.reviewQueue = false
		return ""
	}
	summary := receipt.summary()
	if receipt.Folder != "" && r.scan.Root != "" {
		v.setEarlier(receipt.Folder)
		v.reviewQueue = false
		v.autoSource = true
		v.ignoreAuto = false
		v.matches = r.matches
		v.scan, v.last = r.scan, r.scan
		v.page = 0
		v.picks = nil
		v.onlyProblems = ui.prefs.OnlyIssues && hasIssues(v.scan)
		v.backup = receipt.Folder
	}
	if r.scan.Root == "" {
		summary += " No verified files were added. Previous backup retained."
	}
	body := summary + "\n\nBackup folder\n" + receipt.Folder + "\n\nReports\n" + filepath.Dir(receipt.Report) + "\n\nShow the CSV and text reports now?"
	if notify("Backup report", body, 0x24) == 6 {
		showEasyFolder(filepath.Dir(receipt.Report))
	}
	return summary
}
func (v *easyView) scanSummary() string {
	if p := v.matches.Plan; p != nil {
		if p.Blocked != "" {
			return p.Blocked
		}
		if p.Backup.Root != "" {
			if len(p.Backup.Warnings) > 0 {
				return fmt.Sprintf("%d backup access warnings. Review before updating.", len(p.Backup.Warnings))
			}
			if s := p.indexSummary(); s != "" {
				return s
			}
			return fmt.Sprintf("Both folders checked. Matching backups available for %d files.", v.matches.Found)
		}
	}
	if s := v.matches.Plan.indexSummary(); s != "" {
		return s
	}
	return fmt.Sprintf("Checked %d files. Your Codex folder is unchanged.", len(v.scan.Findings))
}
