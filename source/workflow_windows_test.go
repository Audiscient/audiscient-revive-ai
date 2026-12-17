//go:build windows

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// This runs inside the hidden Win32 window in TestWindowsFindChatsControls.
func workflowControlTest(t *testing.T, root string, shown, enabled func(int) bool) {
	originalRoot := textOf(ui.controls[idRoot])
	defer setText(ui.controls[idRoot], originalRoot)
	temp := t.TempDir()
	out := t.TempDir()
	put(t, temp, "settings.json", []byte("{}\x00\x00"))
	put(t, temp, "config.toml", []byte("model = \"demo\"\n\x00\x00"))
	put(t, temp, roll("x"), []byte(verifiedMsg+"\x00\x00\n"+verifiedReply))
	put(t, temp, "state_5.sqlite", testDatabase)
	setText(ui.controls[idRoot], temp)
	setText(ui.controls[idOut], out)
	if h, _, _ := user32.NewProc("GetMenu").Call(ui.hwnd); h == 0 || ui.menu == 0 || ui.exportMenu == 0 {
		t.Fatal("native File menu")
	}
	updateFileMenu()
	testManualMenu(t, shown)
	command(mProperties, 0)
	if ui.mode != modeSettings || !shown(idPrefRoot) || !shown(idPrefGit) || !shown(idPrefManual) || shown(idEasyScan) {
		t.Fatal("properties layout")
	}
	ui.settingsPath = filepath.Join(t.TempDir(), "preferences.json")
	older := t.TempDir()
	put(t, older, "settings.json", []byte("{\"volume\":40}"))
	if !shown(idPrefEarlier) || !shown(idPickEarlier) {
		t.Fatal("backup source preference missing")
	}
	setText(ui.controls[idPrefEarlier], older)
	checkToggle(idPrefOpen, false)
	command(idPrefSave, 0)
	pref, digest, pe := readPreferences(ui.settingsPath)
	if ui.mode != modeChecks || pe != nil || digest == "" || pref.Root != temp || pref.Out != out || pref.Earlier != older || !pref.Follow || !pref.Archive {
		t.Fatal("saved settings", pref, pe)
	}
	if !pageKey(msg{Message: 0x100, WParam: 0x70}) || ui.mode != modeHelp || !shown(idHelpOpen) {
		t.Fatal("F1")
	}
	command(idHelpFirst+1, 0)
	if !strings.Contains(textOf(ui.labels["pageBody"]), "Safety") {
		t.Fatal("repair help")
	}
	command(idHelpFirst, 0)
	command(idHelpOpen, 0)
	if ui.mode != modeChecks {
		t.Fatal("help navigation")
	}
	command(idEasyScan, 0)
	if ui.easy.live == nil || !shown(idScanMeter) || !shown(idEasyList) || !shown(idEasyStop) {
		t.Fatal("live scan not shown")
	}
	started := false
	until := time.Now().Add(20 * time.Second)
	for ui.busy && time.Now().Before(until) {
		handleEvents()
		if ui.easy.live != nil && len(ui.easy.live.rows) > 0 {
			started = true
		}
		time.Sleep(time.Millisecond)
	}
	if ui.busy || !ui.easy.onlyProblems || len(ui.easy.order) != 3 || !shown(idEasyFilter) {
		t.Fatal("issues should appear first", ui.easy.order)
	}
	command(idEasyFilter, 0)
	if ui.busy || len(ui.easy.order) != 4 || !shown(idEasyMain) || !enabled(idEasyMain) || !shown(idEasyBackup) {
		t.Fatal("scan state", ui.easy.order, textOf(ui.labels["status"]))
	}
	if !started || shown(idScanMeter) {
		t.Fatal("missing live events")
	}
	if !ui.easy.matches.Items["settings.json"].Usable || ui.easy.matches.Found != 1 {
		t.Fatal("comparison missed", ui.easy.matches)
	}
	if !shown(idShowBackup) || !enabled(idEasyBackup) {
		t.Fatal("missing backup view")
	}
	command(idShowBackup, 0)
	if !ui.easy.backupView() || !ui.easy.picking() || shown(idEasyMain) || shown(idPickPage) || len(ui.easy.order) != 1 {
		t.Fatal("healthy backup offered for repair")
	}
	if info, ok := selectedInfo(idEasyList); !ok || info.root != older || info.rel != "settings.json" {
		t.Fatal("wrong backup path", info)
	}
	command(idShowBackup, 0)
	if ui.easy.backupView() || !ui.easy.picking() || len(ui.easy.order) != 4 {
		t.Fatal("failed to return to live files")
	}
	command(idClearEarlier, 0)
	if info, ok := selectedInfo(idEasyList); !ok || !strings.Contains(info.summary, "SHA-256") {
		t.Fatal("missing file properties", info)
	}
	exerciseSelection(t)
	command(idEasyFilter, 0)
	if len(ui.easy.order) != 3 {
		t.Fatal("issue filter", ui.easy.order)
	}
	command(idModeRepair, 0)
	if ui.mode != modeRepair || shown(idModeDeep) || shown(idModeSessions) || textOf(ui.controls[idEasyMain]) != "Repair copies (0)" {
		t.Fatal("recovery handoff")
	}
	if shown(idMoveChecked) || enabled(idEasyMain) || len(ui.easy.picks) != 0 {
		t.Fatal("unselected preparation enabled")
	}
	command(idPickPage, 0)
	if !enabled(idEasyMain) || shown(idMoveChecked) || len(ui.easy.picks) != 3 {
		t.Fatal("select eligible files")
	}
	b, e := buildPlan(context.Background(), ui.easy.scan, out, nil, checkCodexClosed() == nil, ui.easy.picks.clone())
	if e != nil {
		t.Fatal(e)
	}
	finishWorkflow(&workflowResult{action: "Prepare", batch: b})
	if !shown(idEasyFolder) || shown(idEasyUndo) || shown(idEasyClean) || ui.mode != modeRepair {
		t.Fatal("incorrect preparation page")
	}
	command(idEasyMain, 0)
	if ui.mode != modeRecovery || shown(idModeDeep) || !shown(idModeSessions) {
		t.Fatal("recovery page")
	}
	if ui.easy.batch.selected() != 0 || enabled(idEasyMain) {
		t.Fatal("restore should initially be empty")
	}
	exerciseEarlierUI(t, shown, enabled)
	for j, it := range ui.easy.batch.Items {
		if it.Lost == 0 {
			ui.easy.markRows(j, j, true)
		}
	}
	if !shown(idEasyFolder) || shown(idEasyUndo) || shown(idEasyClean) || ui.easy.batch.selected() != 2 || !enabled(idEasyMain) {
		t.Fatal("selection", ui.easy.batch)
	}
	idx := -1
	for i, r := range ui.easy.batch.Items {
		if r.Lost > 0 {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("missing partial")
	}
	item := lvitem{State: 0x2000, StateMask: 0xf000}
	sendMessage.Call(ui.controls[idEasyList], lvmSetItemState, uintptr(idx), uintptr(unsafe.Pointer(&item)))
	if ui.easy.batch.selected() != 3 || !strings.Contains(batchPrompt(ui.easy.batch, batchRestore), "omit 1") {
		t.Fatal("checkbox not applied", ui.easy.batch)
	}
	command(idModeChecks, 0)
	command(idModeRecovery, 0)
	if ui.easy.batch.selected() != 3 || !shown(idEasyFolder) {
		t.Fatal("selected plan lost between tabs")
	}
	if e = checkCodexClosed(); e == nil {
		b = ui.easy.batch.clone()
		if e = b.act(batchRestore, true, nil); e != nil {
			t.Fatal(e)
		}
		finishWorkflow(&workflowResult{action: batchRestore, batch: b})
		if !shown(idEasyClean) || !shown(idEasyUndo) || !enabled(idEasyUndo) {
			t.Fatal("cleanup controls unavailable")
		}
		if e = b.act(batchClean, true, nil); e != nil {
			t.Fatal(e)
		}
		finishWorkflow(&workflowResult{action: batchClean, batch: b})
		if shown(idEasyClean) || !shown(idEasyUndo) {
			t.Fatal("cleanup state")
		}
		if e = b.act(batchUndo, true, nil); e != nil {
			t.Fatal(e)
		}
		finishWorkflow(&workflowResult{action: batchUndo, batch: b})
		if string(read(t, filepath.Join(temp, "settings.json"))) != "{}\x00\x00" {
			t.Fatal("undo")
		}
	}
	setText(ui.controls[idRoot], root)
	if shown(idEasyClean) || shown(idEasyUndo) || shown(idEasyFolder) {
		t.Fatal("stale actions after folder change")
	}
}
