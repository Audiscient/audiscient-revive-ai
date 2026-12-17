//go:build windows

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
	"unsafe"
)

type liveCheck struct {
	rows                 []string
	checked, bad, review int
	total                int
}

func runLiveCheck(ctx context.Context, root string, ix *scanIndex) (ScanResult, error) {
	var pending []checkNotice
	var last time.Time
	flush := func() {
		if len(pending) > 0 {
			emit(event{updates: pending})
			pending = nil
			last = time.Now()
		}
	}
	result, e := checkFilesLive(ctx, root, nil, func(n checkNotice) {
		pending = append(pending, n)
		if time.Since(last) > 45*time.Millisecond || len(pending) >= 80 || (n.Index == 0 && n.Stage != "Queued") {
			flush()
		}
	}, ix)
	if e == nil {
		flush()
	}
	return result, e
}
func beginLiveCheck() {
	v := &ui.easy
	v.live = &liveCheck{}
	v.rendering = true
	list := ui.controls[idEasyList]
	sendMessage.Call(list, lvmDeleteAll, 0, 0)
	sendMessage.Call(list, lvmSetExtended, 4, 0)
	sendMessage.Call(ui.controls[idScanMeter], 0x401, 0, 100<<16)
	sendMessage.Call(ui.controls[idScanMeter], 0x402, 0, 0)
	v.rendering = false
}
func liveVisibility() {
	v := &ui.easy
	if v.live == nil {
		return
	}
	for _, id := range []int{idReviewQueue, idMarkOK, idExplainFolder, idExplain, idRevealOriginal, idShowBackup, idPickPage, idPickClear, idBadge, idReturnFiles, idEasyMain, idEasyScan, idEasyNext, idEasyPrev, idEasyBackup, idFind, idEasyFilter, idEasyFolder, idEasyRetry, idEasyUndo, idEasyClean} {
		visible(ui.controls[id], false)
	}
	for _, k := range []string{"detailLabel", "easyPages", "easyEmpty", "easyTip"} {
		visible(ui.labels[k], false)
	}
	visible(ui.labels["detail"], true)
	visible(ui.controls[idEasyList], true)
	setEnabled(idEasyList, true)
	visible(ui.controls[idEasyStop], true)
	setEnabled(idEasyStop, true)
	visible(ui.controls[idScanMeter], true)
	if len(v.live.rows) == 0 {
		setText(ui.labels["easyTitle"], "Looking for files…")
		setText(ui.labels["easyHelp"], "Each file appears as soon as it is found.")
		setText(ui.labels["detail"], "Checking the folder structure. No files will be changed.")
	}
}
func renderScanEvents(updates []checkNotice) {
	v := &ui.easy
	live := v.live
	if live == nil || ui.mode != modeChecks {
		return
	}
	list := ui.controls[idEasyList]
	v.rendering = true
	sendMessage.Call(list, wmSetRedraw, 0, 0)
	focusIndex := -1
	for _, u := range updates {
		f := u.File
		state, note := u.Stage, "Waiting to check"
		insert := u.Stage == "Queued"
		if insert {
			if u.Index != len(live.rows) {
				continue
			}
			live.rows = append(live.rows, state)
		} else if u.Index < 0 || u.Index >= len(live.rows) {
			continue
		}
		if u.Total > 0 {
			live.total = u.Total
		}
		if u.Stage == "Checking" {
			note = "Reading file…"
		}
		if u.Stage == "Checked" {
			state = fileLabel(f)
			note = plainAction(f)
			if f.Reused {
				note = "Indexed • unchanged since the last check"
			}
			live.checked++
			if f.VerifiedIssue {
				live.bad++
			} else if f.Status != healthy && f.Status != readable {
				live.review++
			}
		}
		live.rows[u.Index] = state
		for ix, s := range []string{state, filepath.Base(f.Relative), f.Kind, note} {
			if !insert && (ix == 1 || ix == 2) {
				continue
			}
			row := lvitem{Mask: 1, Item: int32(u.Index), SubItem: int32(ix), Text: u16(s)}
			if insert && ix == 0 {
				sendMessage.Call(list, lvmInsertItem, 0, uintptr(unsafe.Pointer(&row)))
			} else {
				sendMessage.Call(list, lvmSetItemText, uintptr(u.Index), uintptr(unsafe.Pointer(&row)))
			}
		}
		focusIndex = u.Index
	}
	if focusIndex >= 0 && ui.prefs.Follow {
		sendMessage.Call(list, lvmFirst+19, uintptr(focusIndex), 0)
	}
	sendMessage.Call(list, wmSetRedraw, 1, 0)
	invalidateRect.Call(list, 0, 0)
	v.rendering = false
	current := updates[len(updates)-1]
	title := fmt.Sprintf("Discovering files    /    %d found", len(live.rows))
	if live.total > 0 {
		pc := 100 * live.checked / live.total
		title = fmt.Sprintf("%d of %d checked     %d damaged     %d to review", live.checked, live.total, live.bad, live.review)
		sendMessage.Call(ui.controls[idScanMeter], 0x402, uintptr(pc), 0)
	}
	setText(ui.labels["easyTitle"], title)
	setText(ui.labels["easyHelp"], current.Stage+"    /    "+filepath.Base(current.File.Relative))
	setText(ui.labels["detail"], current.File.Relative+"\r\n"+current.File.Detail)
	status("Your files stay in place during the check.")
	updateWindow.Call(list)
}
