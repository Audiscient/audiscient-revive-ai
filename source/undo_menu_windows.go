package main

import (
	"fmt"
	"path/filepath"
)

const inspectUndoAction = "Verify last restore"

func historyNotice(root, out string) string {
	if root == "" || out == "" {
		return ""
	}
	h, e := readHistory(root, out)
	if e != nil && len(h.raw) > 0 {
		return "Could not verify the restore receipt. Keep the original copies and use the original Windows account."
	}
	if h.pending() {
		return interruptionHint
	}
	return ""
}
func startUndoReview() {
	if ui.busy {
		return
	}
	root, out := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])
	ui.easy.working = true
	begin("Checking the saved originals and current files…")
	go func() {
		result := &workflowResult{action: inspectUndoAction}
		result.undoInfo, result.err = reviewUndo(root, out)
		emit(event{kind: "workflow", workflow: result})
	}()
}
func finishUndoReview(v undoReview, err error) {
	b := v.Batch
	prefix := ""
	if v.Pending {
		prefix = "The last operation was interrupted.\n\n"
	}
	if v.Already > 0 {
		prefix += fmt.Sprintf("%d already match their originals. These will stay in place.\n\n", v.Already)
	}
	if v.Missing > 0 {
		prefix += fmt.Sprintf("%d are still in Safety. Use File > Reopen safety folder for those files.\n%s\n\n", v.Missing, b.Folder)
	}
	if err != nil || len(b.Items) == 0 {
		if err != nil {
			prefix += err.Error()
		} else {
			prefix += "No installed replacements need undoing."
		}
		if v.Pending && b.undoToken != "" {
			if notify("Review interruption", prefix+"\n\nKeep all current files as they are and close this undo record? This ends automatic Undo for this run. Originals stay in\n"+filepath.Join(b.Folder, "Originals"), 0x134) == 6 {
				if e := acknowledgeHistory(b, true); e != nil {
					notify("Could not close the record", e.Error(), 0x30)
					return
				}
				status("Record closed. All current files and originals kept.")
			} else {
				status(interruptionHint)
			}
		} else {
			status("No changes made.")
			notify("Undo last restore", prefix, 0x40)
		}
		return
	}
	if ui.easy.hasBatch() && ui.easy.batch.heldCount() > 0 && !v.Pending {
		notify("Recovery already open", "Finish the open safety-folder recovery first. No files changed.", 0x30)
		return
	}
	if notify("Undo last restore?", prefix+batchPrompt(b, batchUndo), 0x134) != 6 {
		status("Undo canceled. No files changed.")
		return
	}
	ui.easy.working = true
	begin("Undoing the last restore…")
	go func() {
		e := b.act(batchUndo, true, progress())
		emit(event{kind: "workflow", workflow: &workflowResult{action: batchUndo, batch: b, err: e}})
	}()
}
