//go:build windows

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func exerciseApprovals(t *testing.T, root string, shown, enabled func(int) bool) {
	t.Helper()
	v := &ui.easy
	originalOut := textOf(ui.controls[idOut])
	cfg, prefs, digest := ui.settingsPath, ui.prefs, ui.settingsDigest
	defer func() {
		ui.settingsPath, ui.prefs, ui.settingsDigest = cfg, prefs, digest
		v.setEarlier("")
		*v = easyView{}
		setText(ui.controls[idRoot], root)
		setText(ui.controls[idOut], originalOut)
		switchMode(modeChecks)
		renderEasy()
		layout()
	}()
	live, out := t.TempDir(), t.TempDir()
	ui.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	ui.prefs = initialPreferences()
	ui.prefs.OnlyIssues = true
	setText(ui.controls[idRoot], live)
	setText(ui.controls[idOut], out)
	name := "history.jsonl"
	data := []byte("{\"legacy\":true}\n")
	file := put(t, live, name, data)
	command(idEasyScan, 0)
	earlierUIWait(t)
	expectRemoved := func() {
		t.Helper()
		if len(v.order) != 0 || !shown(idEasyFilter) || !enabled(idEasyFilter) || textOf(ui.controls[idEasyFilter]) != "Show all" || !strings.Contains(textOf(ui.labels["easyHelp"]), "1 cleared") || (!v.separateBackup() && !enabled(idEasyBackup)) {
			t.Fatal("cleared row should leave review and allow backup", v.order, textOf(ui.controls[idEasyFilter]), textOf(ui.labels["easyHelp"]))
		}
		command(idEasyFilter, 0)
	}
	check := func(approved bool) {
		t.Helper()
		f, ok := v.selectedFinding()
		a, yes := selectedInfo(idEasyList)
		want := approveAction
		if approved {
			want = revokeAction
		}
		if !ok || !yes || a.rel != name || f.approvedBackup() != approved || approved && fileLabel(f) != "Cleared" || f.Status != review || !shown(idMarkOK) || !enabled(idMarkOK) || textOf(ui.controls[idMarkOK]) != want || approvalButton(f, a) != want || v.repairCount() != 0 {
			t.Fatal("incorrect review action", a.rel, ok, yes, fileLabel(f), f.Status, f.mayApprove(), textOf(ui.controls[idMarkOK]), shown(idMarkOK), textOf(ui.labels["easyHelp"]))
		}
		if !v.separateBackup() {
			p := v.matches.Plan
			if p == nil || (p.Changes == 1) != approved || enabled(idEasyBackup) != approved || !shown(idEasyBackup) || approved && v.onlyProblems {
				t.Fatal("backup control", textOf(ui.controls[idEasyBackup]), enabled(idEasyBackup), v.onlyProblems)
			}
		}
	}
	check(false)
	command(idMarkOK, 0)
	earlierUIWait(t)
	expectRemoved()
	check(true)
	if !strings.Contains(textOf(ui.labels["easyHelp"]), "1 cleared") || !bytes.Equal(read(t, file), data) {
		t.Fatal("result count", textOf(ui.labels["easyHelp"]))
	}
	command(idExplain, 0)
	if ui.mode != modeExplain || !shown(idMarkOK) || !enabled(idMarkOK) || textOf(ui.controls[idMarkOK]) != revokeAction || !strings.Contains(textOf(ui.labels["pageWhyBody"]), approvedLabel) {
		t.Fatal("undo missing from explanation")
	}
	command(idMarkOK, 0)
	earlierUIWait(t)
	check(false)
	a, _ := selectedInfo(idEasyList)
	startApproval(a) // Same handler as the context menu
	earlierUIWait(t)
	expectRemoved()
	check(true)
	command(idEasyScan, 0)
	earlierUIWait(t)
	check(true)
	if !bytes.Equal(read(t, file), data) {
		t.Fatal("original changed")
	}
	// Exercise mixed results, list selection and removal from Only issues.
	a, _ = selectedInfo(idEasyList)
	startApproval(a)
	earlierUIWait(t)
	check(false)
	pad := put(t, live, "config.toml", []byte("model='demo'\n\x00"))
	command(idEasyScan, 0)
	earlierUIWait(t)
	selectName := func(fname string) {
		t.Helper()
		for row, idx := range v.order {
			if v.displayScan().Findings[idx].Relative == fname {
				item := lvitem{State: 3, StateMask: 3}
				sendMessage.Call(ui.controls[idEasyList], lvmSetItemState, uintptr(row), uintptr(unsafe.Pointer(&item)))
				return
			}
		}
		t.Fatal("missing row", fname)
	}
	if !shown(idReviewQueue) || !enabled(idReviewQueue) {
		t.Fatal("missing review shortcut")
	}
	command(idReviewQueue, 0)
	if len(v.order) != 1 || !v.reviewQueue || !enabled(idMarkOK) || textOf(ui.controls[idMarkOK]) != "Clear review" {
		t.Fatal("review queue", v.order)
	}
	selectName(name)
	command(idEasyFilter, 0)
	command(idEasyFilter, 0)
	selectName("config.toml")
	if !shown(idMarkOK) || enabled(idMarkOK) || v.repairCount() != 1 {
		t.Fatal("damaged file can be cleared")
	}
	selectName(name)
	if !shown(idMarkOK) || textOf(ui.controls[idMarkOK]) != approveAction || !enabled(idMarkOK) {
		t.Fatal("approval button did not follow selection")
	}
	command(idMarkOK, 0)
	earlierUIWait(t)
	if !v.onlyProblems || len(v.order) != 1 || !shown(idMarkOK) || enabled(idMarkOK) || !shown(idEasyFilter) || !enabled(idEasyBackup) || v.matches.Plan.Changes != 1 || v.matches.Plan.Review != 1 {
		t.Fatal("marking one file must leave other issues alone")
	}
	command(idEasyFilter, 0)
	selectName(name)
	if !shown(idMarkOK) || textOf(ui.controls[idMarkOK]) != revokeAction || !bytes.Equal(read(t, pad), []byte("model='demo'\n\x00")) {
		t.Fatal("show all does not allow undo")
	}
	alternate := t.TempDir()
	setText(ui.controls[idOut], alternate)
	selectName(name)
	if textOf(ui.controls[idMarkOK]) != approveAction || shown(idEasyBackup) {
		t.Fatal("old approval survived changing the save location")
	}
	setText(ui.controls[idOut], out)
	manual := filepath.Join(t.TempDir(), ".codex")
	b := put(t, manual, name, data)
	openPickedBackup(manual)
	earlierUIWait(t)
	if !v.separateBackup() {
		t.Fatal("missing manual backup")
	}
	check(false)
	command(idMarkOK, 0)
	earlierUIWait(t)
	expectRemoved()
	check(true)
	if !bytes.Equal(read(t, b), data) || !bytes.Equal(read(t, file), data) {
		t.Fatal("selecting backup changed input files")
	}
	command(idMarkOK, 0)
	earlierUIWait(t)
	check(false)
}
