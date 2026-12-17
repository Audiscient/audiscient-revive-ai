//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var replaceFile = kernel.NewProc("ReplaceFileW")
var moveFile = kernel.NewProc("MoveFileExW")

func u16(s string) *uint16  { p, _ := syscall.UTF16PtrFromString(s); return p }
func ptr(p *uint16) uintptr { return uintptr(unsafe.Pointer(p)) }
func isLink(p string, st os.FileInfo) bool {
	// Query the same unlinked object even on systems with the old
	// Win32 path limit. Do not normalize a device namespace or a relative path.
	if len(p) >= 240 && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.HasPrefix(p, `\\`) {
		p = `\\?\` + p
	}
	a, e := syscall.GetFileAttributes(u16(p))
	return e != nil || a&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || st.Mode()&os.ModeSymlink != 0
}
func checkCodexClosed() error {
	h, e := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return fmt.Errorf("Cannot check running processes: %w", e)
	}
	defer syscall.CloseHandle(h)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	e = syscall.Process32First(h, &pe)
	for e == nil {
		n := strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:]))
		switch n {
		case "codex.exe", "codex-cli.exe", "codex-app.exe", "codex-app-server.exe", "codex-desktop.exe", "chatgpt.exe":
			return fmt.Errorf("Close %s before changing a live file", n)
		}
		e = syscall.Process32Next(h, &pe)
	}
	if e != syscall.ERROR_NO_MORE_FILES {
		return fmt.Errorf("Process check failed: %w", e)
	}
	return nil
}
func platformLive(p string, original, replacement []byte, action string) (string, error) {
	// Keep an open read handle denying new writers through the rename/replace. Existing writers cause refusal.
	st, e := safeExisting(p, false)
	if e != nil {
		return "", e
	}
	h, e := syscall.CreateFile(u16(p), syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return "", fmt.Errorf("Cannot exclusively guard source against writers: %w", e)
	}
	f := os.NewFile(uintptr(h), p)
	if f == nil {
		syscall.CloseHandle(h)
		return "", errors.New("Cannot open guarded source")
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !identityMatches(p, a) || st.Size() != a.Size() || !st.ModTime().Equal(a.ModTime()) {
		return "", errors.New("Source identity changed")
	}
	b, e := io.ReadAll(io.LimitReader(f, maxFile+1))
	if e != nil || hash(b) != hash(original) {
		return "", errors.New("Source changed after backup")
	}
	if e := checkCodexClosed(); e != nil {
		return "", e
	}
	// Unique names in the same directory; existing destination cannot be overwritten by quarantine.
	token, e := os.CreateTemp(filepath.Dir(p), ".codex-recovery-*.stage")
	if e != nil {
		return "", e
	}
	stage := token.Name()
	if e = token.Close(); e != nil {
		return "", e
	}
	defer os.Remove(stage)
	local := stage + ".original.bak"
	if _, e := os.Lstat(local); !os.IsNotExist(e) {
		return "", errors.New("Unexpected local backup collision")
	}
	if !identityMatches(p, a) {
		return "", errors.New("Live path identity changed")
	}
	if action == "ISOLATE" {
		r, _, err := moveFile.Call(ptr(u16(p)), ptr(u16(local)), 8 /* MOVEFILE_WRITE_THROUGH */)
		if r == 0 {
			return "", err
		}
		return local, nil
	}
	if e := os.WriteFile(stage, replacement, 0600); e != nil {
		return "", e
	}
	sf, e := os.OpenFile(stage, os.O_RDWR, 0)
	if e != nil {
		return "", e
	}
	e = sf.Sync()
	sf.Close()
	if e != nil {
		return "", e
	}
	v, e := os.ReadFile(stage)
	if e != nil || hash(v) != hash(replacement) {
		return "", errors.New("Staged replacement failed verification")
	}
	_, e = safeExisting(p, false)
	if e != nil {
		return "", e
	}
	if !identityMatches(p, a) {
		return "", errors.New("Live path identity changed")
	}
	if checkKind(filepath.Base(p)) == "SQLite" {
		if err := dbIdle(p); err != nil {
			return "", err
		}
	}
	r, _, err := replaceFile.Call(ptr(u16(p)), ptr(u16(stage)), ptr(u16(local)), 0, 0, 0)
	if r == 0 {
		return "", err
	}
	return local, nil
}

// os.SameFile on a path-based Windows FileInfo can reopen the path without
// sharing, which conflicts with an existing reader. Compare two handle-based
// snapshots using an attribute-only handle that explicitly permits sharing.
func identityMatches(p string, a os.FileInfo) bool {
	// CreateFileW needs BACKUP_SEMANTICS to open a directory handle. Check
	// the exact object type on both sides and keep reparse checks intact.
	flags := uint32(syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if a.IsDir() {
		flags |= syscall.FILE_FLAG_BACKUP_SEMANTICS
	} else if !a.Mode().IsRegular() {
		return false
	}
	h, e := syscall.CreateFile(u16(p), 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, flags, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(h), p)
	if f == nil {
		syscall.CloseHandle(h)
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Mode().Type() != a.Mode().Type() || isLink(p, st) {
		return false
	}
	return os.SameFile(st, a)
}
func replaceStored(stage, dst string, exists bool) error {
	flags := uintptr(8)
	if exists {
		flags |= 1
	}
	r, _, e := moveFile.Call(ptr(u16(stage)), ptr(u16(dst)), flags)
	if r == 0 {
		return e
	}
	return nil
}
