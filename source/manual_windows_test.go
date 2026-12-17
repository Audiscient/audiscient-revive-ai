//go:build windows

package main

import (
	"strings"
	"testing"
)

func testManualMenu(t *testing.T, shown func(int) bool) {
	h, _, _ := user32.NewProc("GetMenu").Call(ui.hwnd)
	count, _, _ := user32.NewProc("GetMenuItemCount").Call(h)
	f, _, _ := user32.NewProc("GetSubMenu").Call(h, 0)
	help, _, _ := user32.NewProc("GetSubMenu").Call(h, 1)
	m, _, _ := user32.NewProc("GetMenuItemID").Call(help, 0)
	if count != 2 || f != ui.menu || m != mManual || len(guideTopics) != 13 {
		t.Fatal("File and Help must be adjacent")
	}
	if count, _, _ := user32.NewProc("GetMenuState").Call(ui.menu, mLastRestore, 0); uint32(count) == 0xffffffff {
		t.Fatal("missing restart undo")
	}
	exerciseCredit(t, shown)
	command(idModeProject, 0)
	command(mPageHelp, 0)
	if ui.mode != modeHelp || ui.helpTopic != 4 || !shown(idSearchHelp) || !shown(idBackHelp) {
		t.Fatal("current tab help")
	}
	for i, g := range guideTopics {
		command(idHelpFirst+i, 0)
		if !shown(idHelpFirst+i) || textOf(ui.labels["pageHeading"]) != g.title || strings.ReplaceAll(textOf(ui.labels["pageBody"]), "\r\n", "\n") != g.body || len(g.body) < 700 {
			t.Fatal(i, g.title)
		}
	}
	setText(ui.controls[idSearchHelp], "ZsTandard stream")
	if !pageKey(msg{Message: 0x100, WParam: 13, Hwnd: ui.controls[idSearchHelp]}) || ui.helpTopic != 6 {
		t.Fatal("manual search")
	}
	sel, _, _ := sendMessage.Call(ui.labels["pageBody"], 0xb0, 0, 0)
	if int(sel>>16)-int(sel&0xffff) != len("Zstandard stream") {
		t.Fatal("matched text not selected")
	}
	setText(ui.controls[idSearchHelp], "integrity_check")
	command(idFindNext, 0)
	if ui.helpTopic != 11 {
		t.Fatal("search did not cross chapters")
	}
	setText(ui.controls[idSearchHelp], "[]*(")
	if !pageKey(msg{Message: 0x100, WParam: 0x72}) || !strings.Contains(textOf(ui.labels["status"]), "No match") {
		t.Fatal("search should be literal")
	}
	if !pageKey(msg{Message: 0x100, WParam: 27}) || ui.mode != modeProject {
		t.Fatal("back from help")
	}
	command(idModeChecks, 0)
	command(mProperties, 0)
	setText(ui.controls[idPrefRoot], "unsaved edit")
	command(mPageHelp, 0)
	if ui.helpTopic != 5 {
		t.Fatal("properties topic")
	}
	command(idBackHelp, 0)
	if ui.mode != modeSettings || textOf(ui.controls[idPrefRoot]) != "unsaved edit" {
		t.Fatal("help overwrote unsaved preference")
	}
	command(idPrefCancel, 0)
	if ui.mode != modeChecks {
		t.Fatal("original page lost")
	}
}
