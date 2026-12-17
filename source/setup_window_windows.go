//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	idInstallParent = 670 + iota
	idInstallOutput
	idChooseParent
	idChooseOutput
	idInstallLink
	idInstallGo
	idInstallCancel
	idInstallSuggest
)

type setupView struct {
	options           installOptions
	installed, digest string
}

var wizard setupView

func setupChoices() (installOptions, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return installOptions{}, e
	}
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return installOptions{}, errors.New("Windows user settings are unavailable")
	}
	o := installOptions{settings: filepath.Join(local, "CodexRecovery", "properties-v310.json"), parent: filepath.Join(local, "Programs")}
	o.previous, o.expected, e = readPreferences(o.settings)
	o.output = o.previous.Out
	if o.output == "" {
		o.output = filepath.Join(home, "Documents")
	}
	return o, e
}

func setupControls() {
	ui.controls = map[int]uintptr{}
	ui.labels = map[string]uintptr{}
	ui.muted = map[uintptr]bool{}
	ui.baseFont = font(15, 400)
	ui.smallFont = font(13, 400)
	ui.titleFont = font(26, 700)
	ui.actionFont = font(15, 600)
	o, e := setupChoices()
	wizard = setupView{options: o}
	label("setupTag", "AUDISCIENT     /     WINDOWS SETUP     •     "+version, ui.smallFont, true)
	label("setupHeading", "Install "+productName, ui.titleFont, false)
	label("setupIntro", tagline+"    Choose where to keep the app and your copies.", ui.baseFont, true)
	label("setupProgram", "Install under", ui.actionFont, false)
	edit(idInstallParent, o.parent)
	button(idChooseParent, "Browse…")
	label("setupLocation", "", ui.smallFont, true)
	label("setupCopies", "Save backups and safety copies in", ui.actionFont, false)
	edit(idInstallOutput, o.output)
	button(idChooseOutput, "Browse…")
	label("setupAdvice", "A separate drive protects against drive failure. You can change this in File > Properties.", ui.smallFont, true)
	control("BUTTON", "Create a desktop shortcut", idInstallLink, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	checkToggle(idInstallLink, true)
	label("status", "Offline setup. No Python, Git or developer tools needed.", ui.baseFont, true)
	button(idInstallSuggest, "Suggested folders")
	button(idInstallCancel, "Cancel")
	button(idInstallGo, "Install")
	ui.ready = true
	setupLayout()
	if e != nil {
		setText(ui.labels["status"], "Setup stopped. "+e.Error()+" You can still use the portable app.")
		setEnabled(idInstallGo, false)
		setEnabled(idInstallSuggest, false)
	}
}

func setupLayout() {
	if !ui.ready {
		return
	}
	var r rect
	getClientRect.Call(ui.hwnd, uintptr(unsafe.Pointer(&r)))
	w := int(r.Right) * 96 / ui.dpi
	m := 26
	labelAt := func(k string, y, h int) { move(ui.labels[k], m, y, w-2*m, h) }
	place := func(id, x, y, width, h int) { move(ui.controls[id], x, y, width, h) }
	labelAt("setupTag", 19, 19)
	labelAt("setupHeading", 42, 37)
	labelAt("setupIntro", 81, 33)
	labelAt("setupProgram", 125, 22)
	place(idInstallParent, m, 151, w-2*m-110, 32)
	place(idChooseParent, w-m-102, 151, 102, 32)
	labelAt("setupLocation", 189, 34)
	labelAt("setupCopies", 233, 22)
	place(idInstallOutput, m, 259, w-2*m-110, 32)
	place(idChooseOutput, w-m-102, 259, 102, 32)
	labelAt("setupAdvice", 298, 36)
	place(idInstallLink, m, 342, 285, 28)
	labelAt("status", 384, 56)
	place(idInstallSuggest, m, 456, 190, 38)
	place(idInstallCancel, w-m-279, 456, 103, 38)
	place(idInstallGo, w-m-166, 456, 166, 38)
	updateSetupFolder()
}
func updateSetupFolder() {
	o := wizard.options
	o.parent = withoutFolderQuotes(strings.TrimSpace(textOf(ui.controls[idInstallParent])))
	setText(ui.labels["setupLocation"], "App folder    "+o.destination())
}

// Publish the shortcut under a new name only. Never overwrite an existing
// shortcut or call a script interpreter to create one.
func installLink(app, desktop string) error {
	if _, e := safeExisting(app, false); e != nil {
		return e
	}
	if _, e := safeExisting(desktop, true); e != nil {
		return e
	}
	link := createWinObject("{00021401-0000-0000-C000-000000000046}", "{000214F9-0000-0000-C000-000000000046}", 1)
	if link == nil {
		return errors.New("The Windows shortcut service is unavailable")
	}
	defer link.release()
	if !link.call(20, ptr(u16(app))) || !link.call(9, ptr(u16(filepath.Dir(app)))) {
		return errors.New("Cannot set shortcut target")
	}
	iid := chatGUID("{0000010B-0000-0000-C000-000000000046}")
	var obj *winObject
	if !link.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj))) || obj == nil {
		return errors.New("Cannot save a shortcut")
	}
	defer obj.release()
	tmp, e := os.MkdirTemp(desktop, ".revive-link-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	path := filepath.Join(tmp, productName+".lnk")
	defer os.Remove(path)
	if !obj.call(6, ptr(u16(path)), 1) {
		return errors.New("Cannot create desktop shortcut")
	}
	dest := filepath.Join(desktop, productName+".lnk")
	ok, _, err := moveFile.Call(ptr(u16(path)), ptr(u16(dest)), 8)
	if ok == 0 {
		return err
	}
	return nil
}

func installDesktopLink(app string) error {
	var desktop [260]uint16
	hr, _, _ := shell.NewProc("SHGetFolderPathW").Call(0, 0x10, 0, 0, uintptr(unsafe.Pointer(&desktop[0])))
	if int32(hr) != 0 {
		return errors.New("Desktop unavailable")
	}
	return installLink(app, syscall.UTF16ToString(desktop[:]))
}

func setupCommand(id, code int) {
	if !ui.ready || ui.busy {
		return
	}
	if (id == idInstallParent || id == idInstallOutput) && code == 0x300 {
		if id == idInstallParent {
			wizard.options.alternate = 0
			updateSetupFolder()
		}
		setText(ui.labels["status"], "Check both locations before installing. Suggested folders can help if a location is blocked.")
		return
	}
	if code != 0 {
		return
	}
	switch id {
	case 2, idInstallCancel:
		destroyWindow.Call(ui.hwnd)
	case idInstallSuggest:
		if wizard.installed != "" {
			return
		}
		q, err := wizard.options.suggestedFolders()
		if err != nil {
			notify("Choose folders", err.Error(), 0x30)
			return
		}
		setText(ui.controls[idInstallParent], q.parent)
		setText(ui.controls[idInstallOutput], q.output)
		wizard.options = q
		updateSetupFolder()
		note := "Review both suggestions and click Install. Existing backups stay where they are. Future copies will use the folder shown."
		if q.alternate >= 2 {
			note = "A version folder already exists. Review the new numbered app folder and backup location, then click Install. Nothing will be replaced."
		}
		setText(ui.labels["status"], note)
	case idChooseParent, idChooseOutput:
		field, title := idInstallParent, "Choose a drive or parent folder for Revive AI"
		if id == idChooseOutput {
			field, title = idInstallOutput, "Choose a backup folder on a local drive"
		}
		if path := browseBackup(title, textOf(ui.controls[field])); path != "" {
			note := ""
			if field == idInstallOutput {
				path, note = setupBackupSelection(path)
			}
			setText(ui.controls[field], path)
			if note != "" {
				setText(ui.labels["status"], note)
			}
		}
	case 1, idInstallGo:
		if wizard.installed != "" {
			path := wizard.installed
			got, _, e := digestPath(path)
			if e != nil || got != wizard.digest {
				notify("Cannot start", "The installed program changed. Verify your installation first.", 0x30)
				return
			}
			process, e := os.StartProcess(path, []string{path}, &os.ProcAttr{Dir: filepath.Dir(path)})
			if e != nil {
				notify("Open app", e.Error(), 0x30)
				return
			}
			process.Release()
			destroyWindow.Call(ui.hwnd)
			return
		}
		o := wizard.options
		o.parent = textOf(ui.controls[idInstallParent])
		o.output = textOf(ui.controls[idInstallOutput])
		ui.busy = true
		setEnabled(idInstallGo, false)
		setText(ui.labels["status"], "Checking Windows components and the built-in package…")
		updateWindow.Call(ui.hwnd)
		app, e := o.install(setupPayload, setupDigest)
		ui.busy = false
		setEnabled(idInstallGo, true)
		if app == "" {
			setText(ui.labels["status"], "Setup stopped. Check the field named in the message or click Suggested folders, review both paths and try Install again.")
			notify("Setup stopped", e.Error(), 0x30)
			return
		}
		wizard.installed = app
		wizard.digest = setupApplicationHash
		setText(ui.labels["setupHeading"], "Ready to use")
		setText(ui.labels["setupIntro"], "Your app is installed. Existing backups and Codex files have not moved.")
		for _, field := range []int{idInstallParent, idInstallOutput, idChooseParent, idChooseOutput, idInstallSuggest, idInstallLink} {
			setEnabled(field, false)
		}
		note := "Open Revive AI to check your files. You can change the backup folder in File > Properties."
		if toggled(idInstallLink) {
			if err := installDesktopLink(app); err != nil {
				note = "Installed without a new desktop shortcut. You can open the app from the folder above."
			}
		}
		if e != nil {
			note = e.Error()
		}
		setText(ui.labels["status"], note)
		setText(ui.controls[idInstallGo], "Open Revive AI")
		setText(ui.controls[idInstallCancel], "Close")
	}
}

func setupProc(h uintptr, m uint32, w, l uintptr) uintptr {
	switch m {
	case wmCreate:
		ui.hwnd = h
		darkCaption()
		setupControls()
		return 0
	case wmSize:
		setupLayout()
		return 0
	case wmCommand:
		setupCommand(int(w&0xffff), int((w>>16)&0xffff))
		return 0
	case wmClose:
		if !ui.busy {
			destroyWindow.Call(h)
		}
		return 0
	case 0x2b, wmCtlColorStatic, wmCtlColorEdit, wmDestroy:
		return windowProc(h, m, w, l)
	}
	ret, _, _ := defWindow.Call(h, uintptr(m), w, l)
	return ret
}

var setupApplicationHash string

func runSetupWindow(cursor, icon uintptr) {
	name := u16("AudiscientReviveAISetup")
	wc := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Style: 3, Proc: syscall.NewCallback(setupProc), Instance: ui.inst, Icon: icon, Cursor: cursor, Background: ui.brush, Name: name, IconSm: icon}
	if r, _, _ := registerClass.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		notify("Setup", "Cannot create setup window", 0x10)
		return
	}
	sw, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	sh, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	if int(sh) < scale(595) {
		ui.dpi = max(66, min(ui.dpi, int(sh)*96/595))
	}
	if int(sw) < scale(740) {
		ui.dpi = max(66, min(ui.dpi, int(sw)*96/740))
	}
	width, height := scale(718), scale(570)
	h, _, e := createWindow.Call(0, ptr(name), ptr(u16(productName+" Setup")), 0x00ca0000|wsClipChildren, uintptr(int32((int(sw)-width)/2)), uintptr(int32((int(sh)-height)/2)), uintptr(width), uintptr(height), 0, 0, ui.inst, 0)
	if h == 0 {
		notify("Setup", fmt.Sprint(e), 0x10)
		return
	}
	showWindow.Call(h, 5)
	updateWindow.Call(h)
	setFocus.Call(ui.controls[idInstallParent])
	var m msg
	for {
		v, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(v) <= 0 {
			break
		}
		handled, _, _ := isDialogMessage.Call(h, uintptr(unsafe.Pointer(&m)))
		if handled == 0 {
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	for _, o := range []uintptr{ui.baseFont, ui.smallFont, ui.titleFont, ui.actionFont, ui.brush, ui.white} {
		if o != 0 {
			deleteObject.Call(o)
		}
	}
}
