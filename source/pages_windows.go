//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	idExtraFirst = 260 + iota
	idPrefRoot
	idPrefOut
	idPrefProject
	idPrefEarlier
	idPickRoot
	idPickOut
	idPickProject
	idPickEarlier
	idPrefFollow
	idPrefIssues
	idPrefOpen
	idPrefManual
	idPrefArchive
	idPrefGit
	idPrefSave
	idPrefCancel
	idHelpOpen
	idHelpFirst
	idHelpLast   = idHelpFirst + len(manualTargets) - 1
	idBadge      = idHelpLast + 1
	idWordmark   = idBadge + 1
	idFindNext   = idBadge + 2
	idSearchHelp = idBadge + 3
	idBackHelp   = idBadge + 4
	idCredit     = idBadge + 5
	idStatusText = idBadge + 6
)

type preferences struct {
	Format                                                 int
	Root, Out, Project                                     string
	Earlier                                                string
	Follow, OnlyIssues, OpenPrepared, Manual, Archive, Git bool
}

func initialPreferences() preferences {
	return preferences{Format: 1, Follow: true, OnlyIssues: true, Manual: true, Archive: true, Git: true}
}
func readPreferences(p string) (preferences, string, error) {
	def := initialPreferences()
	st, e := safeExisting(p, false)
	if os.IsNotExist(e) {
		return def, "", nil
	}
	if e != nil || st.Size() > 65536 {
		return def, "", errors.New("Settings are not readable")
	}
	b, e := readBoundedPath(p)
	var a preferences
	if e != nil || json.Unmarshal(b, &a) != nil || a.Format != 1 {
		return def, "", errors.New("Unrecognized settings file. Defaults are active.")
	}
	for _, s := range []string{a.Root, a.Out, a.Project, a.Earlier} {
		if s != "" && (!filepath.IsAbs(s) || strings.ContainsAny(s, "\x00\r\n")) {
			return def, "", errors.New("Invalid saved folder")
		}
	}
	return a, hash(b), nil
}
func savePreferences(p, expected string, a preferences) (string, error) {
	if p == "" {
		return "", errors.New("Preferences are unavailable")
	}
	_, now, e := readPreferences(p)
	if e != nil || now != expected {
		return "", errors.New("The settings file changed outside this window. Reopen the app to reload it.")
	}
	var old []byte
	if expected != "" {
		old, e = readBoundedPath(p)
		if e != nil || hash(old) != expected {
			return "", errors.New("Saved settings changed")
		}
	}
	b, e := json.MarshalIndent(a, "", "  ")
	if e != nil {
		return "", e
	}
	if len(b) > 65536 {
		return "", errors.New("Settings exceed 64 KiB")
	}
	if e = atomicStore(p, b, old, expected != ""); e != nil {
		return "", e
	}
	return hash(b), nil
}
func checkToggle(id int, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	sendMessage.Call(ui.controls[id], 0xf1, v, 0)
}
func toggled(id int) bool { v, _, _ := sendMessage.Call(ui.controls[id], 0xf0, 0, 0); return v == 1 }

func makeExtraPages() {
	label("pageHeading", "", ui.titleFont, false)
	label("pageDesc", "", ui.baseFont, true)
	for i, s := range []string{"Codex folder", "Save copies in", "Project folder", "Backup source"} {
		label("pageFolder"+string(rune('0'+i)), s, ui.baseFont, false)
		edit(idPrefRoot+i, "")
		button(idPickRoot+i, "Browse…")
	}
	for i, s := range []string{"Check Files", "Repair copies", "Restore", "Chats", "Project Files"} {
		label("pageGroup"+string(rune('0'+i)), s, ui.sectionFont, false)
	}
	for i, s := range []string{"Follow new results during a scan", "Show only issues after a scan", "Open the repair folder after preparing copies", "Start with every replacement unchecked", "Include archived chats in searches", "Include local Git history in project exports"} {
		control("BUTTON", s, idPrefFollow+i, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	}
	button(idPrefCancel, "Cancel")
	button(idPrefSave, "Save changes")
	for i, t := range guideTopics {
		control("BUTTON", t.name, idHelpFirst+i, wsTabstop|11, 0, ui.baseFont)
	}
	label("pageManual", "User manual", ui.titleFont, false)
	edit(idSearchHelp, "")
	sendMessage.Call(ui.controls[idSearchHelp], 0x1501, 1, ptr(u16("Search the manual  (Ctrl+F)")))
	sendMessage.Call(ui.controls[idSearchHelp], 0xc5, 170, 0)
	button(idFindNext, "Find next")
	button(idBackHelp, "Back")
	button(idHelpOpen, "Open tab")
	ui.labels["pageBody"] = control("EDIT", "", 0, esMultiline|esReadOnly|esAutoVscroll|wsVscroll|wsTabstop, 0x200, ui.baseFont)
}
func loadSettingsForm() {
	for i, id := range []int{idRoot, idOut, idProjectRoot} {
		setText(ui.controls[idPrefRoot+i], textOf(ui.controls[id]))
	}
	p := ui.prefs
	setText(ui.controls[idPrefEarlier], ui.easy.earlier)
	for i, on := range []bool{p.Follow, p.OnlyIssues, p.OpenPrepared, p.Manual, toggled(idChatArchived), toggled(idProjectGit)} {
		checkToggle(idPrefFollow+i, on)
	}
}
func applySettings() {
	a := preferences{Format: 1, Follow: toggled(idPrefFollow), OnlyIssues: toggled(idPrefIssues), OpenPrepared: toggled(idPrefOpen), Manual: toggled(idPrefManual), Archive: toggled(idPrefArchive), Git: toggled(idPrefGit)}
	a.Root = strings.TrimSpace(textOf(ui.controls[idPrefRoot]))
	a.Out = strings.TrimSpace(textOf(ui.controls[idPrefOut]))
	a.Project = strings.TrimSpace(textOf(ui.controls[idPrefProject]))
	a.Earlier = withoutFolderQuotes(textOf(ui.controls[idPrefEarlier]))
	if a.Earlier != "" && a.Earlier != ui.easy.earlier && filepath.IsAbs(a.Earlier) {
		resolved, e := manualBackupPath(a.Earlier)
		if e == nil {
			a.Earlier = resolved
		} else if !os.IsNotExist(e) {
			notify("Cannot open this backup", e.Error(), 0x30)
			return
		}
	}
	// Missing removable drives may be selected later. Never follow a stored path
	// automatically for a write. The normal operation validates the chosen roots.
	for _, p := range []string{a.Root, a.Out, a.Project, a.Earlier} {
		if p != "" && (!filepath.IsAbs(p) || strings.ContainsAny(p, "\x00\r\n")) {
			notify("Check your folders", "Use full folder paths or clear an optional folder.", 0x30)
			return
		}
	}
	if a.Out == "" || a.Root == "" || within(a.Out, a.Root) || (a.Project != "" && within(a.Out, a.Project)) {
		notify("Choose another save folder", "The Codex and save folders are required. Keep the save folder outside both source folders.", 0x30)
		return
	}
	if err := checkSeparation(a.Root, a.Out, a.Earlier); err != nil {
		notify("Choose a separate backup", err.Error(), 0x30)
		return
	}
	if ui.settingsPath != "" {
		digest, e := savePreferences(ui.settingsPath, ui.settingsDigest, a)
		if e != nil {
			notify("Properties were not saved", e.Error(), 0x30)
			return
		}
		ui.settingsDigest = digest
	}
	ui.prefs = a
	changed := a.Earlier != ui.easy.earlier
	if changed {
		ui.easy.ignoreAuto = a.Earlier == ""
		ui.easy.setEarlier(a.Earlier)
	}
	if toggled(idChatArchived) != a.Archive {
		clearChats()
	}
	checkToggle(idChatArchived, a.Archive)
	checkToggle(idProjectGit, a.Git)
	for i, id := range []int{idRoot, idOut, idProjectRoot} {
		p := []string{a.Root, a.Out, a.Project}[i]
		if p != textOf(ui.controls[id]) {
			setText(ui.controls[id], p)
		}
	}
	ui.easy.onlyProblems = a.OnlyIssues && hasIssues(ui.easy.scan)
	if a.Manual {
		for i := range ui.easy.batch.Items {
			ui.easy.batch.Items[i].Selected = false
		}
	}
	switchMode(ui.prevPage)
	if changed && a.Earlier != "" && simpleMode() && (ui.easy.scan.Root != "" || ui.easy.hasBatch()) {
		startEarlier(false)
		return
	}
	if ui.settingsPath != "" {
		status("Properties saved on this PC.")
	} else {
		status("Properties applied to this window.")
	}
}
func extraCommand(id, code int) bool {
	if id < idExtraFirst || id > idStatusText {
		return false
	}
	if code != 0 || ui.busy {
		return true
	}
	if id == idCredit {
		return runFileAction(mAbout)
	}
	if id == idStatusText {
		if message := textOf(ui.labels["status"]); message != "" {
			notify("Current status", message, 0x40)
		}
		return true
	}
	if ui.mode == modeHelp {
		if id >= idHelpFirst && id <= idHelpLast {
			ui.helpQuery = ""
			ui.helpTopic = id - idHelpFirst
			showTopic()
		}
		if id == idFindNext {
			findInGuide()
		}
		if id == idBackHelp {
			switchMode(ui.helpBack)
		}
		if id == idHelpOpen {
			guideAction()
		}
	} else if ui.mode == modeSettings {
		switch id {
		case idPrefSave:
			applySettings()
		case idPrefCancel:
			switchMode(ui.prevPage)
		case idPickEarlier:
			if p := browseBackup("Choose an existing Codex backup", textOf(ui.controls[idPrefEarlier])); p != "" {
				dir, e := manualBackupPath(p)
				if e != nil {
					notify("Cannot open this backup", e.Error(), 0x30)
				} else {
					setText(ui.controls[idPrefEarlier], dir)
				}
			}
		case idPickRoot, idPickOut, idPickProject:
			if p := browse("Select a folder"); p != "" {
				setText(ui.controls[idPrefRoot+id-idPickRoot], p)
			}
		}
	}
	return true
}
func showTopic() {
	t := guideTopics[ui.helpTopic]
	setText(ui.labels["pageHeading"], t.title)
	setText(ui.labels["pageBody"], strings.ReplaceAll(guideBody(t), "\n", "\r\n"))
	sendMessage.Call(ui.labels["pageBody"], 0xd3, 3, uintptr(14|14<<16))
	sendMessage.Call(ui.labels["pageBody"], 0xb1, 0, 0)
	sendMessage.Call(ui.labels["pageBody"], 0xb7, 0, 0)
	status("Search all topics with Ctrl+F. Press Esc to go back.")
	layoutGuideAction()
	for i := range guideTopics {
		invalidateRect.Call(ui.controls[idHelpFirst+i], 0, 1)
	}
}
func layoutExtra(w, h int) {
	for _, hw := range ui.controls {
		visible(hw, false)
	}
	for k, hw := range ui.labels {
		visible(hw, k == "title" || k == "subtitle" || k == "status")
	}
	layoutModeHeader(w)
	l := func(key string, x, y, ww, hh int) { hw := ui.labels[key]; visible(hw, true); move(hw, x, y, ww, hh) }
	c := func(id, x, y, ww, hh int) { visible(ui.controls[id], true); move(ui.controls[id], x, y, ww, hh) }
	layoutFooter(w, h-28, 22)
	if ui.mode == modeExplain {
		layoutExplanation(w, h)
		return
	}
	if ui.mode == modeAsk {
		layoutQuestion(w, h)
		return
	}
	if ui.mode == modeHelp {
		l("pageManual", 22, 86, 190, 36)
		c(idSearchHelp, 225, 86, w-382, 32)
		c(idFindNext, w-147, 85, 125, 34)
		step := min(43, (h-171)/len(guideTopics))
		for i := range guideTopics {
			c(idHelpFirst+i, 22, 135+i*step, 185, step-3)
		}
		l("pageHeading", 225, 135, w-247, 36)
		l("pageBody", 225, 177, w-247, h-269)
		c(idHelpOpen, 225, h-78, 252, 36)
		layoutGuideAction()
		c(idBackHelp, w-134, h-78, 112, 36)
		if textOf(ui.labels["pageHeading"]) != guideTopics[ui.helpTopic].title {
			showTopic()
		}
		return
	}
	setText(ui.labels["pageHeading"], "Properties")
	setText(ui.labels["pageDesc"], "Backup source is optional. Browse or paste the path to a folder you copied yourself.")
	l("pageHeading", 22, 90, 174, 35)
	l("pageDesc", 205, 99, w-230, 25)
	for i := 0; i < 4; i++ {
		y := 132 + i*36
		l("pageFolder"+string(rune('0'+i)), 22, y+5, 166, 24)
		c(idPrefRoot+i, 202, y, w-339, 30)
		c(idPickRoot+i, w-129, y, 107, 30)
	}
	gap := min(55, max(36, (h-377)/5))
	for i := 0; i < 5; i++ {
		y := 288 + i*gap
		l("pageGroup"+string(rune('0'+i)), 22, y+3, 168, 24)
		if i == 0 {
			c(idPrefFollow, 202, y, 307, 28)
			c(idPrefIssues, 515, y, w-535, 28)
		} else {
			c(idPrefIssues+i, 202, y, w-230, 28)
		}
	}
	c(idPrefCancel, w-321, h-77, 110, 36)
	c(idPrefSave, w-202, h-77, 180, 36)
}
