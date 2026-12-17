//go:build windows

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

func chooseGPT() {
	if ui.busy {
		return
	}
	var buf [32768]uint16
	var filter []uint16
	for _, s := range []string{"ChatGPT export (*.zip, *.json)", "*.zip;*.json", ""} {
		v, _ := syscall.UTF16FromString(s)
		filter = append(filter, v...)
	}
	of := openFileName{Size: uint32(unsafe.Sizeof(openFileName{})), Owner: ui.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16("Choose your ChatGPT export ZIP or conversations JSON"), Flags: 0x1000 | 0x800 | 8 | 0x80000 | 4 | 0x02000000}
	ok, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	if ok == 0 {
		return
	}
	path, out, root := syscall.UTF16ToString(buf[:]), textOf(ui.controls[idOut]), textOf(ui.controls[idRoot])
	if notify("Recover ChatGPT conversations?", "Keep a verified copy of this export and save readable messages as text files and one CSV? The full backup can include sensitive account data. Nothing is uploaded or changed in ChatGPT.\n\n"+path+"\n\nSave in\n"+out, 0x124) != 6 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	begin("Backing up ChatGPT export…")
	go func() { g, e := recoverChatGPT(ctx, path, out, root, progress()); emit(event{gpt: &g, err: e}) }()
}
func showGPT(on bool) {
	ui.gptView = on && ui.gpt != nil
	clearChats()
	setText(ui.controls[idChatQuery], "")
	if ui.gptView {
		checkToggle(idChatArchived, true)
		ui.chats.data = ui.gpt.Chats
		renderChats()
		status("ChatGPT transcripts saved. To continue a chat, attach its text file in a new conversation.")
	} else {
		checkToggle(idChatArchived, ui.prefs.Archive)
		status("Choose Search chats to list Codex sessions.")
	}
	detail()
	refresh()
}
func finishGPT(e event) {
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	ui.busy = false
	if e.err != nil {
		refresh()
		status("ChatGPT export stopped. The source is unchanged.")
		msg := e.err.Error()
		if e.gpt.Chats.Root != "" {
			msg += "\n\nAny completed copies are in\n" + e.gpt.Chats.Root
		}
		notify("ChatGPT export stopped", msg, 0x30)
		return
	}
	ui.gpt = e.gpt
	ui.savedReport = e.gpt.Chats.Root
	showGPT(true)
	status(fmt.Sprintf("Saved %d chats and %d messages. Check files can now verify this local export.", len(ui.gpt.Chats.Rows), ui.gpt.Messages))
}
func openGPTTranscript(h *ChatHit) {
	if h == nil || ui.gpt == nil || !ui.gptView {
		return
	}
	p := filepath.Join(ui.gpt.Chats.Root, h.Relative)
	d, _, e := digestSalvagePath(context.Background(), p)
	if e != nil || !within(p, ui.gpt.Chats.Root) || filepath.Ext(p) != ".txt" || d != h.SHA256 {
		notify("Transcript unavailable", "This transcript changed or is missing. Reopen the ChatGPT export.", 0x30)
		return
	}
	if e = openFolder(p); e != nil {
		notify("Cannot open transcript", e.Error(), 0x30)
	}
}
