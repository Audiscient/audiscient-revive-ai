//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const localAction = "Check file locally"
const prepareAction = "Prepare for ChatGPT"
const analysisAction = "Ask Codex or ChatGPT"
const countsAction = "Ask with counts only"
const pasteAction = "ChatGPT draft"

func startLocalCheck(a rowInfo, prepare bool) {
	action := localAction
	if prepare {
		action = prepareAction
	}
	runReview(a, action)
}

// A single copied download can be checked without treating its file name
// as a valid path for installation into a live profile.
func supportsQuestion(rel string) bool {
	return checkKind(rel) != "" || jsonSuffix.MatchString(rel) && (copyInput{Relative: rel}).supported()
}

func reviewSelection(ctx context.Context, a rowInfo, folder, live, action string) (fileReview, error) {
	ask := action == analysisAction || action == countsAction
	var r fileReview
	var e error
	if ask && (checkKind(a.rel) == "" || extraJSON(a.rel)) {
		if !supportsQuestion(a.rel) || !filepath.IsAbs(a.root) {
			return r, errors.New("Choose a supported local file")
		}
		r, e = checkDownloadReview(ctx, filepath.Join(a.root, a.rel))
	} else {
		r, e = checkOneLocally(ctx, a.root, a.rel, folder, live, action == prepareAction)
	}
	if e == nil && ask && a.digest != "" && a.digest != r.File.SHA256 {
		return fileReview{}, errors.New("The selected file changed or could not be verified. Rescan it before asking")
	}
	if ctx.Err() != nil {
		return fileReview{}, ctx.Err()
	}
	return r, e
}

func runReview(a rowInfo, action string) {
	if ui.busy {
		return
	}
	folder := textOf(ui.controls[idOut])
	live := textOf(ui.controls[idRoot])
	prepare := action == prepareAction
	dir := ui.easy.earlier
	var held repairBatch
	if ui.easy.plan() {
		held = ui.easy.batch.clone()
	}
	selected, _, _ := sendMessage.Call(ui.controls[idEasyList], lvmGetNext, ^uintptr(0), 2)
	if prepare {
		action = prepareAction
		msg := "Save a local diagnostic without raw file contents?"
		if checkKind(a.rel) == "ROLLOUT" {
			msg = "Save a local diagnostic and, if readable, a separate private chat reading?\n\nThe reading may include conversations, tool output and credentials. Review it before sharing."
		}
		if notify("Prepare for ChatGPT", msg+"\n\nNo data is uploaded. You choose what to share.\n\nSave in\n"+folder, 0x124) != 6 {
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	ui.easy.working = true
	begin(action + "…")
	go func() {
		var matches earlierResults
		if rootKey(a.root) == rootKey(live) {
			f := checkedFile(ctx, a.root, a.rel)
			matches, _ = bestBackups(ctx, live, folder, dir, ScanResult{Root: live, Findings: []Finding{f}}, repairBatch{}, progress())
		} else if held.Folder != "" {
			for _, it := range held.Items {
				if it.Held && it.Name == a.rel {
					held.Items = []repairItem{it}
					matches, _ = bestBackups(ctx, held.Root, held.Out, dir, ScanResult{}, held, progress())
					break
				}
			}
		}
		value, e := reviewSelection(ctx, a, folder, live, action)
		value.Checked = matches.Checked
		value.Backup = matches.lookup(a.rel, value.File.SHA256)
		if value.Backup.Usable {
			value.Summary = "Backup available    " + value.Backup.date() + "\r\n" + value.Backup.path() + "\r\n" + value.Backup.Detail + "\r\n\r\n" + value.Summary
		} else if value.Backup.Summary == "Backup for review" {
			value.Summary = value.Backup.description() + "\r\n\r\n" + value.Summary
		} else if matches.Checked > 0 {
			value.Summary += fmt.Sprintf("\r\n\r\nNo compatible replacement in %d backup folders.", matches.Checked)
		}
		emit(event{kind: "workflow", workflow: &workflowResult{action: action, row: int(int32(selected)), review: value, err: e}})
	}()
}
func finishLocalCheck(r fileReview) string {
	if r.Folder != "" {
		if notify("Local review ready", r.Summary+"\n\nNothing was uploaded. Open the folder?\n"+r.Folder, 0x24) == 6 {
			showEasyFolder(r.Folder)
		}
	} else {
		notify("Local file check", r.Summary+"\n\nCheck files again to refresh the backup comparison. This check makes no changes.", 0x40)
	}
	first, _, _ := strings.Cut(r.Summary, "\r\n")
	return first + ". No data uploaded."
}
