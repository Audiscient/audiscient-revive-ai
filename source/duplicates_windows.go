//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"syscall"
	"unsafe"
)

// Delete only the same file handle whose contents were verified. This never
// walks directories, follows links or acts on arbitrary files in the folder.
func removeDuplicate(path, expected string, size int64) error {
	if _, e := safeExisting(path, false); e != nil {
		return e
	}
	const deleteAccess = 0x10000
	h, e := syscall.CreateFile(u16(path), syscall.GENERIC_READ|deleteAccess, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(h), path)
	if f == nil {
		syscall.CloseHandle(h)
		return errors.New("Duplicate handle unavailable")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !identityMatches(path, st) || st.Size() != size {
		return errors.New("Duplicate file changed")
	}
	dig := sha256.New()
	n, e := io.Copy(dig, f)
	if e != nil || n != size || hex.EncodeToString(dig.Sum(nil)) != expected || !identityMatches(path, st) {
		return errors.New("Duplicate content changed")
	}
	remove := uint32(1)
	ok, _, er := kernel.NewProc("SetFileInformationByHandle").Call(uintptr(h), 4, uintptr(unsafe.Pointer(&remove)), 4)
	if ok == 0 {
		return er
	}
	return nil
}
