//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

// Use the Explorer folder picker for backups. The address bar accepts a
// pasted folder path. Do not use the file picker or require an app receipt.
func newBackupDialog(title, initial string) *winObject {
	dlg := createWinObject("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}", "{D57C7288-D4AD-4768-BE02-9D969532D960}", 1)
	if dlg == nil {
		return nil
	}
	const (
		folders      = 0x20
		fileSystem   = 0x40
		noChangeDir  = 0x8
		existingPath = 0x800
		noLinks      = 0x100000
		private      = 0x2000000
		showHidden   = 0x10000000
	)
	var options uint32
	if !dlg.call(10, uintptr(unsafe.Pointer(&options))) ||
		!dlg.call(9, uintptr(options|folders|fileSystem|noChangeDir|existingPath|noLinks|private|showHidden)) ||
		!dlg.call(17, ptr(u16(title))) || !dlg.call(18, ptr(u16("Select folder"))) {
		dlg.release()
		return nil
	}
	if initial != "" {
		if dir, err := safeRoot(initial); err == nil {
			iid := chatGUID("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
			var item *winObject
			hr, _, _ := shell.NewProc("SHCreateItemFromParsingName").Call(ptr(u16(dir)), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&item)))
			if int32(hr) >= 0 && item != nil {
				dlg.call(12, uintptr(unsafe.Pointer(item)))
				item.release()
			}
		}
	}
	return dlg
}
func shellFolderPath(item *winObject) string {
	var name *uint16
	const fileSystemPath = 0x80058000
	if item == nil || !item.call(5, fileSystemPath, uintptr(unsafe.Pointer(&name))) || name == nil {
		return ""
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	n, _, _ := kernel.NewProc("lstrlenW").Call(uintptr(unsafe.Pointer(name)))
	if n == 0 || n >= 32768 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(name, int(n)))
}

var browseBackup = explorerBackupFolder

func explorerBackupFolder(title, initial string) string {
	dlg := newBackupDialog(title, initial)
	if dlg != nil {
		defer dlg.release()
		hr, _, _ := syscall.SyscallN(dlg.vtable[3], uintptr(unsafe.Pointer(dlg)), ui.hwnd)
		runtime.KeepAlive(dlg)
		if uint32(hr) == 0x800704c7 {
			return ""
		} // Cancel
		var item *winObject
		if int32(hr) >= 0 && dlg.call(20, uintptr(unsafe.Pointer(&item))) && item != nil {
			defer item.release()
			if p := shellFolderPath(item); p != "" {
				return p
			}
		}
	}
	return browse(title)
}
