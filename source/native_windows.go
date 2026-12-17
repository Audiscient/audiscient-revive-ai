//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// The native owner must keep the record alive for this synchronous call.
// Page checks are a second line of defense, not a way to extend its lifetime.
type memoryRegion struct {
	base, allocation     uintptr
	allocationProtect    uint32
	partition            uint16
	size                 uintptr
	state, protect, kind uint32
}

var queryRegion = kernel.NewProc("VirtualQuery")
var moveNative = kernel.NewProc("RtlMoveMemory")

func nativeSpan(address, n, alignment uintptr, write bool) bool {
	if address < 65536 || n == 0 || alignment == 0 || address%alignment != 0 || n > ^uintptr(0)-address {
		return false
	}
	var page memoryRegion
	size := unsafe.Sizeof(page)
	got, _, _ := queryRegion.Call(address, uintptr(unsafe.Pointer(&page)), size)
	const committed = 0x1000
	if got != size || page.state != committed || address < page.base || n > page.size || address-page.base > page.size-n {
		return false
	}
	// Data pages only. Refuse executable, guarded and inaccessible mappings.
	switch page.protect {
	case 2:
		return !write // PAGE_READONLY
	case 4, 8:
		return true // PAGE_READWRITE or PAGE_WRITECOPY
	}
	return false
}

// Closed set of fixed-size records with no Go pointers. Copy before a
// nested message, another SQLite step, or closing the WinTrust provider.
type nativeRecord interface {
	[2]byte | uint32 | providerCertificate | menuMetrics | drawControl | nmhdr | colorDraw | listChange | minmax
}

func nativeValue[T nativeRecord](address uintptr) (T, bool) {
	var dst T
	n := unsafe.Sizeof(dst)
	if !nativeSpan(address, n, unsafe.Alignof(dst), false) {
		return dst, false
	}
	moveNative.Call(uintptr(unsafe.Pointer(&dst)), address, n)
	return dst, true
}

// The only replies we write are pairs of consecutive 32-bit fields in
// structures supplied by Windows. Never write back a whole stale snapshot.
func windowReply[T menuMetrics | minmax | colorDraw](addr uintptr, a, b uint32) bool {
	var record T
	var off uintptr
	switch v := any(record).(type) {
	case menuMetrics:
		off = unsafe.Offsetof(v.width)
	case minmax:
		off = unsafe.Offsetof(v.MinTrackSize)
	case colorDraw:
		off = unsafe.Offsetof(v.text)
	}
	pair := [2]uint32{a, b}
	size := unsafe.Sizeof(record)
	if off+unsafe.Sizeof(pair) > size || !nativeSpan(addr, size, unsafe.Alignof(record), true) {
		return false
	}
	moveNative.Call(addr+off, uintptr(unsafe.Pointer(&pair[0])), unsafe.Sizeof(pair))
	return true
}

func listNotice(addr uintptr) (nmhdr, bool) {
	hdr, ok := nativeValue[nmhdr](addr)
	if !ok || hdr.HwndFrom == 0 || (hdr.IDFrom != idEasyList && hdr.IDFrom != idChatList && hdr.IDFrom != idList) {
		return nmhdr{}, false
	}
	return hdr, ui.controls[int(hdr.IDFrom)] == hdr.HwndFrom
}

// CRYPT_PROVIDER_CERT starts with cbStruct and a PCCERT_CONTEXT. Windows
// owns both until WTD_STATEACTION_CLOSE. No certificate data escapes.
type providerCertificate struct {
	size    uint32
	context uintptr
}

func signerContext(address uintptr) (uintptr, bool) {
	size, ok := nativeValue[uint32](address)
	if !ok || uintptr(size) < unsafe.Sizeof(providerCertificate{}) {
		return 0, false
	}
	cert, ok := nativeValue[providerCertificate](address)
	var context syscall.CertContext
	if !ok || cert.size != size || !nativeSpan(cert.context, unsafe.Sizeof(context), unsafe.Alignof(context), false) {
		return 0, false
	}
	return cert.context, true
}
