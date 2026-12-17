//go:build windows

package main

import (
	"context"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var chatAutomationDLL = syscall.NewLazyDLL("oleaut32.dll")
var bstrLength = chatAutomationDLL.NewProc("SysStringLen")
var bstrRelease = chatAutomationDLL.NewProc("SysFreeString")

func (obj *winObject) integer(method int) int32 {
	var v int32
	if !obj.call(method, uintptr(unsafe.Pointer(&v))) {
		return -1
	}
	return v
}
func (obj *winObject) shortLabel(method int) string {
	var p *uint16
	if !obj.call(method, uintptr(unsafe.Pointer(&p))) || p == nil {
		return ""
	}
	defer bstrRelease.Call(uintptr(unsafe.Pointer(p)))
	size, _, _ := bstrLength.Call(uintptr(unsafe.Pointer(p)))
	if size > 96 || size == 0 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(p, int(size)))
}
func labeledChatBox(id, name, help string) bool {
	normalize := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), ".…")) }
	id, name, help = normalize(id), normalize(name), normalize(help)
	labels := id + " " + name + " " + help
	for _, bad := range []string{"search", "filter", "password", "sign in", "command", "address", "terminal", "find in", "code editor", "email", "reply", "rename", "browser", "url bar"} {
		if strings.Contains(labels, bad) {
			return false
		}
	}
	for _, v := range []string{name, help} {
		switch v {
		case "ask anything", "ask chatgpt", "message chatgpt", "send a message to chatgpt", "message chatgpt classic", "ask chatgpt anything", "ask codex", "message codex", "ask codex anything", "send a message to codex", "ask for follow-up changes", "ask codex to do anything":
			return true
		}
	}
	return (id == "prompt-textarea" || id == "codex-composer") && (name == "" || name == "message" || name == "prompt" || name == "type a message")
}

// Query the focused message box only. Never search or read the thread.
// Keep the exact element for the follow-up check before offering a file.
func focusedComposer(automation *winObject, family string, prior *winObject, expected string) *winObject {
	var box *winObject
	if !automation.call(8, uintptr(unsafe.Pointer(&box))) || box == nil {
		return nil
	}
	ok := false
	defer func() {
		if !ok {
			box.release()
		}
	}()
	pid := box.integer(20)
	if pid <= 0 || packageForPID(uint32(pid)) != family {
		return nil
	}
	kind := box.integer(21)
	if (kind != 50004 && kind != 50030) || box.integer(35) != 0 || box.integer(28) != 1 || box.integer(26) != 1 || box.integer(38) != 0 {
		return nil
	}
	if prior == nil {
		if !labeledChatBox(box.shortLabel(29), box.shortLabel(23), box.shortLabel(31)) {
			return nil
		}
	} else {
		var same int32
		if !automation.call(3, uintptr(unsafe.Pointer(prior)), uintptr(unsafe.Pointer(box)), uintptr(unsafe.Pointer(&same))) || same != 1 {
			return nil
		}
	}
	if !composerContent(box, expected) || box.integer(26) != 1 {
		return nil
	}
	ok = true
	return box
}

func composerMatches(value, expected string) bool {
	normalize := func(s string) string {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		return strings.ReplaceAll(s, "\r", "\n")
	}
	s, want := normalize(value), normalize(expected)
	// UIA TextPattern may add a final paragraph marker.
	return s == want || (want != "" && s == want+"\n")
}
func matchesBSTR(p *uint16, expected string) bool {
	if p == nil {
		return expected == ""
	}
	defer bstrRelease.Call(uintptr(unsafe.Pointer(p)))
	n, _, _ := bstrLength.Call(uintptr(unsafe.Pointer(p)))
	if expected == "" {
		return n == 0
	}
	if n == 0 || n > uintptr(len(expected)*2+4) {
		return false
	}
	chars := unsafe.Slice(p, int(n))
	for _, v := range chars {
		if v == 0 {
			return false
		}
	}
	return composerMatches(syscall.UTF16ToString(chars), expected)
}

func composerContent(box *winObject, expected string) bool {
	var value *winObject
	if box.call(16, 10002, uintptr(unsafe.Pointer(&value))) && value != nil {
		defer value.release()
		if value.integer(5) != 0 {
			return false
		}
		var p *uint16
		if value.call(4, uintptr(unsafe.Pointer(&p))) {
			return matchesBSTR(p, expected)
		}
	}
	// Chromium contenteditable controls can expose only TextPattern.
	// Bound the probe to one character when checking for an empty draft.
	var pattern, span *winObject
	if !box.call(16, 10014, uintptr(unsafe.Pointer(&pattern))) || pattern == nil {
		return false
	}
	defer pattern.release()
	if !pattern.call(7, uintptr(unsafe.Pointer(&span))) || span == nil {
		return false
	}
	defer span.release()
	var p *uint16
	limit := 1
	if expected != "" {
		limit = len(expected)*2 + 5
	}
	return span.call(12, uintptr(limit), uintptr(unsafe.Pointer(&p))) && matchesBSTR(p, expected)
}

func frontWindow() uintptr { h, _, _ := user32.NewProc("GetForegroundWindow").Call(); return h }
func foregroundFamily(h uintptr) string {
	if h == 0 {
		return ""
	}
	var pid uint32
	user32.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	return packageForPID(pid)
}
func clearModifiers() bool {
	state := user32.NewProc("GetAsyncKeyState")
	for _, key := range []uintptr{1, 2, 0x10, 0x11, 0x12, 0x5b, 0x5c, 'V'} {
		s, _, _ := state.Call(key)
		if s&0x8000 != 0 {
			return false
		}
	}
	return true
}

// INPUT/KEYBDINPUT on the supported x64 and ARM64 builds.
type chatKey struct {
	Kind, Pad            uint32
	Key, Code            uint16
	Flags, Time, Padding uint32
	Extra                uintptr
	UnionTail            uint64
}

func pasteShortcut() [4]chatKey {
	return [4]chatKey{{Kind: 1, Key: 0x11}, {Kind: 1, Key: 'V'}, {Kind: 1, Key: 'V', Flags: 2}, {Kind: 1, Key: 0x11, Flags: 2}}
}
func pasteOnce() bool {
	keys := pasteShortcut()
	n, _, _ := user32.NewProc("SendInput").Call(uintptr(len(keys)), uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(keys[0]))
	if n > 0 && n < 4 {
		// Release only modifiers/keys whose key-up could have been omitted.
		start := 3
		if n == 2 {
			start = 2
		}
		user32.NewProc("SendInput").Call(uintptr(4-start), uintptr(unsafe.Pointer(&keys[start])), unsafe.Sizeof(keys[0]))
	}
	return n == 4
}

type pasteChecks struct {
	front                func() uintptr
	family               func(uintptr) string
	empty                func(string) bool
	sequence             func() uintptr
	intact, ready, paste func() bool
}

const pasteFallback = "Automatic paste unavailable. Use Copy prompt, then press Ctrl+V in the intended message box."
const pasteStopped = "The window or clipboard changed. Check the draft. If blank, use Copy prompt and Ctrl+V."

// Use a bounded, single attempt. Do not steal focus, click or submit. Stop
// on a clipboard change, a switch away from ChatGPT or a changed sample.
func waitForChat(ctx context.Context, owner uintptr, app chatDestination, seq uintptr, ops pasteChecks, interval time.Duration) string {
	if app.family == "" || seq == 0 {
		return pasteFallback
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	var target uintptr
	stable := false
	for {
		select {
		case <-ctx.Done():
			return pasteFallback
		case <-tick.C:
		}
		if ops.sequence() != seq {
			return pasteStopped
		}
		h := ops.front()
		if target == 0 && (h == 0 || h == owner) {
			continue
		}
		if h == 0 || target != 0 && h != target || ops.family(h) != app.family {
			return pasteStopped
		}
		target = h
		if !ops.ready() || !ops.empty(app.family) {
			stable = false
			continue
		}
		if !stable {
			stable = true
			continue
		}
		if ctx.Err() != nil || !ops.intact() || ops.front() != h || ops.family(h) != app.family || !ops.empty(app.family) ||
			!ops.ready() || ops.sequence() != seq || ops.front() != h || ctx.Err() != nil {
			return pasteStopped
		}
		if !ops.paste() {
			return pasteFallback
		}
		return unverifiedPrompt
	}
}

// Two steps. The file is only offered after the same selected composer
// contains exactly the approved text. A successful input event is not
// evidence of an upload, a sent message or even a visible attachment.
type followChecks struct {
	onTarget                   func() bool
	unchanged                  func(uintptr) bool
	textMatches, ready, fileOK func() bool
	offer                      func() (uintptr, error)
	paste                      func() bool
}

const unverifiedPrompt = "Couldn't verify the prompt. Check the message box. If it's empty, use Copy prompt and press Ctrl+V there."
const unverifiedFile = "Prompt verified. Automatic attachment stopped. Use Copy file or Show file if you need the attachment."

func followPrompt(ctx context.Context, seq uintptr, file bool, ops followChecks, interval time.Duration) string {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	first := false
	for {
		select {
		case <-ctx.Done():
			return unverifiedPrompt
		case <-tick.C:
		}
		if !ops.onTarget() || !ops.unchanged(seq) {
			return unverifiedPrompt
		}
		if !ops.ready() || !ops.textMatches() {
			first = false
			continue
		}
		if !first {
			first = true
			continue
		}
		if !file {
			return "Prompt verified in the message box. Review it and press Send there."
		}
		if ctx.Err() != nil || !ops.fileOK() || !ops.onTarget() || !ops.ready() || !ops.unchanged(seq) || !ops.textMatches() {
			return unverifiedFile
		}
		next, err := ops.offer()
		if err != nil || next == 0 || next == seq {
			return unverifiedFile
		}
		if ctx.Err() != nil || !ops.onTarget() || !ops.unchanged(next) || !ops.fileOK() || !ops.textMatches() || !ops.ready() || !ops.onTarget() || !ops.unchanged(next) || ctx.Err() != nil || !ops.paste() {
			return unverifiedFile
		}
		return "Prompt verified. File paste requested. Check for the .txt attachment and press Send in the chat. If missing, use Show file."
	}
}

func tryDesktopPaste(ctx context.Context, owner uintptr, app chatDestination, seq uintptr, d reviewDraft, path string) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 0)
	if int32(hr) < 0 {
		return pasteFallback
	}
	defer ole.NewProc("CoUninitialize").Call()
	automation := createWinObject("{FF48DBA4-60EF-4201-AA87-54103EEF594E}", "{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}", 1)
	if automation == nil {
		return pasteFallback
	}
	defer automation.release()
	var prior *winObject
	defer func() { prior.release() }()
	var target uintptr
	pasted := false
	ops := pasteChecks{
		front: frontWindow, family: foregroundFamily, sequence: chatClipboardSequence,
		empty: func(f string) bool {
			if target != frontWindow() {
				prior.release()
				prior = nil
				target = frontWindow()
			}
			current := focusedComposer(automation, f, prior, "")
			if current == nil {
				prior.release()
				prior = nil
				return false
			}
			prior.release()
			prior = current
			return true
		},
		ready: clearModifiers, intact: ownChatClipboard,
		paste: func() bool {
			if prior == nil || frontWindow() != target || ctx.Err() != nil || !ownChatClipboard() {
				return false
			}
			pasted = pasteOnce()
			return pasted
		},
	}
	status := waitForChat(ctx, owner, app, seq, ops, 180*time.Millisecond)
	if !pasted || prior == nil {
		return status
	}
	follow, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return followPrompt(follow, seq, path != "", followChecks{
		onTarget:  func() bool { return target != 0 && frontWindow() == target && foregroundFamily(target) == app.family },
		unchanged: func(want uintptr) bool { return ownChatClipboard() && chatClipboardSequence() == want },
		ready:     clearModifiers,
		fileOK:    func() bool { return d.matches(path) },
		textMatches: func() bool {
			box := focusedComposer(automation, app.family, prior, d.text)
			if box == nil {
				return false
			}
			box.release()
			return true
		},
		offer: func() (uintptr, error) { return publishChatPart(d, path, filePart, seq) },
		paste: pasteOnce,
	}, 150*time.Millisecond)
}
