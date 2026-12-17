//go:build windows

package main

import (
	"context"
	"syscall"
	"unsafe"
)

const checkJSONAction = "Check JSON file"

func pickJSONFile() {
	if ui.busy {
		return
	}
	var buf [32768]uint16
	var filter []uint16
	for _, s := range []string{"JSON and JSON Lines (*.json, *.jsonl, *.ndjson, *.zst)", "*.json;*.jsonl;*.ndjson;*.zst", "All files (identify locally)", "*.*", ""} {
		v, _ := syscall.UTF16FromString(s)
		filter = append(filter, v...)
	}
	of := openFileName{Size: uint32(unsafe.Sizeof(openFileName{})), Owner: ui.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16("Check one JSON or JSON Lines file without changing it"), Flags: 0x1000 | 0x800 | 8 | 0x80000 | 4 | 0x02000000}
	ok, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	if ok != 0 {
		startJSONFile(syscall.UTF16ToString(buf[:]))
	}
}
func startJSONFile(path string) {
	if ui.busy {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.easy.working = true
	begin("Checking the selected JSON file locally…")
	go func() {
		r, e := checkDownloadReview(ctx, path)
		emit(event{kind: "workflow", workflow: &workflowResult{action: checkJSONAction, review: r, err: e}})
	}()
}
