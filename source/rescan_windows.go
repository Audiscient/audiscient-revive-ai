//go:build windows

package main

import "context"

const rescanAction = "Rescan file"

func canRescanRow(id int, a rowInfo) bool {
	v := &ui.easy
	p := v.matches.Plan
	if v.copyView() || ui.busy || id != idEasyList || (ui.mode != modeChecks && ui.mode != modeRepair) || v.hasBatch() || a.rel == "" || checkKind(a.rel) == "" {
		return false
	}
	if v.separateBackup() {
		return a.root == v.solo.Scan.Root && a.root == v.earlier
	}
	if a.root != v.displayScan().Root || v.scan.Root == "" || rootKey(v.scan.Root) != rootKey(textOf(ui.controls[idRoot])) {
		return false
	}
	if p == nil || p.Blocked != "" {
		return a.root == v.scan.Root
	}
	return v.scan.Root == p.Live.Root && rootKey(p.Backup.Root) == rootKey(v.earlier)
}

func startRowRescan(a rowInfo) { refreshOne(a, nil) }
func refreshOne(a rowInfo, decision *Finding) {
	if !canRescanRow(idEasyList, a) {
		return
	}
	v := &ui.easy
	n, _, _ := sendMessage.Call(ui.controls[idEasyList], lvmGetNext, ^uintptr(0), 2)
	row := int(int32(n))
	if v.separateBackup() {
		checkBackupWithReview(a.root, true, a.rel, row, decision)
		return
	}
	old, settings, out := v.matches, ui.settingsPath, textOf(ui.controls[idOut])
	// If the backup was cleared or is offline, still allow a fresh check
	// of this local row. A one-file refresh cannot unlock backup writes.
	var blocked string
	if old.Plan == nil || old.Plan.Blocked != "" {
		blocked = "Check files again before creating a backup."
		if old.Plan != nil {
			blocked = old.Plan.Blocked
		}
		old.Plan = &updatePlan{Live: v.scan}
		settings = ""
	}
	other := v.earlier
	if v.backupView() {
		other = v.scan.Root
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	v.working = true
	begin("Rescanning " + a.rel + "…")
	go func() {
		r := &workflowResult{action: rescanAction, row: row, rescanName: a.rel}
		if decision != nil {
			r.approval = decision.approvalCaption()
			if r.err = changeApproval(ctx, out, a.root, other, *decision, !decision.approvedBackup()); r.err != nil {
				emit(event{kind: "workflow", workflow: r})
				return
			}
		}
		r.matches, r.err = rescanPair(ctx, settings, out, old, a.root, a.rel)
		if r.err == nil {
			r.scan = r.matches.Plan.Live
			r.matches.Plan.Blocked = blocked
			if a.rel == configName && blocked == "" {
				r.startup = startupAfterScan(ctx, r.scan, out, r.matches)
			}
			r.err = ctx.Err()
		}
		emit(event{kind: "workflow", workflow: r})
	}()
}
