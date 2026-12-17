//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

func (v *easyView) picking() bool {
	if v.live != nil || v.copyView() {
		return false
	}
	if v.backupView() {
		return len(v.displayScan().Findings) > 0
	}
	if v.showingPlan {
		return ui.mode == modeRecovery && len(v.batch.Items) > 0
	}
	return (ui.mode == modeRepair || ui.mode == modeChecks) && len(v.displayScan().Findings) > 0
}
func (v *easyView) checksAt(pos int) (eligible, checked bool) {
	if v.copyView() {
		return false, false
	}
	if pos < 0 || pos >= len(v.order) {
		return
	}
	idx := v.order[pos]
	if idx < 0 {
		return
	}
	if v.showingPlan {
		if idx >= len(v.batch.Items) {
			return
		}
		r := v.batch.Items[idx]
		return r.State == readyState, r.Selected && r.State == readyState
	}
	if idx >= len(v.displayScan().Findings) {
		return
	}
	f := v.displayScan().Findings[idx]
	return v.canSelect(f), v.selection().selected(f)
}
func (v *easyView) setChecked(pos int, on bool) {
	ok, _ := v.checksAt(pos)
	if !ok {
		return
	}
	idx := v.order[pos]
	if v.showingPlan {
		v.batch.Items[idx].Selected = on
		return
	}
	f := v.displayScan().Findings[idx]
	p := v.selection()
	if *p == nil {
		*p = repairSelection{}
	}
	if on {
		(*p)[f.Relative] = f.SHA256
	} else {
		delete(*p, f.Relative)
	}
}
func (v *easyView) checkedCount() int {
	if v.showingPlan {
		return v.batch.selected()
	}
	return len(*v.selection())
}
func (v *easyView) bounds() (int, int) {
	start := v.page * resultsPageSize
	return start, min(len(v.order), start+resultsPageSize)
}
func (v *easyView) pageSelection() (n, total int) {
	start, end := v.bounds()
	for j := start; j < end; j++ {
		if ok, checked := v.checksAt(j); ok {
			total++
			if checked {
				n++
			}
		}
	}
	return
}
func (v *easyView) paintCheck(j int) {
	start, end := v.bounds()
	if j < start || j >= end {
		return
	}
	ok, on := v.checksAt(j)
	state := uint32(0)
	if ok {
		state = 0x1000
		if on {
			state = 0x2000
		}
	}
	list := ui.controls[idEasyList]
	prior, _, _ := sendMessage.Call(list, lvmFirst+44, uintptr(j-start), 0xf000)
	if uint32(prior) == state {
		return
	}
	c := lvitem{State: state, StateMask: 0xf000}
	old := v.rendering
	v.rendering = true
	sendMessage.Call(list, lvmSetItemState, uintptr(j-start), uintptr(unsafe.Pointer(&c)))
	v.rendering = old
}
func (v *easyView) markRows(first, last int, on bool) {
	if !v.picking() || ui.busy {
		return
	}
	start, end := v.bounds()
	if first > last {
		first, last = last, first
	}
	list := ui.controls[idEasyList]
	sendMessage.Call(list, wmSetRedraw, 0, 0)
	for j := max(start, first); j < min(end, last+1); j++ {
		v.setChecked(j, on)
		v.paintCheck(j)
	}
	sendMessage.Call(list, wmSetRedraw, 1, 0)
	invalidateRect.Call(list, 0, 0)
	easyDetails()
	refreshEasy()
}
func (v *easyView) togglePage() {
	n, t := v.pageSelection()
	start, end := v.bounds()
	if t > 0 {
		v.markRows(start, end-1, n != t)
	}
}
func (v *easyView) clearSelection() {
	if !v.picking() || ui.busy {
		return
	}
	if v.showingPlan {
		for i := range v.batch.Items {
			v.batch.Items[i].Selected = false
		}
	} else {
		*v.selection() = repairSelection{} // Explicitly cleared. Do not auto-select again.
	}
	start, end := v.bounds()
	v.markRows(start, end-1, false)
}

type boxSelection struct {
	armed, dragging, subtract bool
	start, current            point
	row, anchorTop, threshold int
}

var listNext = comctl.NewProc("DefSubclassProc")
var listCallback = syscall.NewCallback(selectionProc)

func hookSelection(h uintptr) {
	comctl.NewProc("SetWindowSubclass").Call(h, listCallback, 1, 0)
}
func itemBox(h uintptr, row int) (rect, bool) {
	var b rect
	if row < 0 {
		return b, false
	}
	ok, _, _ := sendMessage.Call(h, lvmFirst+14, uintptr(row), uintptr(unsafe.Pointer(&b)))
	return b, ok != 0
}
func pickRowAt(h uintptr, pt point) (int, uint32) {
	hit := struct {
		pt               point
		flags            uint32
		item, sub, group int32
	}{pt: pt}
	row, _, _ := sendMessage.Call(h, lvmFirst+57, 0, uintptr(unsafe.Pointer(&hit)))
	if int32(row) >= 0 {
		return int(int32(row)), hit.flags
	}
	// Empty space following the last column is still on the same row.
	top, _, _ := sendMessage.Call(h, lvmFirst+39, 0, 0)
	box, ok := itemBox(h, int(top))
	if !ok || box.Bottom <= box.Top || pt.Y < box.Top {
		return -1, 0
	}
	return int(top) + int((pt.Y-box.Top)/(box.Bottom-box.Top)), 0
}
func moveBox(h uintptr, pt point) {
	v := &ui.easy
	d := &v.drag
	if !d.armed {
		return
	}
	x, y := int(pt.X-d.start.X), int(pt.Y-d.start.Y)
	if !d.dragging && max(max(x, -x), max(y, -y)) < d.threshold {
		return
	}
	if !d.dragging {
		d.dragging = true
		user32.NewProc("SetTimer").Call(h, 610, 65, 0)
	}
	d.current = pt
	invalidateRect.Call(h, 0, 0)
	updateWindow.Call(h)
}
func finishBox(h uintptr, commit bool) {
	v := &ui.easy
	d := v.drag
	if !d.armed {
		return
	}
	v.drag = boxSelection{}
	user32.NewProc("KillTimer").Call(h, 610)
	user32.NewProc("ReleaseCapture").Call()
	invalidateRect.Call(h, 0, 0)
	if !commit || !d.dragging || ui.busy || !v.picking() {
		return
	}
	top, _, _ := sendMessage.Call(h, lvmFirst+39, 0, 0)
	box, ok := itemBox(h, int(top))
	if !ok || box.Bottom <= box.Top {
		return
	}
	var bounds rect
	getClientRect.Call(h, uintptr(unsafe.Pointer(&bounds)))
	y := max(box.Top, min(d.current.Y, bounds.Bottom-1))
	last := int(top) + int((y-box.Top)/(box.Bottom-box.Top))
	start, end := v.bounds()
	anchor := min(end-1, start+d.row)
	v.markRows(anchor, min(start+last, end-1), !d.subtract)
}
func paintBox(h uintptr) {
	d := ui.easy.drag
	if !d.dragging {
		return
	}
	var bounds rect
	getClientRect.Call(h, uintptr(unsafe.Pointer(&bounds)))
	a := d.start
	if r, ok := itemBox(h, d.row); ok {
		a.Y += r.Top - int32(d.anchorTop)
	}
	b := d.current
	c := rect{max(0, min(a.X, b.X)), max(0, min(a.Y, b.Y)), min(bounds.Right, max(a.X, b.X)+1), min(bounds.Bottom, max(a.Y, b.Y)+1)}
	c.Right = max(c.Right, c.Left+int32(scale(5)))
	c.Bottom = max(c.Bottom, c.Top+int32(scale(3)))
	dc, _, _ := user32.NewProc("GetDC").Call(h)
	if dc == 0 {
		return
	}
	col := rgb(41, 240, 207)
	if d.subtract {
		col = rgb(255, 181, 86)
	}
	brush, _, _ := createBrush.Call(col)
	for i := 0; i < max(2, scale(2)); i++ {
		user32.NewProc("FrameRect").Call(dc, uintptr(unsafe.Pointer(&c)), brush)
		c.Left++
		c.Right--
		c.Top++
		c.Bottom--
	}
	deleteObject.Call(brush)
	user32.NewProc("ReleaseDC").Call(h, dc)
}
func selectionProc(h uintptr, msg uint32, w, l, id, data uintptr) uintptr {
	v := &ui.easy
	d := &v.drag
	pt := point{int32(int16(l)), int32(int16(l >> 16))}
	switch msg {
	case 0x201: // Pressing the checkbox toggles just that row. Text begins a box.
		if !ui.busy && v.picking() && len(v.order) > 0 {
			row, flags := pickRowAt(h, pt)
			if row < 0 {
				break
			}
			start, end := v.bounds()
			if end <= start {
				break
			}
			row = min(row, end-start-1)
			setFocus.Call(h)
			item := lvitem{State: 3, StateMask: 3}
			sendMessage.Call(h, lvmSetItemState, uintptr(row), uintptr(unsafe.Pointer(&item)))
			if flags&8 != 0 {
				if ok, checked := v.checksAt(start + row); ok {
					v.markRows(start+row, start+row, !checked)
				}
				return 0
			}
			if box, ok := itemBox(h, row); ok {
				*d = boxSelection{armed: true, subtract: w&8 != 0, start: pt, current: pt, row: row, anchorTop: int(box.Top), threshold: max(3, scale(4))}
				user32.NewProc("SetCapture").Call(h)
				return 0
			}
		}
	case 0x200:
		if d.armed {
			moveBox(h, pt)
			return 0
		}
	case 0x202:
		if d.armed {
			moveBox(h, pt)
			finishBox(h, true)
			return 0
		}
	case 0x215, 0x1f:
		finishBox(h, false)
	case 0x113:
		if w == 610 && d.dragging {
			var b rect
			getClientRect.Call(h, uintptr(unsafe.Pointer(&b)))
			dy := 0
			if d.current.Y <= int32(scale(24)) {
				dy = -scale(25)
			} else if d.current.Y >= b.Bottom-int32(scale(12)) {
				dy = scale(25)
			}
			if dy != 0 {
				sendMessage.Call(h, lvmFirst+20, 0, uintptr(int32(dy)))
				invalidateRect.Call(h, 0, 0)
			}
			return 0
		}
	case 0x100:
		if w == 27 && d.armed {
			finishBox(h, false)
			return 0
		}
		if !ui.busy && v.picking() {
			if w == 32 {
				row, _, _ := sendMessage.Call(h, lvmGetNext, ^uintptr(0), 2)
				if int32(row) >= 0 {
					pos := v.page*resultsPageSize + int(row)
					_, on := v.checksAt(pos)
					v.markRows(pos, pos, !on)
				}
				return 0
			}
			if w == 'A' {
				key, _, _ := user32.NewProc("GetKeyState").Call(0x11)
				if key&0x8000 != 0 {
					start, end := v.bounds()
					v.markRows(start, end-1, true)
					return 0
				}
			}
		}
	case 0xf:
		if d.dragging {
			r, _, _ := listNext.Call(h, uintptr(msg), w, l)
			paintBox(h)
			return r
		}
	}
	r, _, _ := listNext.Call(h, uintptr(msg), w, l)
	return r
}
