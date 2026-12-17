//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func selectedPath() (string, Finding, error) {
	if ui.busy || !rootMatches() {
		return "", Finding{}, errors.New("Run a scan of the current folder first")
	}
	f, _ := selected()
	if f == nil {
		return "", Finding{}, errors.New("Select a state file first")
	}
	p, _, e := statePath(ui.scan.Root, f.Relative)
	return p, *f, e
}

// Explorer is given actual filesystem PIDLs; never invoke a shell command
// line containing user-controlled filenames. The item is selected, not run.
func revealFile(p string) error {
	parse := shell.NewProc("SHParseDisplayName")
	free := ole.NewProc("CoTaskMemFree")
	var parent, item uintptr
	hr, _, _ := parse.Call(ptr(u16(filepath.Dir(p))), 0, uintptr(unsafe.Pointer(&parent)), 0, 0)
	if int32(hr) < 0 || parent == 0 {
		return fmt.Errorf("Explorer could not locate folder (0x%08X)", uint32(hr))
	}
	defer free.Call(parent)
	hr, _, _ = parse.Call(ptr(u16(p)), 0, uintptr(unsafe.Pointer(&item)), 0, 0)
	if int32(hr) < 0 || item == 0 {
		return fmt.Errorf("Explorer could not locate file (0x%08X)", uint32(hr))
	}
	defer free.Call(item)
	child, _, _ := shell.NewProc("ILFindLastID").Call(item)
	if child == 0 {
		return errors.New("Explorer could not select file")
	}
	hr, _, _ = shell.NewProc("SHOpenFolderAndSelectItems").Call(parent, 1, uintptr(unsafe.Pointer(&child)), 0)
	if int32(hr) < 0 {
		return fmt.Errorf("Explorer selection failed (0x%08X)", uint32(hr))
	}
	return nil
}
func openFolder(p string) error {
	r, _, _ := shell.NewProc("ShellExecuteW").Call(ui.hwnd, ptr(u16("open")), ptr(u16(p)), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("Windows could not open folder (code %d)", r)
	}
	return nil
}
func copyPath(p string) error {
	v, e := syscall.UTF16FromString(p)
	if e != nil {
		return e
	}
	open := user32.NewProc("OpenClipboard")
	close := user32.NewProc("CloseClipboard")
	r, _, e := open.Call(ui.hwnd)
	if r == 0 {
		return fmt.Errorf("Clipboard unavailable: %w", e)
	}
	defer close.Call()
	h, _, e := kernel.NewProc("GlobalAlloc").Call(2, uintptr(len(v)*2))
	if h == 0 {
		return fmt.Errorf("Clipboard allocation failed: %w", e)
	}
	owned := true
	defer func() {
		if owned {
			kernel.NewProc("GlobalFree").Call(h)
		}
	}()
	pMem, _, e := kernel.NewProc("GlobalLock").Call(h)
	if pMem == 0 {
		return fmt.Errorf("Clipboard lock failed: %w", e)
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(pMem)), len(v)), v)
	kernel.NewProc("GlobalUnlock").Call(h)
	r, _, e = user32.NewProc("EmptyClipboard").Call()
	if r == 0 {
		return fmt.Errorf("Could not clear clipboard: %w", e)
	}
	r, _, e = user32.NewProc("SetClipboardData").Call(13, h)
	if r == 0 {
		return fmt.Errorf("Could not copy path: %w", e)
	}
	owned = false
	return nil
}
func executable(p string, allowed ...string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	match := false
	for _, name := range allowed {
		if strings.EqualFold(filepath.Base(p), name) {
			match = true
		}
	}
	if !match {
		return false
	}
	st, e := os.Stat(p)
	return e == nil && st.Mode().IsRegular()
}
func registryApp(name string) string {
	key := u16(`SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\` + name)
	for _, hive := range []syscall.Handle{syscall.HKEY_CURRENT_USER, syscall.HKEY_LOCAL_MACHINE} {
		for _, view := range []uint32{0, 0x0200, 0x0100} {
			var h syscall.Handle
			if syscall.RegOpenKeyEx(hive, key, 0, syscall.KEY_READ|view, &h) != nil {
				continue
			}
			var buf [32768]uint16
			n := uint32(len(buf) * 2)
			var typ uint32
			e := syscall.RegQueryValueEx(h, nil, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n)
			syscall.RegCloseKey(h)
			if e == nil && (typ == syscall.REG_SZ || typ == syscall.REG_EXPAND_SZ) {
				p := strings.Trim(syscall.UTF16ToString(buf[:]), `"`)
				if typ == syscall.REG_EXPAND_SZ {
					var dst [32768]uint16
					sz, _, _ := kernel.NewProc("ExpandEnvironmentStringsW").Call(ptr(u16(p)), uintptr(unsafe.Pointer(&dst[0])), uintptr(len(dst)))
					if sz == 0 || sz > uintptr(len(dst)) {
						continue
					}
					p = syscall.UTF16ToString(dst[:])
				}
				if executable(p, name) {
					return p
				}
			}
		}
	}
	return ""
}
func editorNames(id int) []string {
	if id == idVSCode {
		return []string{"Code.exe", "Code - Insiders.exe"}
	}
	return []string{"devenv.exe"}
}
func detectEditor(id int) string {
	names := editorNames(id)
	for _, n := range names {
		if p := registryApp(n); p != "" {
			return p
		}
	}
	if id == idVSCode {
		for _, base := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles(x86)")} {
			if !filepath.IsAbs(base) {
				continue
			}
			for _, sub := range []string{"Programs", ""} {
				for _, dir := range []string{"Microsoft VS Code", "Microsoft VS Code Insiders"} {
					for _, name := range names {
						p := filepath.Join(base, sub, dir, name)
						if executable(p, names...) {
							return p
						}
					}
				}
			}
		}
	} else {
		for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432")} {
			if !filepath.IsAbs(base) {
				continue
			}
			where := filepath.Join(base, "Microsoft Visual Studio", "Installer", "vswhere.exe")
			if !executable(where, "vswhere.exe") {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			cmd := exec.CommandContext(ctx, where, "-products", "*", "-prerelease", "-format", "json", "-utf8")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
			b, e := cmd.Output()
			cancel()
			if e != nil {
				continue
			}
			var list []struct {
				InstallationPath string `json:"installationPath"`
			}
			if json.Unmarshal(b, &list) != nil {
				continue
			}
			for _, i := range list {
				p := filepath.Join(i.InstallationPath, "Common7", "IDE", "devenv.exe")
				if executable(p, names...) {
					return p
				}
			}
		}
	}
	return ""
}

// Standard native file chooser for portable or custom editor installations.
type openFileName struct {
	Size                         uint32
	Owner, Instance              uintptr
	Filter, CustomFilter         *uint16
	MaxCustomFilter, FilterIndex uint32
	File                         *uint16
	MaxFile                      uint32
	FileTitle                    *uint16
	MaxFileTitle                 uint32
	InitialDir, Title            *uint16
	Flags                        uint32
	FileOffset, FileExtension    uint16
	DefExt                       *uint16
	CustData, Hook               uintptr
	TemplateName                 *uint16
	Reserved                     uintptr
	Reserved2, FlagsEx           uint32
}

func chooseEditor(id int) string {
	var buf [32768]uint16
	filter := []uint16{}
	for _, s := range []string{"Editor executable (*.exe)", "*.exe", ""} {
		v, _ := syscall.UTF16FromString(s)
		filter = append(filter, v...)
	}
	ofn := openFileName{Size: uint32(unsafe.Sizeof(openFileName{})), Owner: ui.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16("Locate " + strings.Join(editorNames(id), " or ")), Flags: 0x1000 | 0x800 | 0x8 | 0x80000 | 0x4}
	r, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return ""
	}
	p := syscall.UTF16ToString(buf[:])
	if !executable(p, editorNames(id)...) {
		notify("Invalid editor", "Select "+strings.Join(editorNames(id), " or ")+".", 0x30)
		return ""
	}
	return p
}
func editorLaunch(p, editor string, id int) error {
	if !executable(editor, editorNames(id)...) {
		return errors.New("Editor executable is no longer available")
	}
	args := []string{"--reuse-window", p}
	if id == idVisualStudio {
		args = []string{"/Edit", p}
	}
	cmd := exec.Command(editor, args...)
	cmd.Dir = filepath.Dir(editor) // do not use the data directory as working directory
	if e := cmd.Start(); e != nil {
		return e
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
func beginView() {
	_, f, e := selectedPath()
	if e != nil {
		notify("Cannot view", e.Error(), 0x30)
		return
	}
	s := ui.scan
	begin("Opening read-only text snapshot...")
	go func() { v, e := loadTextView(s, f); emit(event{kind: "view", view: v, err: e}) }()
}
func beginEditor(id int) {
	p, f, e := selectedPath()
	if e != nil {
		notify("Cannot open editor", e.Error(), 0x30)
		return
	}

	label := "Visual Studio Code"
	if id == idVisualStudio {
		label = "Visual Studio"
	}
	if notify("Open original in "+label, "Open this ORIGINAL state file in "+label+"?\n\n"+p+"\n\nThe external editor may modify or sync this file. Do not save changes while Codex is running. Use the built-in read-only viewer if you only need to inspect it. Rescan after any edits.", 0x4|0x30|0x100) != 6 {
		return
	}
	// Close any previous live-operation authorization after handing a file to an editor.
	setText(ui.controls[idConfirm], "")
	sendMessage.Call(ui.controls[idClosed], 0xf1, 0, 0)
	s := ui.scan
	editor := ui.editors[id]
	begin("Checking file path and finding " + label + "...")
	go func() {
		file, _, e := openChecked(s.Root, f.Relative)
		if e == nil {
			prefix, er := prefixOf(file)
			file.Close()
			if er != nil {
				e = er
			} else if mediaHeader(prefix) {
				e = errBinary
			}
		}
		if e == nil && !executable(editor, editorNames(id)...) {
			editor = detectEditor(id)
		}
		emit(event{kind: "editor", path: p, editor: editor, editorID: id, source: f, err: e})
	}()
}
func finishEditor(e event) {
	editor := e.editor
	if editor == "" {
		if notify("Editor not found", "The editor was not found in its usual install locations. Locate the installed executable manually?", 0x4|0x20|0x100) != 6 {
			status("Editor launch canceled.")
			return
		}
		editor = chooseEditor(e.editorID)
		if editor == "" {
			status("Editor launch canceled.")
			return
		}
	}
	// A final path check guards against obvious changes while the chooser was open.
	// The editor itself is an external application: it cannot be kept read-only here.
	p, _, err := statePath(ui.scan.Root, e.source.Relative)
	if err == nil && p != e.path {
		err = errors.New("Selected path changed")
	}
	if err == nil {
		err = editorLaunch(p, editor, e.editorID)
	}
	if err != nil {
		notify("Editor launch failed", err.Error(), 0x30)
		status("Editor launch failed.")
		return
	}
	ui.editors[e.editorID] = editor
	status("Original opened in editor. Rescan before recovery if you edit it.")
}
