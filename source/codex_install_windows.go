//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Only the signed Windows Codex installation. Never launch an unrelated
// CODEX Start item, a command shim, or an executable from a scanned folder.
func codexLocations() []string {
	var list []string
	// Windows can redirect LOCALAPPDATA for packaged launchers.
	if home, e := os.UserHomeDir(); e == nil && filepath.IsAbs(home) && !strings.HasPrefix(home, "\\") {
		list = append(list, filepath.Join(home, "AppData", "Local", "Programs", "OpenAI", "Codex", "bin", "codex.exe"))
	}
	for _, base := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432")} {
		if !filepath.IsAbs(base) || strings.HasPrefix(base, "\\") {
			continue
		}
		if base == os.Getenv("LOCALAPPDATA") {
			base = filepath.Join(base, "Programs")
		}
		path := filepath.Join(base, "OpenAI", "Codex", "bin", "codex.exe")
		if len(list) == 0 || list[len(list)-1] != path {
			list = append(list, path)
		}
	}
	return list
}

// WINTRUST_ACTION_GENERIC_VERIFY_V2. Inspect the signer that Windows
// actually verified, not the version string or an arbitrary embedded cert.
func publisherIsOpenAI(path string, handle syscall.Handle) bool {
	var buf [32768]uint16
	nSys, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if nSys == 0 || nSys >= uintptr(len(buf)) {
		return false
	}
	systemDir := syscall.UTF16ToString(buf[:])
	if !filepath.IsAbs(systemDir) {
		return false
	}
	trust := syscall.NewLazyDLL(filepath.Join(systemDir, "wintrust.dll"))
	check := trust.NewProc("WinVerifyTrust")
	var act = syscall.GUID{Data1: 0x00aac56b, Data2: 0xcd44, Data3: 0x11d0, Data4: [8]byte{0x8c, 0xc2, 0x00, 0xc0, 0x4f, 0xc2, 0x95, 0xee}}
	type fileInfo struct {
		size    uint32
		path    *uint16
		file    syscall.Handle
		subject uintptr
	}
	file := fileInfo{path: u16(path), file: handle}
	file.size = uint32(unsafe.Sizeof(file))
	var opts struct {
		size               uint32
		policy, sip        uintptr
		ui, revoke, choice uint32
		input              *fileInfo
		action             uint32
		state, url         uintptr
		flags, context     uint32
		settings           uintptr
	}
	opts.size = uint32(unsafe.Sizeof(opts))
	opts.ui = 2 // WTD_UI_NONE
	opts.choice = 1
	opts.input = &file
	opts.action = 1
	opts.flags = 0x1000 | 0x2000 // cached trust data only, reject obsolete digests
	call := func() uintptr {
		result, _, _ := check.Call(^uintptr(0), uintptr(unsafe.Pointer(&act)), uintptr(unsafe.Pointer(&opts)))
		return result
	}
	outcome := call()
	if opts.state != 0 {
		defer func() { opts.action = 2; call() }()
	}
	if outcome != 0 || opts.state == 0 {
		return false
	}
	data, _, _ := trust.NewProc("WTHelperProvDataFromStateData").Call(opts.state)
	if data == 0 {
		return false
	}
	signer, _, _ := trust.NewProc("WTHelperGetProvSignerFromChain").Call(data, 0, 0, 0)
	if signer == 0 {
		return false
	}
	cert, _, _ := trust.NewProc("WTHelperGetProvCertFromChain").Call(signer, 0)
	if cert == 0 {
		return false
	}
	head := (*struct {
		size    uint32
		context uintptr
	})(unsafe.Pointer(cert))
	if head.size < 16 || head.context == 0 {
		return false
	}
	oid := []byte("2.5.4.10\x00")
	var company [128]uint16
	n, _, _ := syscall.NewLazyDLL(filepath.Join(systemDir, "crypt32.dll")).NewProc("CertGetNameStringW").Call(head.context, 3, 0, uintptr(unsafe.Pointer(&oid[0])), uintptr(unsafe.Pointer(&company[0])), uintptr(len(company)))
	if n <= 1 || n > uintptr(len(company)) {
		return false
	}
	switch syscall.UTF16ToString(company[:]) {
	case "OpenAI OpCo, LLC", "OpenAI, L.L.C.", "OpenAI, LLC", "OpenAI, Inc.":
		return true
	}
	return false
}

// Pin the final path even when the installer uses a versioned junction.
func installedCodexPath(h syscall.Handle, candidate string) string {
	var buf [32768]uint16
	n, _, _ := kernel.NewProc("GetFinalPathNameByHandleW").Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n == 0 || n >= uintptr(len(buf)) {
		return ""
	}
	p := strings.TrimPrefix(syscall.UTF16ToString(buf[:]), "\\\\?\\")
	if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Base(p), "codex.exe") || strings.HasPrefix(p, "\\") {
		return ""
	}
	if !strings.EqualFold(candidate, p) {
		home, e := os.UserHomeDir()
		if e != nil || !within(p, filepath.Join(home, ".codex", "packages", "standalone", "releases")) || !strings.EqualFold(filepath.Base(filepath.Dir(p)), "bin") {
			return ""
		}
	}
	if cp := protectedCopy.Load(); cp != nil && within(p, *cp) {
		return ""
	}
	if _, e := safeExisting(p, false); e != nil {
		return ""
	}
	return p
}

// Hold a read handle without write/delete sharing through process launch.
func trustedCodex() (string, func()) {
	for _, candidate := range codexLocations() {
		h, e := syscall.CreateFile(u16(candidate), syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if e != nil {
			continue
		}
		path := installedCodexPath(h, candidate)
		if path != "" && publisherIsOpenAI(path, h) {
			return path, func() { syscall.CloseHandle(h) }
		}
		syscall.CloseHandle(h)
	}
	return "", func() {}
}
