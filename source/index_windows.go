//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const offlineAttribute = 0x1000

var indexVolumeInfo = kernel.NewProc("GetVolumeInformationByHandleW")
var indexBasicInfo = kernel.NewProc("GetFileInformationByHandleEx")

// LastWriteTime alone misses same-size edits that restore the old date.
// FileBasicInfo also provides the filesystem's separate ChangeTime.
// Deny concurrent writers and reject links, multiple names and missing IDs.
func indexIdentity(path string) (fileStamp, bool) {
	var stamp fileStamp
	h, e := syscall.CreateFile(u16(path), syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return stamp, false
	}
	defer syscall.CloseHandle(h)
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 || info.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY|offlineAttribute) != 0 || info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return stamp, false
	}
	// FAT-family timestamps may be coarse and can lose change-time information.
	if indexVolumeInfo.Find() != nil {
		return stamp, false
	}
	var fs [32]uint16
	ok, _, _ := indexVolumeInfo.Call(uintptr(h), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
	if ok == 0 || syscall.UTF16ToString(fs[:]) != "NTFS" {
		return stamp, false
	}
	var basic struct {
		Created, Access, Write, Change int64
		Attributes, Reserved           uint32
	}
	if indexBasicInfo.Find() != nil {
		return stamp, false
	}
	ok, _, _ = indexBasicInfo.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&basic)), unsafe.Sizeof(basic))
	if ok == 0 || basic.Change <= 0 || basic.Created <= 0 || basic.Write <= 0 || info.VolumeSerialNumber == 0 {
		return stamp, false
	}
	stamp.ID = fmt.Sprintf("%08x-%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	stamp.Created, stamp.Changed, stamp.Written, stamp.Attributes = basic.Created, basic.Change, basic.Write, basic.Attributes
	stamp.Bytes = int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)
	return stamp, true
}
