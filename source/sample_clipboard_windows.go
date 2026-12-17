//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func clipboardUTF16(s string) ([]byte, error) {
	chars, e := syscall.UTF16FromString(s)
	if e != nil {
		return nil, e
	}
	data := make([]byte, 2*len(chars))
	for i, c := range chars {
		binary.LittleEndian.PutUint16(data[2*i:], c)
	}
	return data, nil
}

// Encode only the reviewed text or its verified separate attachment.
func sampleClipboardData(d reviewDraft, path string) (file, text []byte, err error) {
	if !d.matches(path) {
		return nil, nil, errors.New("Sample changed. Check the file again")
	}
	text, err = clipboardUTF16(d.text)
	if err != nil || path == "" {
		return
	}
	name, e := clipboardUTF16(path)
	if e != nil {
		return nil, nil, e
	}
	// DROPFILES (20 bytes), one UTF-16 path, double NUL terminator.
	file = make([]byte, 20+len(name)+2)
	binary.LittleEndian.PutUint32(file, 20)
	binary.LittleEndian.PutUint32(file[16:], 1)
	copy(file[20:], name)
	return
}

// Go owns the input. The new global block belongs to the caller until
// SetClipboardData succeeds. Only the locked address is used during the copy.
func clipboardBlock(data []byte) (uintptr, error) {
	if len(data) == 0 {
		return 0, errors.New("Empty clipboard data")
	}
	n := uintptr(len(data))
	mem, _, _ := kernel.NewProc("GlobalAlloc").Call(0x42, n) // GHND
	if mem == 0 {
		return 0, errors.New("Clipboard allocation failed")
	}
	keep := false
	defer func() {
		if !keep {
			kernel.NewProc("GlobalFree").Call(mem)
		}
	}()
	capacity, _, _ := kernel.NewProc("GlobalSize").Call(mem)
	if capacity < n {
		return 0, errors.New("Clipboard buffer is too small")
	}
	addr, _, _ := kernel.NewProc("GlobalLock").Call(mem)
	if addr == 0 {
		return 0, errors.New("Clipboard lock failed")
	}
	valid := nativeSpan(addr, n, 1, true)
	if valid {
		moveNative.Call(addr, uintptr(unsafe.Pointer(&data[0])), n)
	}
	// A final successful unlock returns zero with NO_ERROR.
	stillLocked, _, unlockErr := kernel.NewProc("GlobalUnlock").Call(mem)
	if !valid || stillLocked != 0 || unlockErr != syscall.Errno(0) {
		return 0, errors.New("Could not finish the clipboard copy")
	}
	keep = true
	return mem, nil
}

func offerChatFormat(id uintptr, data []byte) bool {
	if id == 0 {
		return false
	}
	mem, err := clipboardBlock(data)
	if err != nil {
		return false
	}
	if ok, _, _ := user32.NewProc("SetClipboardData").Call(id, mem); ok != 0 {
		return true
	}
	kernel.NewProc("GlobalFree").Call(mem)
	return false
}
func chatClipboardSequence() uintptr {
	v, _, _ := user32.NewProc("GetClipboardSequenceNumber").Call()
	return v
}

// A clipboard format represents an alternative, not a second paste.
// Never publish CF_UNICODETEXT and CF_HDROP in the same operation.
type draftPart uint8

const (
	promptPart draftPart = iota
	filePart
)

func partBytes(d reviewDraft, path string, part draftPart) (uintptr, []byte, error) {
	if part == promptPart && len(d.text) > 0 && len(d.text) <= 48000 {
		_, text, e := sampleClipboardData(reviewDraft{text: d.text}, "")
		return 13, text, e
	}
	if part == filePart && d.filename != "" && path != "" {
		file, _, e := sampleClipboardData(d, path)
		return 15, file, e
	}
	return 0, nil, errors.New("No approved clipboard content")
}

func publishChatPart(d reviewDraft, path string, part draftPart, required uintptr) (uintptr, error) {
	id, data, err := partBytes(d, path, part)
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	open := user32.NewProc("OpenClipboard")
	for i := 0; ; i++ {
		if ok, _, _ := open.Call(ui.hwnd); ok != 0 {
			break
		}
		if i == 6 {
			return 0, errors.New("Clipboard busy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	closeClipboard := user32.NewProc("CloseClipboard")
	closed := false
	defer func() {
		if !closed {
			closeClipboard.Call()
		}
	}()
	if required != 0 && (chatClipboardSequence() != required || !ownChatClipboard()) {
		return 0, errors.New("Clipboard changed")
	}
	empty := user32.NewProc("EmptyClipboard")
	if ok, _, _ := empty.Call(); ok == 0 {
		return 0, errors.New("Clipboard not available")
	}
	for _, n := range []string{"ExcludeClipboardContentFromMonitorProcessing", "CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"} {
		format, _, _ := user32.NewProc("RegisterClipboardFormatW").Call(ptr(u16(n)))
		if !offerChatFormat(format, make([]byte, 4)) {
			empty.Call()
			return 0, errors.New("Could not request a private clipboard")
		}
	}
	if !offerChatFormat(id, data) {
		empty.Call()
		return 0, errors.New("Could not prepare the clipboard")
	}
	ok, _, _ := closeClipboard.Call()
	closed = ok != 0
	seq := chatClipboardSequence()
	if !closed || !ownChatClipboard() || seq == 0 {
		return 0, errors.New("Clipboard changed")
	}
	return seq, nil
}
func ownChatClipboard() bool {
	owner, _, _ := user32.NewProc("GetClipboardOwner").Call()
	return owner != 0 && owner == ui.hwnd
}
