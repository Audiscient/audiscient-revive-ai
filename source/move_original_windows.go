//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Rename the checked handle itself, with no replacement and no cross-volume
// fallback. Hold off writers and other renames through the whole operation.
func moveVerifiedOriginal(src, dst string, r repairItem) error {
	if _, e := safeExisting(src, false); e != nil {
		return e
	}
	const accessDelete = 0x10000
	h, e := syscall.CreateFile(u16(src), syscall.GENERIC_READ|accessDelete, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(h), src)
	if f == nil {
		syscall.CloseHandle(h)
		return errors.New("Cannot guard original")
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 {
		return errors.New("Linked or unverified file")
	}
	st, e := f.Stat()
	if e != nil || st.Size() != r.OldSize || !identityMatches(src, st) {
		return errors.New("File identity changed")
	}
	data, e := io.ReadAll(io.LimitReader(f, maxFile+1))
	if e != nil || hash(data) != r.OldHash {
		return errors.New("File changed since backup")
	}
	if _, e = safeExisting(filepath.Dir(dst), true); e != nil {
		return e
	}
	if r.Kind == "SQLite" {
		if e = dbIdle(src); e != nil {
			return e
		}
	}
	if e = checkCodexClosed(); e != nil {
		return e
	}
	name, e := syscall.UTF16FromString(dst)
	if e != nil {
		return e
	}
	type renameInfo struct {
		flags  uint32
		root   uintptr
		length uint32
		chars  [32768]uint16
	}
	var ri renameInfo
	if len(name) > len(ri.chars) {
		return errors.New("Safety path is too long")
	}
	ri.length = uint32((len(name) - 1) * 2)
	copy(ri.chars[:], name)
	ok, _, err := kernel.NewProc("SetFileInformationByHandle").Call(uintptr(h), 3, uintptr(unsafe.Pointer(&ri)), unsafe.Offsetof(ri.chars)+uintptr(len(name)*2))
	if ok == 0 {
		return err
	}
	return nil
}
