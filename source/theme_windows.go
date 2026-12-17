//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"
)

// Dark surfaces share a small semantic palette. Every color-coded status
// also has a text label, and checkbox state remains available to Windows.
var (
	night   = rgb(14, 18, 27)
	surface = rgb(23, 30, 44)
	raised  = rgb(32, 42, 59)
	stroke  = rgb(50, 64, 84)
	ink     = rgb(227, 235, 248)
	dim     = rgb(161, 178, 201)
	mint    = rgb(72, 236, 202)
	cyan    = rgb(109, 197, 255)
	violet  = rgb(177, 151, 255)
	amber   = rgb(255, 196, 103)
	coral   = rgb(255, 135, 148)
	sea     = rgb(20, 57, 60)
)

func fillArea(dc uintptr, b rect, color uintptr) {
	br, _, _ := createBrush.Call(color)
	user32.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&b)), br)
	deleteObject.Call(br)
}
func textArea(dc uintptr, b rect, s string, font, col, flags uintptr) {
	prev, _, _ := gdi.NewProc("SelectObject").Call(dc, font)
	setBkMode.Call(dc, 1)
	setTextColor.Call(dc, col)
	user32.NewProc("DrawTextW").Call(dc, ptr(u16(s)), 0xffffffff, uintptr(unsafe.Pointer(&b)), flags|0x800)
	gdi.NewProc("SelectObject").Call(dc, prev)
}
func rounded(dc uintptr, b rect, fill, border uintptr, r int) {
	brush, _, _ := createBrush.Call(fill)
	pen, _, _ := gdi.NewProc("CreatePen").Call(0, px(1), border)
	a, _, _ := gdi.NewProc("SelectObject").Call(dc, brush)
	p, _, _ := gdi.NewProc("SelectObject").Call(dc, pen)
	gdi.NewProc("RoundRect").Call(dc, uintptr(b.Left), uintptr(b.Top), uintptr(b.Right), uintptr(b.Bottom), px(r), px(r))
	gdi.NewProc("SelectObject").Call(dc, p)
	gdi.NewProc("SelectObject").Call(dc, a)
	deleteObject.Call(pen)
	deleteObject.Call(brush)
}
func lineDC(dc uintptr, color uintptr, width int, pts ...point) {
	pen, _, _ := gdi.NewProc("CreatePen").Call(0, px(width), color)
	a, _, _ := gdi.NewProc("SelectObject").Call(dc, pen)
	gdi.NewProc("Polyline").Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	gdi.NewProc("SelectObject").Call(dc, a)
	deleteObject.Call(pen)
}
func unit(n int) int32 { return int32(scale(n)) }
func markBox(dc uintptr, x, y int32, state uintptr) {
	bg, edge := surface, dim
	if state != 0 {
		bg, edge = mint, mint
	}
	rounded(dc, rect{x, y, x + unit(17), y + unit(17)}, bg, edge, 6)
	if state == 1 {
		lineDC(dc, night, 2, point{x + unit(4), y + unit(8)}, point{x + unit(7), y + unit(12)}, point{x + unit(13), y + unit(5)})
	}
	if state == 2 {
		fillArea(dc, rect{x + unit(4), y + unit(7), x + unit(13), y + unit(10)}, night)
	}
}
func themeButton(d *drawControl) bool {
	if d.dc == 0 {
		return false
	}
	if d.kind == 1 && d.data >= 801 && d.data <= 802 {
		bg, fg := night, ink
		if d.state&0x41 != 0 {
			bg, fg = sea, mint
		}
		fillArea(d.dc, d.area, bg)
		textArea(d.dc, d.area, []string{"File", "Help"}[d.data-801], ui.baseFont, fg, 1|4|32)
		return true
	}
	if d.kind == 5 && int(d.id) == idBadge {
		return drawWelcome(d)
	}
	if d.kind == 5 && int(d.id) == idWordmark {
		dc := d.dc
		fillArea(dc, d.area, night)
		rounded(dc, rect{0, unit(3), unit(31), unit(34)}, sea, rgb(34, 112, 107), 11)
		lineDC(dc, mint, 2, point{unit(8), unit(17)}, point{unit(14), unit(23)}, point{unit(24), unit(12)})
		// Two lines keep the full product name clear of the five navigation tabs.
		textArea(dc, rect{unit(42), 0, d.area.Right, unit(15)}, strings.ToUpper(brandName), ui.smallFont, mint, 4|32)
		textArea(dc, rect{unit(41), unit(14), d.area.Right, d.area.Bottom}, toolName, ui.brandFont, ink, 4|32)
		return true
	}
	if d.kind != 4 {
		return false
	}
	id := int(d.id)
	if id == idCredit {
		return paintCredit(d)
	}
	tab, active := true, false
	switch id {
	case idModeChecks:
		active = ui.mode == modeChecks
	case idModeRepair:
		active = ui.mode == modeRepair || ui.mode == modeDeep
	case idModeRecovery:
		active = ui.mode == modeRecovery || ui.mode == modeSessions
	case idModeChats:
		active = ui.mode == modeChats
	case idModeProject:
		active = ui.mode == modeProject
	default:
		tab = id >= idHelpFirst && id <= idHelpLast
		active = tab && id-idHelpFirst == ui.helpTopic
	}
	primary := id == idInstallGo || id == idMarkOK || id == idExplainRescan || id == idSendCodex || id == idCopyAnswer || id == idPrefSave || id == idHelpOpen || id == idEasyMain || id == idEasyScan && ui.easy.scan.Root == "" || id == idChatFind || id == idSalvageStart || id == idFindNext
	bg, fg, border, font := raised, ink, stroke, ui.baseFont
	if tab {
		bg, fg, border = night, dim, night
	}
	if active {
		bg, fg, border, font = sea, mint, rgb(31, 106, 100), ui.actionFont
	}
	if primary {
		bg, fg, border, font = mint, night, mint, ui.actionFont
	}
	if id == idEasyClean || id == idReturnFiles {
		fg = amber
	}
	if d.state&1 != 0 {
		bg, fg, border = rgb(18, 87, 85), ink, mint
	}
	if d.state&4 != 0 {
		bg, fg, border = surface, rgb(122, 139, 160), raised
	}
	if d.state&16 != 0 {
		border = cyan
	}
	dc, b := d.dc, d.area
	fillArea(dc, b, night)
	rounded(dc, b, bg, border, 12)
	if active && d.state&4 == 0 {
		if id >= idHelpFirst {
			fillArea(dc, rect{1, unit(8), unit(4), b.Bottom - unit(8)}, mint)
		} else {
			fillArea(dc, rect{unit(13), b.Bottom - unit(3), b.Right - unit(13), b.Bottom - 1}, mint)
		}
	}
	textArea(dc, b, textOf(d.window), font, fg, 1|4|32|0x8000)
	if d.state&16 != 0 {
		b.Left += unit(3)
		b.Top += unit(3)
		b.Right -= unit(3)
		b.Bottom -= unit(3)
		user32.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&b)))
	}
	return true
}

type menuMetrics struct {
	kind, id, index, width, height uint32
	data                           uintptr
}

func darkMenus(h uintptr) {
	var mi struct {
		size, mask, style, max uint32
		brush                  uintptr
		help                   uint32
		data                   uintptr
	}
	mi.size = uint32(unsafe.Sizeof(mi))
	mi.mask = 2
	mi.brush = ui.brush
	user32.NewProc("SetMenuInfo").Call(h, uintptr(unsafe.Pointer(&mi)))
	for i := 0; i < 2; i++ {
		var item struct {
			size, mask, style, state, id uint32
			sub, check, off, data, text  uintptr
			n                            uint32
			bitmap                       uintptr
		}
		item.size = uint32(unsafe.Sizeof(item))
		item.mask = 0x100 | 0x20
		item.style = 0x100
		item.data = uintptr(801 + i)
		user32.NewProc("SetMenuItemInfoW").Call(h, uintptr(i), 1, uintptr(unsafe.Pointer(&item)))
	}
}
func darkCaption() {
	dwm := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	if dwm.Find() != nil {
		return
	}
	for _, x := range []struct {
		key   uintptr
		value uint32
	}{{20, 1}, {35, uint32(night)}, {36, uint32(ink)}} {
		dwm.Call(ui.hwnd, x.key, uintptr(unsafe.Pointer(&x.value)), 4)
	}
}

type drawPaint struct {
	dc              uintptr
	erase           int32
	area            rect
	restore, update int32
	info            [32]byte
}

var surfaceCallback = syscall.NewCallback(surfaceProc)

func themeSurface(h, kind uintptr) {
	comctl.NewProc("SetWindowSubclass").Call(h, surfaceCallback, kind, 0)
}
func surfaceProc(h uintptr, m uint32, w, l, id, data uintptr) uintptr {
	if m == 0x14 {
		return 1
	}
	if m == 0x0f || m == 0x318 || m == 0x317 {
		dc := w
		var paint drawPaint
		if m == 0x0f {
			dc, _, _ = user32.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&paint)))
			defer user32.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&paint)))
		}
		if dc == 0 {
			return 0
		}
		var box rect
		getClientRect.Call(h, uintptr(unsafe.Pointer(&box)))
		if id == 1 {
			fillArea(dc, box, night)
			state, _, _ := sendMessage.Call(h, 0xf0, 0, 0)
			markBox(dc, unit(2), (box.Bottom-unit(17))/2, state)
			box.Left = unit(27)
			enabled, _, _ := user32.NewProc("IsWindowEnabled").Call(h)
			col := ink
			if enabled == 0 {
				col = dim
			}
			textArea(dc, box, textOf(h), ui.baseFont, col, 4|32|0x8000)
			if focus, _, _ := user32.NewProc("GetFocus").Call(); focus == h {
				user32.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&box)))
			}
		} else {
			fillArea(dc, box, raised)
			n, _, _ := sendMessage.Call(h, 0x1200, 0, 0)
			for i := 0; i < int(n) && i < 40; i++ {
				var cell rect
				ok, _, _ := sendMessage.Call(h, 0x1207, uintptr(i), uintptr(unsafe.Pointer(&cell)))
				if ok == 0 {
					continue
				}
				var buf [128]uint16
				var it struct {
					mask, width  uint32
					text         *uint16
					bmp          uintptr
					count, fmt   int32
					param        uintptr
					image, order int32
					filter       uint32
					pfilter      uintptr
					state        uint32
				}
				it.mask = 2
				it.text = &buf[0]
				it.count = int32(len(buf))
				sendMessage.Call(h, 0x120b, uintptr(i), uintptr(unsafe.Pointer(&it)))
				cell.Left += unit(7)
				textArea(dc, cell, syscall.UTF16ToString(buf[:]), ui.actionFont, ink, 4|32|0x8000)
			}
		}
		return 0
	}
	r, _, _ := listNext.Call(h, uintptr(m), w, l)
	if id == 1 && (m == 0xf1 || m == 0x202 || m == 0x101 || m == 7 || m == 8 || m == 10 || m == 12) {
		invalidateRect.Call(h, 0, 0)
	}
	return r
}
func themeList(h uintptr) {
	ux.NewProc("SetWindowTheme").Call(h, ptr(u16("DarkMode_Explorer")), 0)
	sendMessage.Call(h, lvmFirst+1, 0, surface)
	sendMessage.Call(h, lvmFirst+36, 0, ink)
	sendMessage.Call(h, lvmFirst+38, 0, surface)
	hdr, _, _ := sendMessage.Call(h, lvmFirst+31, 0, 0)
	if hdr != 0 {
		themeSurface(hdr, 2)
	}
	// Keep the true native checkbox and list semantics. A small image list
	// establishes a consistent, comfortable row height on different displays.
	icons, _, _ := comctl.NewProc("ImageList_Create").Call(1, px(28), 0x20, 1, 1)
	if icons != 0 {
		sendMessage.Call(h, lvmFirst+3, 1, icons)
	}
}

// Replace just the two glyphs in the list's native state image list. This
// keeps Windows hit tests and keyboard/accessibility states in sync, even if
// the system uses a larger DPI than the app's effective layout.
func themeChecks(h uintptr) {
	list, _, _ := sendMessage.Call(h, lvmFirst+2, 2, 0)
	if list == 0 {
		return
	}
	dc, _, _ := user32.NewProc("GetDC").Call(h)
	if dc == 0 {
		return
	}
	defer user32.NewProc("ReleaseDC").Call(h, dc)
	mem, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		return
	}
	defer gdi.NewProc("DeleteDC").Call(mem)
	size := unit(25)
	bmp, _, _ := gdi.NewProc("CreateCompatibleBitmap").Call(dc, uintptr(size*2), uintptr(size))
	if bmp == 0 {
		return
	}
	defer deleteObject.Call(bmp)
	old, _, _ := gdi.NewProc("SelectObject").Call(mem, bmp)
	key := rgb(255, 0, 255)
	fillArea(mem, rect{0, 0, 2 * size, size}, key)
	markBox(mem, unit(4), unit(4), 0)
	markBox(mem, size+unit(4), unit(4), 1)
	gdi.NewProc("SelectObject").Call(mem, old)
	ok, _, _ := comctl.NewProc("ImageList_SetIconSize").Call(list, uintptr(size), uintptr(size))
	if ok == 0 {
		return
	}
	n, _, _ := comctl.NewProc("ImageList_AddMasked").Call(list, bmp, key)
	if int32(n) != 0 {
		sendMessage.Call(h, lvmSetExtended, 4, 0)
		sendMessage.Call(h, lvmSetExtended, 4, 4)
		return
	}
	sendMessage.Call(h, lvmFirst+3, 2, list)
}
