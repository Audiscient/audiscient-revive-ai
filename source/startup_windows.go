//go:build windows

package main

import (
	"context"
)

const (
	startupInspect = "Check Codex startup"
	startupApply   = "Set aside config"
	startupRestore = "Restore config"
	startupWatch   = "Check new settings"
	configTimer    = 314001
)

func startConfigCheck() {
	if ui.busy {
		return
	}
	v := &ui.easy
	if v.batch.heldCount() > 0 || v.batch.count(installedState) > 0 {
		if v.batch.Startup && v.hasBatch() {
			switchMode(modeRecovery)
			return
		}
		notify("Recovery already open", "Finish or return the current files first. Your existing recovery will stay open.", 0x40)
		return
	}
	root, out, dir := textOf(ui.controls[idRoot]), textOf(ui.controls[idOut]), v.earlier
	switchMode(modeChecks)
	ctx, cancel := context.WithCancel(context.Background())
	ui.cancelSalvage = cancel
	v.working = true
	begin("Looking for backups and checking config.toml…")
	go func() {
		info, e := inspectStartup(ctx, root, out, dir, progress())
		emit(event{kind: "workflow", workflow: &workflowResult{action: startupInspect, startup: info, err: e}})
	}()
}

func approveConfigMove(d startupReview, freshScan bool) bool {
	if !d.MayMove {
		notify("Startup check", d.prompt(), 0x40)
		return false
	}
	base, e := safeOutput(d.Out, d.Root)
	if e != nil {
		notify("Choose a safe save location", e.Error(), 0x30)
		return false
	}
	d.planned = proposeRun(base, "Repairs")
	if d.Options.lookup(configName, d.File.SHA256).Usable {
		prompt, flags := d.restorePrompt(), uintptr(0x134)
		if !freshScan {
			prompt += "\n\nYes restores this backup. No lets you review starting with fresh settings. Cancel leaves the file alone."
			flags = 0x233
		}
		switch notify("Restore config.toml from backup?", prompt, flags) {
		case 6:
			ui.easy.working = true
			begin("Verifying the settings backup and preserving the original…")
			go func() {
				b, e := restoreStartup(context.Background(), d, true)
				emit(event{kind: "workflow", workflow: &workflowResult{action: startupRestore, batch: b, matches: d.Options, err: e}})
			}()
			return true
		case 7:
			if freshScan {
				return false
			}
		default:
			return false
		}
	}
	if notify("Set aside invalid config.toml?", d.prompt(), 0x134) != 6 {
		return false
	}
	ui.easy.working = true
	begin("Verifying both safety copies…")
	go func() {
		b, e := moveStartup(context.Background(), d, true)
		emit(event{kind: "workflow", workflow: &workflowResult{action: startupApply, batch: b, matches: d.Options, err: e}})
	}()
	return true
}

func waitingConfig(b repairBatch) bool {
	return b.Startup && len(b.Items) == 1 && b.Items[0].Held
}
func watchConfig() {
	v := &ui.easy
	v.watchDigest = ""
	user32.NewProc("SetTimer").Call(ui.hwnd, configTimer, 1800, 0)
}
func checkConfigTimer() {
	v := &ui.easy
	if !waitingConfig(v.batch) {
		user32.NewProc("KillTimer").Call(ui.hwnd, configTimer)
		return
	}
	if ui.busy || v.watchPending {
		return
	}
	root, folder := v.batch.Root, v.batch.Folder
	v.watchPending = true
	go func() {
		digest, notice := recreatedConfig(root)
		emit(event{kind: "workflow", workflow: &workflowResult{action: startupWatch, watchDigest: digest, watchMessage: notice, watchFolder: folder}})
	}()
}
func observeConfig(r *workflowResult) {
	v := &ui.easy
	v.watchPending = false
	if ui.busy || !waitingConfig(v.batch) || v.batch.Folder != r.watchFolder {
		return
	}
	if r.watchDigest == "" || r.watchDigest != v.watchDigest {
		v.watchDigest = r.watchDigest
		return
	}
	user32.NewProc("KillTimer").Call(ui.hwnd, configTimer)
	item := &v.batch.Items[0]
	item.State = "New config"
	item.Note = r.watchMessage
	item.Held, item.Selected = false, false
	if simpleMode() {
		renderEasy()
		layout()
	}
	status(r.watchMessage)
}
