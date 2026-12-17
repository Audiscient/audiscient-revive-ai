//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Runs in the same hidden Win32 window as the existing control tests.
func exerciseSimpleFlow(t *testing.T, root string, shown, enabled func(int) bool) {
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
	setText(ui.controls[idRoot], live)
	setText(ui.controls[idOut], out)
	name := roll("studio-"+childKey) + ".zst"
	original := fixtureFrame(t, []byte(forkLog()+strings.Repeat("\x00", 396)+"\n"+verifiedReply))
	path := put(t, live, name, original)
	skip := put(t, live, "config.toml", []byte("model='demo'\n\x00"))
	put(t, live, "settings.json", []byte("{}"))
	put(t, live, roll("other"), []byte(verifiedMsg+logEntry("future", "")))
	put(t, live, roll("new-"+childKey), []byte(forkLog()))
	if !v.home() || shown(idCopyPicker) || !shown(idEasyScan) {
		t.Fatal("initial scan screen")
	}
	command(idEasyScan, 0)
	earlierUIWait(t)
	if len(v.order) != 2 || v.repairCount() != 2 || !shown(idEasyMain) || textOf(ui.controls[idEasyMain]) != "Review repairs" {
		t.Fatal("unexpected primary", v.order, textOf(ui.labels["easyHelp"]))
	}
	command(idEasyMain, 0)
	if ui.mode != modeRepair || len(v.order) != 2 || len(v.picks) != 2 || shown(idMoveChecked) || shown(idModeDeep) || shown(idCopyPicker) || !strings.Contains(textOf(ui.labels["easyHelp"]), copiesDirectory) {
		t.Fatal("repair screen")
	}
	for j, i := range v.order {
		if v.scan.Findings[i].Relative == "config.toml" {
			v.markRows(j, j, false)
		}
	}
	if len(v.picks) != 1 || !enabled(idEasyMain) {
		t.Fatal("single selection failed")
	}
	command(idEasyMain, 0)
	earlierUIWait(t)
	if ui.mode != modeRecovery || !v.plan() || len(v.batch.Items) != 1 || !shown(idEasyFolder) || enabled(idEasyMain) || v.batch.heldCount() != 0 || !bytes.Equal(read(t, path), original) || string(read(t, skip)) != "model='demo'\n\x00" {
		t.Fatal("automatic handoff failed", ui.mode, v.batch)
	}
	r := v.batch.Items[0]
	if r.Name != name || r.State != readyState || r.Lost != 1 || r.Selected || !bytes.Equal(read(t, v.batch.original(r)), original) {
		t.Fatal("unsafe restore selection", r)
	}
	for _, d := range []string{"Originals", "Ready"} {
		if _, e := os.Stat(filepath.Join(v.batch.Folder, d, "config.toml")); !os.IsNotExist(e) {
			t.Fatal("unchecked file copied")
		}
	}
	command(idPickPage, 0)
	if !enabled(idEasyMain) || !strings.Contains(batchPrompt(v.batch, batchRestore), "omit 1") {
		t.Fatal("missing omission prompt")
	}
	command(idPickClear, 0)
	if enabled(idEasyMain) {
		t.Fatal("empty restore permitted")
	}
	command(idModeChecks, 0)
	if ui.mode != modeChecks || !v.hasBatch() || textOf(ui.labels["easyTitle"]) != "Restore plan open" || !shown(idMarkOK) || enabled(idMarkOK) || !strings.Contains(textOf(ui.labels["easyHelp"]), "Scan again") {
		t.Fatal("restore plan must explain why clearing a review is paused", textOf(ui.labels["easyHelp"]))
	}
	command(idEasyMain, 0)
	if ui.mode != modeRecovery || !v.plan() || len(v.batch.Items) != 1 || !bytes.Equal(read(t, path), original) {
		t.Fatal("return to restore changed plan")
	}
	command(mExtractText, 0)
	if ui.mode != modeDeep {
		t.Fatal("missing extraction menu")
	}
}
