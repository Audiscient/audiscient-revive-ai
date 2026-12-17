//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// A kernel-owned lock disappears if our process dies. Fail closed on an
// existing file (including a legacy lock). Never unlink an unknown lock.
func storeLock(dir string) (func(), error) {
	p, e := syscall.UTF16PtrFromString(filepath.Join(dir, ".lock"))
	if e != nil {
		return nil, e
	}
	const deleteAccess = 0x10000
	const deleteOnClose = 0x04000000
	h, e := syscall.CreateFile(p, syscall.GENERIC_WRITE|deleteAccess, 0, nil, syscall.CREATE_NEW, deleteOnClose|0x100, 0)
	if e != nil {
		return nil, fmt.Errorf("Backup store locked or unavailable. Close other instances and check access: %w", e)
	}
	return func() { syscall.CloseHandle(h) }, nil
}

type undoBlob struct {
	Size uint32
	Data *byte
}

// DPAPI protects the restore receipt in the current Windows user's context.
// No plaintext fallback. This is not a security boundary against the user.
func protectHistory(data []byte, seal bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxHistory {
		return nil, errors.New("Invalid restore receipt size")
	}
	name := "CryptUnprotectData"
	if seal {
		name = "CryptProtectData"
	}
	crypt := syscall.NewLazyDLL("crypt32.dll").NewProc(name)
	if err := crypt.Find(); err != nil {
		return nil, err
	}
	input := undoBlob{uint32(len(data)), &data[0]}
	var output undoBlob
	const uiForbidden = 1
	ok, _, err := crypt.Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, uiForbidden, uintptr(unsafe.Pointer(&output)))
	runtime.KeepAlive(data)
	if ok == 0 {
		return nil, fmt.Errorf("Windows could not verify the restore receipt: %w", err)
	}
	if output.Data == nil {
		return nil, errors.New("Missing restore receipt")
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(output.Data)))
	if output.Size == 0 || output.Size > maxHistory {
		return nil, errors.New("Restore receipt too large")
	}
	return append([]byte(nil), unsafe.Slice(output.Data, output.Size)...), nil
}
