//go:build windows

package main

type colorDraw struct {
	hdr        nmhdr
	stage      uint32
	dc         uintptr
	area       rect
	item       uintptr
	state      uint32
	param      uintptr
	text, back uint32
	sub        int32
}

func tintResult(d *colorDraw) uintptr {
	if d.stage == 1 || d.stage == 0x10001 {
		return 0x20
	}
	if d.stage != 0x30001 {
		return 0
	}
	d.back = uint32(surface)
	d.text = uint32(ink)
	if d.item%2 == 1 {
		d.back = uint32(rgb(27, 36, 52))
	}
	if d.hdr.IDFrom == idEasyList {
		v := &ui.easy
		if v.picking() {
			if _, checked := v.checksAt(int(d.item) + v.page*resultsPageSize); checked {
				d.back = uint32(sea)
				d.text = uint32(mint)
			}
		}
	}
	if d.hdr.IDFrom != idEasyList || d.sub != 0 {
		return 0
	}
	v := &ui.easy
	i := int(d.item)
	label := ""
	if v.live != nil {
		if i >= 0 && i < len(v.live.rows) {
			label = v.live.rows[i]
		}
	} else if i += v.page * resultsPageSize; i >= 0 && i < len(v.order) {
		pos := v.order[i]
		if v.copyView() {
			if pos >= 0 && pos < len(v.copies.Files) {
				r := v.copies.Files[pos]
				label = r.State
				if r.Omitted > 0 {
					label = "Review"
				}
			}
		} else if v.showingPlan {
			if pos >= 0 && pos < len(v.batch.Items) {
				label = v.batch.Items[pos].State
				if label == readyState && v.batch.Items[pos].Lost > 0 {
					label = "Review"
				}
			}
		} else if pos >= 0 && pos < len(v.displayScan().Findings) {
			label = fileLabel(v.displayScan().Findings[pos])
		}
	}
	switch label {
	case "Damaged", "Check now", "Needs backup":
		d.text = uint32(coral)
		d.back = uint32(rgb(62, 33, 47))
	case "Passed", "Healthy", "Verified", readyState, installedState:
		d.text = uint32(mint)
		d.back = uint32(rgb(21, 57, 58))
	case "Format error", "Check only", "Recoverable", "Unsupported", "Format valid", "NUL padding", "Invalid syntax", "Review", "Needs review", "Not checked", "Skipped", "Preserved", "Undone":
		d.text = uint32(amber)
		d.back = uint32(rgb(60, 47, 30))
	case "Checking", "Queued", "Readable", approvedLabel:
		d.text = uint32(cyan)
		d.back = uint32(rgb(22, 49, 75))
	}
	return 0
}
