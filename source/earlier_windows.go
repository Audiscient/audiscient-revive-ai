//go:build windows

package main

import (
	"context"
	"fmt"
	"path/filepath"
)

const compareAction = "Compare backup"
const stageAction = "Use backup"

func (m earlierMatch) label() string {
	if !m.Usable {
		return m.Summary
	}
	return "Backup available  ·  " + m.Modified.Local().Format("2006-01-02")
}

func (v *easyView) setEarlier(dir string) {
	v.reviewQueue = false
	v.solo = nil
	v.backPicks = nil
	v.backupOnly = false
	v.viewBackup = false
	v.autoSource = false
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	v.earlier = dir
	v.matches = earlierResults{}
	for i := range v.batch.Items {
		v.batch.Items[i].resetEarlier()
	}
	if dir == "" {
		protectedCopy.Store(nil)
		setText(ui.controls[idAddEarlier], "Add backup folder…")
	} else {
		protectedCopy.Store(&dir)
		setText(ui.controls[idAddEarlier], "Change backup…")
	}
	if dir == "" {
		setText(ui.controls[idEarlier], "Optional   ·   Compare with a manually copied .codex folder")
	} else {
		setText(ui.controls[idEarlier], dir)
	}
}
func (v *easyView) selectedRecovery() (int, int) {
	if ui.mode != modeRecovery || !v.plan() || !v.showingPlan {
		return -1, -1
	}
	raw, _, _ := sendMessage.Call(ui.controls[idEasyList], lvmGetNext, ^uintptr(0), 2)
	row := int(int32(raw))
	pos := v.page*resultsPageSize + row
	if row < 0 || pos >= len(v.order) {
		return -1, -1
	}
	i := v.order[pos]
	if i < 0 || i >= len(v.batch.Items) || !v.batch.Items[i].Held {
		return -1, -1
	}
	return i, row
}

func (v *easyView) earlierControls() {
	idle := !ui.busy && v.live == nil
	setEnabled(idAddEarlier, idle)
	setEnabled(idClearEarlier, idle && v.earlier != "")
	visible(ui.controls[idClearEarlier], v.earlier != "" && v.showFolders())
	show := false
	if i, _ := v.selectedRecovery(); i >= 0 && v.live == nil {
		r := v.batch.Items[i]
		show = r.Earlier != nil || v.matches.lookup(r.Name, r.OldHash).Usable
		if r.Earlier != nil {
			setText(ui.controls[idUseEarlier], "Undo backup choice")
		} else {
			setText(ui.controls[idUseEarlier], "Use backup")
		}
	}
	visible(ui.controls[idUseEarlier], show)
	setEnabled(idUseEarlier, idle && show)
	for _, id := range []int{idOffline, idAskGPT} {
		visible(ui.controls[id], idle && len(v.order) > 0)
		setEnabled(id, idle && len(v.order) > 0)
	}
}

// Compare a newly picked folder immediately when there is a scan or held
// batch. Otherwise the next Check files does the comparison. A canceled
// comparison never replaces a prior result with a partial result.
func chooseEarlier(dir string) {
	v := &ui.easy
	root, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	if dir != "" {
		resolved, e := manualBackupPath(dir)
		if e != nil {
			notify("Cannot open this backup", e.Error(), 0x30)
			return
		}
		dir = resolved
		if err := checkSeparation(root, out, dir); err != nil {
			notify("Choose a separate backup", err.Error(), 0x30)
			return
		}
	}
	v.ignoreAuto = dir == ""
	v.setEarlier(dir)
	renderEasy()
	layout()
	if dir == "" {
		status("Backup source cleared. Check files again to create a fresh backup.")
	} else if v.scan.Root != "" || v.hasBatch() {
		startEarlier(false)
	} else {
		status("Backup selected. Choose Check backup only or Check files to compare both.")
	}
}
func startEarlier(stage bool) {
	if ui.busy || !simpleMode() {
		return
	}
	v := &ui.easy
	root, out, cp := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut]), v.earlier
	if cp == "" && !stage {
		return
	}
	action := compareAction
	s := v.scan
	s.Findings = append([]Finding(nil), s.Findings...)
	var b repairBatch
	if v.hasBatch() {
		b = v.batch.clone()
		root = b.Root
	}
	if s.Root != "" && b.Folder == "" {
		root = s.Root
	}
	i, row := v.selectedRecovery()
	var m earlierMatch
	if stage {
		if i < 0 {
			return
		}
		r := b.Items[i]
		if r.Earlier != nil {
			v.batch.Items[i].resetEarlier()
			v.focusAfter = row
			renderEasy()
			status("Previous proposal restored. This file is unchecked.")
			return
		}
		m = v.matches.lookup(r.Name, r.OldHash)
		if !m.Usable || rootKey(m.Root) != rootKey(cp) && !recognizedBackup(out, root, m.Root) {
			return
		}
		action = stageAction
	}
	ctx, cancel := context.WithCancel(context.Background())
	gpt := ui.gpt
	settings := ui.settingsPath
	ui.cancelSalvage = cancel
	v.working = true
	begin(action + "…")
	go func() {
		res := &workflowResult{action: action, row: row}
		if stage {
			res.err = b.stageEarlier(ctx, i, m)
			res.batch = b
		} else if b.Folder != "" {
			res.matches, res.err = bestBackups(ctx, root, out, cp, s, b, progress())
		} else {
			res.matches, res.err = scanDesktop(ctx, s, out, cp, false, gpt, progress(), loadScanIndex(settings, s.Root, out, cp, false))
			res.scan = s
		}
		emit(event{kind: "workflow", workflow: res})
	}()
}

func backupPromptItem(r repairItem) string {
	if r.Earlier == nil {
		return r.Name
	}
	return fmt.Sprintf("%s\n    Backup modified %s   ·   %s", r.Name, r.Earlier.date(), r.Earlier.Root)
}
