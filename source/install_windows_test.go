//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func packageForTest(t *testing.T, extra string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	files := map[string]string{applicationFile: "MZ-fake-test-only", "MANUAL.txt": productName, "LICENSE": "license", "demo/example.txt": "example"}
	if extra != "" {
		files[extra] = "blocked"
	}
	for name, data := range files {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(data)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}

func TestInstallKeepsSettingsAndUserData(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "profile"))
	t.Setenv("USERPROFILE", root)
	t.Setenv("CODEX_HOME", filepath.Join(root, ".codex"))
	o, e := setupChoices()
	if e != nil {
		t.Fatal(e)
	}
	a := initialPreferences()
	a.Root = os.Getenv("CODEX_HOME")
	a.OnlyIssues = false
	a.Out = filepath.Join(root, "old backup")
	kept := put(t, a.Out, "kept.json", []byte("original"))
	if _, e := savePreferences(o.settings, o.expected, a); e != nil {
		t.Fatal(e)
	}
	o, e = setupChoices()
	if e != nil || o.output != a.Out {
		t.Fatal("existing output", e)
	}
	o.parent = filepath.Join(root, "App folder é")
	o.output = filepath.Join(root, "Personal backups")
	data := packageForTest(t, "")
	exe, e := o.install(data, hash(data))
	if e != nil || exe != filepath.Join(o.destination(), applicationFile) {
		t.Fatal(exe, e)
	}
	wanted := a
	wanted.Out = o.output
	got, _, e := readPreferences(o.settings)
	if e != nil || got != wanted || string(read(t, exe)) != "MZ-fake-test-only" || string(read(t, kept)) != "original" || string(read(t, filepath.Join(o.destination(), "demo", "example.txt"))) != "example" {
		t.Fatal("install mismatch", got, e)
	}
	if _, e = o.install(data, hash(data)); e == nil {
		t.Fatal("installation silently overwritten")
	}
	if _, e = os.Stat(a.Root); !os.IsNotExist(e) {
		t.Fatal("touched source folder")
	}
}

func TestSetupRejectsAmbiguousPathsAndDamage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "profile"))
	t.Setenv("USERPROFILE", root)
	t.Setenv("CODEX_HOME", filepath.Join(root, "live"))
	o, e := setupChoices()
	if e != nil {
		t.Fatal(e)
	}
	data := packageForTest(t, "")
	for _, target := range []string{filepath.Join(root, "live"), filepath.Join(root, ".codex", "copies"), o.destination(), filepath.Join(root, "unsafe. "), `C:relative`, `\\server\share`} {
		q := o
		q.output = target
		if _, e := q.install(data, hash(data)); e == nil {
			t.Fatal("bad output", target)
		}
	}
	if _, e = o.install(data, "bad"); e == nil {
		t.Fatal("bad checksum")
	}
	for _, bad := range []string{"../outside", "dir/../outside", "file:stream", "manual.TXT", "/absolute"} {
		broken := packageForTest(t, bad)
		if _, e = o.install(broken, hash(broken)); e == nil {
			t.Fatal("unsafe entry", bad)
		}
	}
	if _, err := os.Stat(o.destination()); !os.IsNotExist(err) {
		t.Fatal("partial installation")
	}
	if _, err := os.Stat(o.settings); !os.IsNotExist(err) {
		t.Fatal("unexpected settings")
	}
}

func TestSetupWindowAndShortcut(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev, old, bytesBefore, shaBefore, appBefore := ui, wizard, setupPayload, setupDigest, setupApplicationHash
	defer func() {
		ui, wizard, setupPayload, setupDigest, setupApplicationHash = prev, old, bytesBefore, shaBefore, appBefore
	}()
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	setupPayload = packageForTest(t, "")
	setupDigest = hash(setupPayload)
	setupApplicationHash = hash([]byte("MZ-fake-test-only"))
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		t.Fatal("shell initialization failed")
	}
	defer ole.NewProc("CoUninitialize").Call()
	ui.ready = false
	ui.busy = false
	ui.dpi = 96
	ui.inst, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	ui.brush = createTestBrush(night)
	ui.white = createTestBrush(surface)
	name := u16("ReviveHiddenSetupCheck")
	wc := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Proc: syscall.NewCallback(setupProc), Instance: ui.inst, Background: ui.brush, Name: name}
	if x, _, e := registerClass.Call(uintptr(unsafe.Pointer(&wc))); x == 0 {
		t.Fatal(e)
	}
	defer user32.NewProc("UnregisterClassW").Call(ptr(name), ui.inst)
	h, _, err := createWindow.Call(0, ptr(name), ptr(u16("Setup")), 0x00ca0000|wsClipChildren, 0, 0, 718, 570, 0, 0, ui.inst, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer func() {
		destroyWindow.Call(h)
		for _, obj := range []uintptr{ui.brush, ui.white, ui.baseFont, ui.smallFont, ui.titleFont, ui.actionFont} {
			deleteObject.Call(obj)
		}
	}()
	if textOf(ui.labels["setupHeading"]) != "Install "+productName || !strings.Contains(textOf(ui.labels["setupIntro"]), tagline) {
		t.Fatal("branding")
	}
	parent := t.TempDir()
	out := t.TempDir()
	setText(ui.controls[idInstallParent], parent)
	setText(ui.controls[idInstallOutput], out)
	checkToggle(idInstallLink, false)
	if toggled(idInstallLink) {
		t.Fatal("unexpected desktop access")
	}
	setupCommand(idInstallGo, 0)
	if wizard.installed != filepath.Join(parent, productName, version, applicationFile) || textOf(ui.controls[idInstallGo]) != "Open Revive AI" {
		t.Fatal(wizard.installed)
	}
	desktop := t.TempDir()
	if e := installLink(wizard.installed, desktop); e != nil {
		t.Fatal(e)
	}
	shortcut := filepath.Join(desktop, productName+".lnk")
	before := read(t, shortcut)
	if e := installLink(wizard.installed, desktop); e == nil || len(before) == 0 || !bytes.Equal(before, read(t, shortcut)) {
		t.Fatal("replaced existing shortcut")
	}
}
