//go:build windows

package main

import (
	"strings"
	"unsafe"
)

const aboutTopic = len(manualTargets) - 1

func creditCaption() string {
	if _, link := ui.support.destination(); link != "" {
		return developerCredit + "   ·   Support"
	}
	return developerCredit
}

func makeFooter() {
	// Preserve the full message as window text. Clicking a clipped message
	// shows it without changing the scan, selection or recovery plan.
	h := control("STATIC", "Choose Scan files to start a read-only scan.", idStatusText, 0x4000|0x100|0x80, 0, ui.smallFont)
	ui.labels["status"] = h
	ui.muted[h] = true
	control("BUTTON", creditCaption(), idCredit, wsTabstop|11, 0, ui.smallFont)
}

func layoutFooter(w, y, height int) {
	width := 218
	if _, link := ui.support.destination(); link != "" {
		width = 289
	}
	left := max(22, w-22-width)
	visible(ui.labels["status"], true)
	move(ui.labels["status"], 22, y, max(0, left-34), height)
	h := ui.controls[idCredit]
	visible(h, true)
	move(h, left, y, width, height)
	invalidateRect.Call(h, 0, 0)
}

func paintCredit(d *drawControl) bool {
	b := d.area
	mid := (b.Top + b.Bottom) / 2
	dc := d.dc
	fillArea(dc, b, night)
	col := violet
	if d.state&1 != 0 {
		col = mint
	}
	if d.state&4 != 0 {
		col = dim
	}
	if _, link := ui.support.destination(); link != "" {
		textArea(dc, rect{b.Right - unit(58), 0, b.Right - unit(2), b.Bottom}, "Support", ui.smallFont, mint, 2|4|32)
		x := b.Right - unit(61)
		fillArea(dc, rect{x, mid - unit(5), x + unit(1), mid + unit(6)}, stroke)
		b.Right = x - unit(10)
	}
	// Measure the byline in the active Windows font. Both segments belong
	// to the same keyboard-accessible button.
	name := strings.TrimPrefix(developerCredit, "Developed by ")
	var measured rect
	old, _, _ := gdi.NewProc("SelectObject").Call(dc, ui.smallFont)
	user32.NewProc("DrawTextW").Call(dc, ptr(u16(name)), 0xffffffff, uintptr(unsafe.Pointer(&measured)), 0x400|32|0x800)
	gdi.NewProc("SelectObject").Call(dc, old)
	x := b.Right - measured.Right - unit(1)
	textArea(dc, rect{0, 0, x - unit(5), b.Bottom}, "Developed by", ui.smallFont, dim, 2|4|32)
	textArea(dc, rect{x, 0, b.Right, b.Bottom}, name, ui.smallFont, col, 4|32)
	if d.state&16 != 0 {
		fillArea(dc, rect{max(0, x-unit(85)), b.Bottom - unit(2), d.area.Right, b.Bottom - unit(1)}, cyan)
	}
	return true
}

func guideBody(t guideTopic) string {
	body := t.body
	if t.target == modeHelp {
		if provider, link := ui.support.destination(); link != "" {
			// Keep the exact destination visible before the confirmation.
			body = strings.Replace(body, "\n\nABOUT THIS TOOL",
				"\n\nSUPPORT DEVELOPMENT\nIf this helped you recover a file, you can support future updates on "+provider+".\n"+link+"\n\nABOUT THIS TOOL", 1)
		}
	}
	return body
}

func guideAction() {
	topic := guideTopics[ui.helpTopic]
	if ui.helpTopic != aboutTopic {
		switchMode(topic.target)
		return
	}
	ui.support.visit(func(message string) bool {
		return notify("Support development", message, 0x124) == 6
	}, func(link string) bool {
		result, _, _ := shell.NewProc("ShellExecuteW").Call(ui.hwnd, ptr(u16("open")), ptr(u16(link)), 0, 0, 1)
		if int(result) <= 32 {
			notify("Browser unavailable", "Windows could not open your browser. The public address is shown in About.", 0x30)
			return false
		}
		status("Asked Windows to open the public support page.")
		return true
	})
}
func layoutGuideAction() {
	h := ui.controls[idHelpOpen]
	provider, link := ui.support.destination()
	if ui.helpTopic == aboutTopic {
		visible(h, link != "")
		if link != "" {
			setText(h, "Support on "+provider)
		}
		return
	}
	visible(h, true)
	target := guideTopics[ui.helpTopic].target
	name := map[int]string{modeChecks: "Check Files", modeRepair: "Repair copies", modeRecovery: "Restore", modeProject: "Project Files", modeChats: "Chats", modeDeep: "Extract text", modeSessions: "Advanced tools", modeSettings: "Properties"}[target]
	setText(h, "Open "+name)
}
