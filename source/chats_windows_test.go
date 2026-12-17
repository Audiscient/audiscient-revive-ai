//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Exercise actual Win32 controls on the test thread. No visible window,
// discovery, clipboard, shell launch, real profile data or live installation.
func TestWindowsFindChatsControls(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prior := ui
	prevApprove := approveCopies
	approveCopies = func(s string) bool {
		if !strings.Contains(s, copiesDirectory) || !strings.Contains(s, "Originals") || (!strings.Contains(s, "omit") && !strings.Contains(s, "without repairing")) {
			t.Fatal("repair disclosure", s)
		}
		return true
	}
	defer func() { ui = prior; approveCopies = prevApprove }()
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	t.Setenv("USERPROFILE", t.TempDir())
	rel := roll("title")
	put(t, root, rel, []byte(testMsg+testMirror+testReply))
	data, e := rawFrame([]byte(testReply))
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, filepath.Join("archived_sessions", "rollout-old.jsonl.zst"), data)
	ui.dpi = 96
	ui.inst, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	ui.brush = createTestBrush(night)
	ui.white = createTestBrush(surface)
	ci := commonInit{Size: 8, Classes: 1 | 0x20}
	comctl.NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&ci)))
	name := u16("RecoveryFindChatsHiddenTest")
	wc := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Proc: syscall.NewCallback(windowProc), Instance: ui.inst, Background: ui.brush, Name: name}
	if x, _, e := registerClass.Call(uintptr(unsafe.Pointer(&wc))); x == 0 {
		t.Fatal("test window registration", e)
	}
	defer unregisterTestWindow(t, name, ui.inst)
	h, _, err := createWindow.Call(0, ptr(name), ptr(u16("Temporary test window")), wsOverlapped|wsClipChildren, 0, 0, 960, 850, 0, 0, ui.inst, 0)
	if h == 0 {
		t.Fatal("test window", err)
	}
	defer func() {
		destroyWindow.Call(h)
		for _, obj := range []uintptr{ui.baseFont, ui.smallFont, ui.titleFont, ui.sectionFont, ui.brandFont, ui.actionFont, ui.brush, ui.white} {
			if obj != 0 {
				deleteObject.Call(obj)
			}
		}
	}()
	enabled := func(id int) bool { x, _, _ := user32.NewProc("IsWindowEnabled").Call(ui.controls[id]); return x != 0 }
	shown := func(id int) bool {
		x, _, _ := user32.NewProc("GetWindowLongW").Call(ui.controls[id], uintptr(0xfffffff0))
		return x&wsVisible != 0
	}
	if ui.mode != modeChecks || !shown(idEasyScan) || shown(idModeSessions) || shown(idModeDeep) || shown(idInstall) || shown(idEasyClean) {
		t.Fatal("initial page is not the simple file check")
	}
	for _, id := range []int{idModeChecks, idModeRepair, idModeRecovery, idModeChats, idModeProject} {
		if !shown(id) || !enabled(id) {
			t.Fatal("missing tab", id)
		}
	}
	exerciseApprovals(t, root, shown, enabled)
	exerciseSimpleFlow(t, root, shown, enabled)
	exerciseManualBackup(t, root, shown, enabled)
	exerciseCopyRepairs(t, root, shown, enabled)
	workflowControlTest(t, root, shown, enabled)
	command(idModeChats, 0)
	if ui.mode != modeChats || !shown(idChatList) || shown(idInstall) || shown(idList) || !enabled(idChatFind) || enabled(idSalvageStart) {
		t.Fatal("incorrect initial mode or visibility")
	}
	search := func(q string, want int) {
		t.Helper()
		setText(ui.controls[idChatQuery], q)
		command(idChatFind, 0)
		deadline := time.Now().Add(10 * time.Second)
		for ui.busy && time.Now().Before(deadline) {
			handleEvents()
			time.Sleep(time.Millisecond)
		}
		if ui.busy || len(ui.chats.data.Rows) != want {
			t.Fatal("unexpected search state", ui.chats.data, textOf(ui.labels["status"]))
		}
	}
	search("", 2)
	search("vocal", 1)
	if !enabled(idSalvageStart) || !strings.Contains(textOf(ui.labels["detail"]), "Which vocal take?") {
		t.Fatal("missing selected preview", textOf(ui.labels["detail"]))
	}
	hit := chatSelected()
	if hit == nil || hit.Relative != rel {
		t.Fatal("wrong path")
	}
	if a, ok := selectedInfo(idChatList); !ok || !strings.Contains(a.summary, "Messages") || a.rel != rel {
		t.Fatal("chat properties", a)
	}
	dir := t.TempDir()
	setText(ui.controls[idOut], dir)
	saved, e := exportTranscript(context.Background(), root, rel, dir, hit.SHA256, nil)
	if e != nil {
		t.Fatal(e)
	}
	finishChatAction(event{kind: "chat-export", salvage: saved})
	if !enabled(idSalvageReport) || !enabled(idSalvageFolder) {
		t.Fatal("missing transcript actions")
	}
	command(idChatDeep, 0)
	r, f, e := deepTarget()
	if e != nil || r != root || f != rel || ui.mode != modeDeep || shown(idChatList) {
		t.Fatal("wrong handoff", r, f, e)
	}
	command(idModeProject, 0)
	if !shown(idProjectRoot) || shown(idChatList) {
		t.Fatal("project mode controls")
	}
	command(idModeSessions, 0)
	if !shown(idModeChats) || shown(idChatList) || !shown(idGuideNext) {
		t.Fatal("session mode controls")
	}
	command(idModeChats, 0)
	if !enabled(idSalvageReport) {
		t.Fatal("lost reading copy on return")
	}
	search("no such phrase", 0)
	if enabled(idSalvageStart) || enabled(idSalvageReport) || enabled(idChatDeep) {
		t.Fatal("stale action after clearing results")
	}
	search("", 2)
	archived := filepath.Join("archived_sessions", "rollout-studio-été.jsonl.zst")
	damagedPath := put(t, root, archived, fixtureFrame(t, []byte(verifiedMsg+strings.Repeat("\x00", 396)+"\n"+verifiedReply)))
	// Put the damaged row after the readable ones so index zero changes on filtering.
	oldTime := time.Now().Add(-24 * time.Hour)
	if e := os.Chtimes(damagedPath, oldTime, oldTime); e != nil {
		t.Fatal(e)
	}
	search("", 3)
	if !shown(idChatIssues) || !enabled(idChatIssues) || !shown(idShowRollout) || !enabled(idShowRollout) || ui.chats.issueCount != 1 || !strings.Contains(textOf(ui.labels["chatSummary"]), "1 damaged") {
		t.Fatal("file checks unavailable", ui.chats.data.Rows)
	}
	command(idChatIssues, 0)
	if !strings.Contains(textOf(ui.labels["chatSummary"]), "1 of 3 shown") || len(ui.chats.order) != 1 || !ui.chats.issuesOnly || chatSelected() == nil || chatSelected().Relative != archived || !strings.Contains(textOf(ui.labels["detail"]), "Line 3,") || !strings.Contains(textOf(ui.labels["detail"]), archived) {
		t.Fatal("filtered preview mismatch", textOf(ui.labels["detail"]))
	}
	var revealed string
	previous := revealRollout
	defer func() { revealRollout = previous }()
	revealRollout = func(path string) error { revealed = path; return nil }
	command(idShowRollout, 0)
	if revealed != damagedPath {
		t.Fatal("wrong rollout", revealed, damagedPath)
	}
	if info, ok := selectedInfo(idChatList); !ok || info.path != revealed || !strings.Contains(info.summary, chatDamaged) {
		t.Fatal("wrong chat properties", info)
	}
	// A missing source must not fall back to the active namesake.
	if err := os.Rename(damagedPath, damagedPath+".saved"); err != nil {
		t.Fatal(err)
	}
	revealed = ""
	command(idShowRollout, 0)
	if revealed != "" || !strings.Contains(textOf(ui.labels["status"]), "missing") {
		t.Fatal("stale file opened")
	}
	if err := os.Rename(damagedPath+".saved", damagedPath); err != nil {
		t.Fatal(err)
	}
	command(idChatIssues, 0)
	if len(ui.chats.order) != 3 || ui.chats.issuesOnly || chatSelected() == nil || chatSelected().Relative == archived {
		t.Fatal("wrong chat after clearing filter")
	}
	revealed = ""
	example := put(t, t.TempDir(), "conversations.json", []byte("["+conversationFixture+"]"))
	g, err := recoverChatGPT(context.Background(), example, dir, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	finishGPT(event{gpt: &g})
	command(idShowRollout, 0)
	if shown(idShowRollout) || shown(idChatIssues) || revealed != "" || !ui.gptView || chatSelected() == nil || !shown(idGPTSelect) || shown(idChatDeep) || !enabled(idSalvageStart) {
		t.Fatal("ChatGPT view")
	}
	if a, ok := selectedInfo(idChatList); !ok || a.deep || !strings.HasSuffix(a.path, ".txt") {
		t.Fatal("ChatGPT properties", a)
	}
	search("old mix", 1)
	command(idGPTSelect, 0)
	if ui.gptView || !shown(idChatDeep) {
		t.Fatal("return to Codex")
	}
	setText(ui.controls[idRoot], t.TempDir())
	if enabled(idSalvageStart) || len(ui.chats.data.Rows) != 0 {
		t.Fatal("root change retained results")
	}
	if b, e := os.ReadFile(filepath.Join(root, rel)); e != nil || string(b) != testMsg+testMirror+testReply {
		t.Fatal("source changed")
	}
}

// Keep the UTF-16 name reachable as a typed pointer until the deferred call.
// A uintptr saved at registration does not keep the Go allocation alive.
func unregisterTestWindow(t *testing.T, name *uint16, instance uintptr) {
	t.Helper()
	if ok, _, err := user32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(name)), instance); ok == 0 {
		t.Error("unregister test window class", err)
	}
}

func createTestBrush(color uintptr) uintptr { b, _, _ := createBrush.Call(color); return b }

func TestChatIssuePages(t *testing.T) {
	var v chatView
	for i := 0; i < resultsPageSize+2; i++ {
		v.data.Rows = append(v.data.Rows, ChatHit{Health: chatReadable}, ChatHit{Health: chatReview})
	}
	v.issuesOnly = true
	v.page = 1
	v.indexRows(false)
	if len(v.order) != resultsPageSize+2 || v.order[v.page*resultsPageSize] != 2*resultsPageSize+1 || v.issueCount != len(v.order) {
		t.Fatal("wrong filtered page mapping")
	}
	v.indexRows(true)
	if v.issuesOnly || len(v.order) != len(v.data.Rows) {
		t.Fatal("hidden active filter in ChatGPT view")
	}
}
