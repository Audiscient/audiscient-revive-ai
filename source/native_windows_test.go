//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestNativeWindowLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 || unsafe.Sizeof(memoryRegion{}) != 48 || unsafe.Offsetof(memoryRegion{}.size) != 24 ||
		unsafe.Sizeof(menuMetrics{}) != 32 || unsafe.Offsetof(menuMetrics{}.width) != 12 || unsafe.Sizeof(drawControl{}) != 64 ||
		unsafe.Sizeof(nmhdr{}) != 24 || unsafe.Sizeof(listChange{}) != 64 || unsafe.Offsetof(listChange{}.NewState) != 32 ||
		unsafe.Offsetof(colorDraw{}.text) != 80 || unsafe.Offsetof(colorDraw{}.sub) != 88 ||
		unsafe.Sizeof(minmax{}) != 40 || unsafe.Offsetof(minmax{}.MinTrackSize) != 24 || unsafe.Offsetof(providerCertificate{}.context) != 8 {
		t.Fatal("Unsupported Windows record layout")
	}
	for _, ptr := range []uintptr{0, 1, 65535, ^uintptr(0) - 7} {
		if _, ok := nativeValue[drawControl](ptr); ok || windowReply[menuMetrics](ptr, 10, 20) {
			t.Fatal("invalid record accepted")
		}
	}
}

func TestNativeReplyFields(t *testing.T) {
	var pin runtime.Pinner
	defer pin.Unpin()
	m := menuMetrics{kind: 1, id: 17, data: 801}
	pin.Pin(&m)
	addr := uintptr(unsafe.Pointer(&m))
	copy, ok := nativeValue[menuMetrics](addr)
	if !ok || copy != m || windowReply[menuMetrics](addr+1, 4, 5) {
		t.Fatal("alignment or copy")
	}
	if !windowReply[menuMetrics](addr, 43, 26) || m.width != 43 || m.height != 26 || m.id != 17 || m.data != 801 || copy.width != 0 {
		t.Fatal("menu bounds or retained pointer")
	}
	m.width, m.height = 0, 0
	if m != copy {
		t.Fatal("unrelated field changed")
	}
	bounds := minmax{MaxTrackSize: point{1500, 1200}}
	pin.Pin(&bounds)
	if !windowReply[minmax](uintptr(unsafe.Pointer(&bounds)), 900, 705) || bounds.MinTrackSize != (point{900, 705}) || bounds.MaxTrackSize != (point{1500, 1200}) {
		t.Fatal("track size changed beyond target")
	}
	draw := colorDraw{item: 9, sub: 3, stage: 0x30001}
	pin.Pin(&draw)
	if !windowReply[colorDraw](uintptr(unsafe.Pointer(&draw)), 0x122233, 0x998877) || draw.text != 0x122233 || draw.back != 0x998877 || draw.item != 9 || draw.sub != 3 {
		t.Fatal("color bounds")
	}
}

func TestNativeListSource(t *testing.T) {
	before := ui.controls
	ui.controls = map[int]uintptr{idChatList: 33}
	defer func() { ui.controls = before }()
	row := listChange{Header: nmhdr{HwndFrom: 33, IDFrom: idChatList, Code: -101}, Item: 5}
	var pin runtime.Pinner
	pin.Pin(&row)
	defer pin.Unpin()
	address := uintptr(unsafe.Pointer(&row))
	if h, ok := listNotice(address); !ok || h != row.Header {
		t.Fatal("expected chat list")
	}
	row.Header.HwndFrom = 66
	if _, ok := listNotice(address); ok {
		t.Fatal("wrong sender accepted")
	}
	row.Header.IDFrom = 0
	if _, ok := listNotice(address); ok {
		t.Fatal("unknown list accepted")
	}
}

func TestNativeCertificateBoundary(t *testing.T) {
	var pin runtime.Pinner
	defer pin.Unpin()
	var cert syscall.CertContext
	pin.Pin(&cert)
	head := providerCertificate{size: 16, context: uintptr(unsafe.Pointer(&cert))}
	pin.Pin(&head)
	addr := uintptr(unsafe.Pointer(&head))
	if h, ok := signerContext(addr); !ok || h != head.context {
		t.Fatal("valid header")
	}
	head.size = 8
	if _, ok := signerContext(addr); ok {
		t.Fatal("undersized header")
	}
	head.size, head.context = 16, 0
	if _, ok := signerContext(addr); ok {
		t.Fatal("missing certificate")
	}
	p := filepath.Join(t.TempDir(), "codex.exe")
	if e := os.WriteFile(p, []byte("unsigned test data"), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if publisherIsOpenAI(p, syscall.Handle(f.Fd())) {
		t.Fatal("unsigned file accepted")
	}
}

func TestNativeClipboardBlock(t *testing.T) {
	if _, e := clipboardBlock(nil); e == nil {
		t.Fatal("empty allocation")
	}
	data := []byte("ok")
	mem, e := clipboardBlock(data)
	if e != nil {
		t.Fatal(e)
	}
	defer kernel.NewProc("GlobalFree").Call(mem)
	data[0] = 'x'
	if flags, _, _ := kernel.NewProc("GlobalFlags").Call(mem); flags&255 != 0 {
		t.Fatal("lock leaked before transfer")
	}
	addr, _, _ := kernel.NewProc("GlobalLock").Call(mem)
	if addr == 0 {
		t.Fatal("missing block")
	}
	defer kernel.NewProc("GlobalUnlock").Call(mem)
	pair, ok := nativeValue[[2]byte](addr)
	if !ok || string(pair[:]) != "ok" {
		t.Fatal("clipboard copy or two-byte read failed")
	}
	if nativeSpan(addr, ^uintptr(0), 1, false) {
		t.Fatal("overflow accepted")
	}
	if _, e := clipboardUTF16("a\x00b"); e == nil {
		t.Fatal("embedded NUL accepted")
	}
}

func TestNativeRuntimeWithoutTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CODEX_RECOVERY_PYTHON", filepath.Join(dir, "no-python.exe"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "unused"))
	if e := verifyRuntime(); e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 0 {
		t.Fatal("runtime probe touched the test profile", e)
	}
}
