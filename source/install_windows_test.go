//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"errors"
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
	files := map[string]string{applicationFile: "MZ-fake-test-only", "MANUAL.txt": productName, "LICENSE": "license", "RUNTIME.txt": "built in", "Verify-Offline.cmd": "echo check", "demo/example.txt": "example"}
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
	defer unregisterTestWindow(t, name, ui.inst)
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
	originalPicker := browseBackup
	defer func() { browseBackup = originalPicker }()
	chosen := filepath.Join(t.TempDir(), copiesDirectory)
	if err := os.MkdirAll(chosen, 0700); err != nil {
		t.Fatal(err)
	}
	browseBackup = func(title, initial string) string { return chosen }
	setupCommand(idChooseOutput, 0)
	if textOf(ui.controls[idInstallOutput]) != filepath.Dir(chosen) || !strings.Contains(textOf(ui.labels["status"]), "parent") {
		t.Fatal("picker did not show parent")
	}
	oldVersion := wizard.options.destination()
	if err := os.MkdirAll(oldVersion, 0700); err != nil {
		t.Fatal(err)
	}
	setupCommand(idInstallSuggest, 0)
	if !strings.Contains(textOf(ui.labels["setupLocation"]), version+" (2)") || wizard.options.alternate != 2 {
		t.Fatal("fresh version not previewed")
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

// Model an upgrade with an old, managed backup subfolder saved as the
// destination and a pre-existing version directory. No user path is used.
func testSetupProfile(t *testing.T) installOptions {
	t.Helper()
	base := t.TempDir()
	t.Setenv("USERPROFILE", base)
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "Local"))
	t.Setenv("CODEX_HOME", filepath.Join(base, ".codex"))
	o, err := setupChoices()
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSetupSuggestionsPreserveExistingFolders(t *testing.T) {
	o := testSetupProfile(t)
	old := put(t, o.destination(), "keep.txt", []byte("existing installation"))
	saved := initialPreferences()
	saved.Out = filepath.Join(o.output, copiesDirectory)
	backup := put(t, saved.Out, "keep.txt", []byte("prior backup"))
	if _, err := savePreferences(o.settings, o.expected, saved); err != nil {
		t.Fatal(err)
	}
	o, err := setupChoices()
	if err != nil {
		t.Fatal(err)
	}
	if err = o.validate(); err == nil || !strings.Contains(err.Error(), "Backup folder") || !strings.Contains(err.Error(), "parent") {
		t.Fatal(err)
	}
	before := read(t, o.settings)
	q, err := o.suggestedFolders()
	if err != nil || q.alternate != 2 || !strings.HasSuffix(q.destination(), " (2)") {
		t.Fatal(q, err)
	}
	if !bytes.Equal(before, read(t, o.settings)) {
		t.Fatal("suggestion changed preferences")
	}
	for _, p := range []string{q.destination(), q.output} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("preview created a folder", e)
		}
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.validate(); !errors.Is(err, errSetupOccupied) {
		t.Fatal(err)
	}
	q, err = q.suggestedFolders()
	if err != nil || q.alternate != 3 {
		t.Fatal(q, err)
	}
	data := packageForTest(t, "")
	exe, err := q.install(data, hash(data))
	if err != nil || exe != filepath.Join(q.destination(), applicationFile) {
		t.Fatal(exe, err)
	}
	if string(read(t, old)) != "existing installation" || string(read(t, backup)) != "prior backup" {
		t.Fatal("old files modified")
	}
	if _, err = q.install(data, hash(data)); err == nil {
		t.Fatal("installed twice into same directory")
	}
}

func TestSetupExplainsBlockedPaths(t *testing.T) {
	o := testSetupProfile(t)
	base := os.Getenv("USERPROFILE")
	for _, tc := range []struct{ p, reason string }{
		{filepath.Join(base, ".CoDeX", "nested"), ".codex"},
		{filepath.Join(base, "sub", "CodexRecovery-store", "old"), "parent"},
		{filepath.Join(base, "sub", "bad?name"), "Windows cannot use"},
		{filepath.Join(base, "sub", "NUL"), "Windows cannot use"},
		{filepath.Join(base, "sub", "target."), "Windows cannot use"},
	} {
		q := o
		q.output = tc.p
		if err := q.validate(); err == nil || !strings.Contains(err.Error(), "Backup folder") || !strings.Contains(err.Error(), tc.reason) {
			t.Fatal(tc.p, err)
		}
	}
	block := put(t, o.parent, productName, []byte("file"))
	if err := o.validate(); err == nil || !strings.Contains(err.Error(), "App folder") || errors.Is(err, errSetupOccupied) {
		t.Fatal(err)
	}
	q, err := o.suggestedFolders()
	if err != nil || q.parent == o.parent || string(read(t, block)) != "file" {
		t.Fatal(q, err)
	}
}

func TestSetupBackupPickerAndManagedFolders(t *testing.T) {
	o := testSetupProfile(t)
	for _, n := range []string{copiesDirectory, "CodexRecovery-store"} {
		p := filepath.Join(o.output, n)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		parent, note := setupBackupSelection(p)
		if parent != o.output || !strings.Contains(note, "parent") {
			t.Fatal(parent, note)
		}
		q := o
		q.output = p
		if err := q.validate(); err == nil {
			t.Fatal("silently broadened a saved or typed selection")
		}
		q.output = filepath.Join(p, "run")
		if err := q.validate(); err == nil {
			t.Fatal("nested destination allowed")
		}
	}
	root := filepath.VolumeName(o.parent) + string(filepath.Separator)
	if path, _ := setupBackupSelection(root); path != filepath.Join(root, "Revive AI Backups") {
		t.Fatal(path)
	}
	if path, note := setupBackupSelection(""); path != "" || note != "" {
		t.Fatal("changed cancelled picker")
	}
}

func TestSetupSuggestedFoldersRespectSources(t *testing.T) {
	o := testSetupProfile(t)
	p := initialPreferences()
	p.Root = filepath.Join(os.Getenv("USERPROFILE"), "Documents")
	p.Project = filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")
	p.Earlier = filepath.Join(os.Getenv("USERPROFILE"), "Revive AI Backups")
	if _, err := savePreferences(o.settings, o.expected, p); err != nil {
		t.Fatal(err)
	}
	o, err := setupChoices()
	if err != nil {
		t.Fatal(err)
	}
	q, err := o.suggestedFolders()
	if err != nil || within(q.destination(), p.Project) || within(q.output, p.Earlier) || within(q.output, p.Root) {
		t.Fatal(q, err)
	}
	t.Setenv("CODEX_HOME", os.Getenv("USERPROFILE"))
	if _, err = o.suggestedFolders(); err == nil {
		t.Fatal("suggestions used a protected location")
	}
	for _, path := range []string{p.Root, p.Project, p.Earlier, q.destination(), q.output} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("created an unrequested folder", path)
		}
	}
}
