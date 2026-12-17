//go:build windows

package main

import (
	"strings"
	"testing"
	"unsafe"
)

// Runs on the same locked OS thread as the native UI test. No browser
// launches or live profile reads are needed to test the two UI states.
func exerciseCredit(t *testing.T, shown func(int) bool) {
	t.Helper()
	rectOf := func(id int) rect {
		var r rect
		user32.NewProc("GetWindowRect").Call(ui.controls[id], uintptr(unsafe.Pointer(&r)))
		return r
	}
	check := func() {
		a, b := rectOf(idStatusText), rectOf(idCredit)
		if !shown(idCredit) || !shown(idStatusText) || b.Left <= a.Right || b.Top != a.Top || a.Right-a.Left < unit(250) || b.Right-b.Left < unit(205) {
			t.Fatal("overlap", ui.mode, a, b)
		}
	}
	const want = "Developed by Brandon Belong"
	if productName != "Audiscient Revive AI" || textOf(ui.labels["title"]) != productName {
		t.Fatal("the window should expose the full app name")
	}
	if developerCredit != want || textOf(ui.controls[idCredit]) != want {
		t.Fatal("wrong footer credit")
	}
	for _, mode := range []int{modeChecks, modeRepair, modeRecovery, modeChats, modeProject, modeDeep, modeSessions, modeSettings, modeHelp, modeChecks} {
		switchMode(mode)
		if mode == modeChecks && !strings.Contains(textOf(ui.labels["subtitle"]), "Detect. Repair. Recover.") {
			t.Fatal("missing tagline on Check files")
		}
		check()
		if mode == modeSessions {
			ui.guided = false
			layout()
			check()
			ui.guided = true
			layout()
		}
	}
	command(idCredit, 0)
	if ui.mode != modeHelp || ui.helpTopic != aboutTopic || shown(idHelpOpen) || !strings.Contains(textOf(ui.labels["pageBody"]), want) || !strings.Contains(textOf(ui.labels["pageBody"]), productName) || !strings.Contains(textOf(ui.labels["pageBody"]), "Detect. Repair. Recover.") {
		t.Fatal("missing About or unsolicited support link")
	}
	layout()
	if shown(idHelpOpen) {
		t.Fatal("resize revealed unavailable support")
	}
	command(idBackHelp, 0)
	if ui.mode != modeChecks {
		t.Fatal("about return")
	}
	ui.support = parseSupportProfile([]byte("github: sample-311"))
	setText(ui.controls[idCredit], creditCaption())
	command(mAbout, 0)
	check()
	if !shown(idHelpOpen) || textOf(ui.controls[idHelpOpen]) != "Support on GitHub Sponsors" || !strings.Contains(textOf(ui.labels["pageBody"]), "https://github.com/sponsors/sample-311") {
		t.Fatal("configured support")
	}
	command(idHelpFirst, 0)
	if textOf(ui.controls[idHelpOpen]) != "Open Check Files" {
		t.Fatal("support button leaked into manual")
	}
	command(idBackHelp, 0)
	ui.support = supportProfile{}
	setText(ui.controls[idCredit], creditCaption())
	layout()
	check()
}
