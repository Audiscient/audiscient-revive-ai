//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestBackupDialogIsFolderPicker(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		t.Fatalf("CoInitializeEx: %x", hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	initial := filepath.Join(t.TempDir(), "December manual copy", ".codex")
	put(t, initial, "config.toml", []byte("a=3\n"))
	dlg := newBackupDialog("Select a backup folder", initial)
	if dlg == nil {
		t.Fatal("no native folder dialog")
	}
	defer dlg.release()
	var flags uint32
	const required = 0x20 | 0x40 | 0x8 | 0x800 | 0x100000 | 0x2000000 | 0x10000000
	if !dlg.call(10, uintptr(unsafe.Pointer(&flags))) || flags&required != required {
		t.Fatalf("wrong options %x", flags)
	}
	var item *winObject
	if !dlg.call(13, uintptr(unsafe.Pointer(&item))) || item == nil {
		t.Fatal("initial folder unavailable")
	}
	defer item.release()
	if p := shellFolderPath(item); !sameFolder(p, initial) {
		t.Fatalf("wrong initial folder %q", p)
	}
}

func exerciseManualBackup(t *testing.T, root string, shown, enabled func(int) bool) {
	t.Helper()
	v := &ui.easy
	origPicker := browseBackup
	originalOut := textOf(ui.controls[idOut])
	origSettings, origPrefs, origDigest := ui.settingsPath, ui.prefs, ui.settingsDigest
	defer func() {
		browseBackup = origPicker
		ui.settingsPath, ui.prefs, ui.settingsDigest = origSettings, origPrefs, origDigest
		v.setEarlier("")
		*v = easyView{}
		setText(ui.controls[idRoot], root)
		setText(ui.controls[idOut], originalOut)
		switchMode(modeChecks)
		renderEasy()
		layout()
	}()
	absent := filepath.Join(t.TempDir(), "missing")
	out := t.TempDir()
	ui.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	ui.prefs.OnlyIssues = true
	setText(ui.controls[idRoot], absent)
	setText(ui.controls[idOut], out)
	wrapper := filepath.Join(t.TempDir(), "December copy")
	dir := filepath.Join(wrapper, ".codex")
	bad := []byte("model=\"demo5\"\n\x00\x00")
	path := put(t, dir, "config.toml", bad)
	other := put(t, dir, "settings.json", []byte("{}"))
	second := filepath.Join(t.TempDir(), "Renamed backup")
	name := roll("manual") + ".zst"
	raw, err := encodeCheckedLog(name, []byte(verifiedMsg+strings.Repeat("\x00", 396)+"\n"+verifiedReply))
	if err != nil {
		t.Fatal(err)
	}
	zst := put(t, second, name, raw)
	pick := wrapper
	dialogs := 0
	browseBackup = func(title, initial string) string { dialogs++; return pick }
	if !v.home() || !shown(idOpenBackup) || !enabled(idOpenBackup) || !shown(idAddEarlier) {
		t.Fatal("missing direct folder control")
	}
	rectOf := func(id int) rect {
		var r rect
		user32.NewProc("GetWindowRect").Call(ui.controls[id], uintptr(unsafe.Pointer(&r)))
		return r
	}
	if !shown(idExplainFolder) || rectOf(idOpenBackup).Right >= rectOf(idExplainFolder).Left || rectOf(idExplainFolder).Right-rectOf(idExplainFolder).Left < unit(150) {
		t.Fatal("copies folder layout")
	}
	if a, b := rectOf(idEasyScan), rectOf(idOpenBackup); a.Right > b.Left || b.Right-b.Left < unit(195) {
		t.Fatal("button overlap", a, b)
	}
	command(idOpenBackup, 0)
	earlierUIWait(t)
	if dialogs != 1 || !v.separateBackup() || v.earlier != dir || v.home() || !v.backupView() || v.scan.Root != "" || v.matches.Plan != nil || textOf(ui.controls[idRoot]) != absent {
		t.Fatal("backup became a live profile", v.earlier, v.scan.Root)
	}
	if len(v.order) != 1 || len(v.displayScan().Findings) != 2 || shown(idEasyBackup) || shown(idMoveChecked) || shown(idFind) || !shown(idOpenBackup) || !shown(idShowBackup) || !shown(idEasyMain) {
		t.Fatal("manual result controls", len(v.order), textOf(ui.labels["status"]))
	}
	exerciseQuestion(t, shown, enabled, out, "[00 x 2]")
	if !strings.HasSuffix(textOf(ui.labels["easyHelp"]), filepath.Join("December copy", ".codex")) {
		t.Fatal("missing visible backup name")
	}
	if v.indexFile() == "" || !strings.Contains(textOf(ui.labels["easyTitle"]), "Backup only") {
		t.Fatal("missing backup index or label", v.indexFile())
	}
	var caption rect
	user32.NewProc("GetWindowRect").Call(ui.labels["detailLabel"], uintptr(unsafe.Pointer(&caption)))
	if caption.Right >= rectOf(idExplain).Left || rectOf(idExplain).Right >= rectOf(idOffline).Left {
		t.Fatal("explanation button overlaps", caption, rectOf(idExplain))
	}
	exerciseExplanation(t, shown, enabled, out)
	command(idEasyScan, 0)
	earlierUIWait(t)
	if !v.separateBackup() || dialogs != 1 || v.scan.Root != "" {
		t.Fatal("check again opened the current profile")
	}
	a, ok := selectedInfo(idEasyList)
	if !ok || a.root != dir || a.rel != "config.toml" || !canRescanRow(idEasyList, a) {
		t.Fatal("wrong backup selection", a)
	}
	command(idPickPage, 0)
	if len(v.backPicks) != 1 || len(v.picks) != 0 {
		t.Fatal("selection leaked")
	}
	if err := os.WriteFile(other, []byte("{}\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	startRowRescan(a)
	earlierUIWait(t)
	if len(v.order) != 1 || v.checkedCount() != 1 {
		t.Fatal("unrelated files were rescanned")
	}
	command(mFullScan, 0)
	earlierUIWait(t)
	if len(v.order) != 2 || v.checkedCount() != 0 || v.scan.Root != "" {
		t.Fatal("full backup-only scan", len(v.order))
	}
	for _, mode := range []string{saveReportMode, checkCSV} {
		req := requestFor(mode)
		if req.Scan.Root != dir || !req.BackupReport {
			t.Fatal("wrong report")
		}
		if _, err = exportResults(context.Background(), req, nil); err != nil {
			t.Fatal(err)
		}
		req.Out = dir
		if _, err = exportResults(context.Background(), req, nil); err == nil {
			t.Fatal("export into backup")
		}
	}
	pick = ""
	command(mOpenBackup, 0)
	if !v.separateBackup() || v.earlier != dir {
		t.Fatal("cancel discarded successful selection")
	}
	command(idFolders, 0)
	pick = second
	command(idAddEarlier, 0)
	earlierUIWait(t)
	if !v.separateBackup() || v.earlier != second || v.expanded {
		t.Fatal("change backup did not reopen independently")
	}
	pick = wrapper
	command(mOpenBackup, 0)
	earlierUIWait(t)
	if !v.separateBackup() || v.earlier != dir {
		t.Fatal("file menu did not reopen first backup")
	}
	pick = second
	command(mOpenBackup, 0)
	earlierUIWait(t)
	if !v.separateBackup() || len(v.order) != 1 || v.earlier != second || v.checkedCount() != 0 {
		t.Fatal("could not select another backup", v.earlier)
	}
	exerciseQuestion(t, shown, enabled, out, "[00 x 396]")
	command(idModeRepair, 0)
	if shown(idMoveChecked) || !v.backupView() {
		t.Fatal("manual copy offered a move")
	}
	command(idPickPage, 0)
	command(idEasyMain, 0)
	earlierUIWait(t)
	if !v.copyView() || v.copies.count() != 1 || v.copies.Files[0].Input.Root != second || v.copies.Files[0].Omitted != 1 {
		t.Fatal("no copy from backup", textOf(ui.labels["status"]))
	}
	if hash(read(t, path)) != hash(bad) || hash(read(t, zst)) != hash(raw) {
		t.Fatal("backup source changed")
	}
	if _, e := os.Stat(absent); !os.IsNotExist(e) {
		t.Fatal("created current profile")
	}
	command(idCopyBack, 0)
	if !v.separateBackup() || !v.backupView() || ui.mode != modeChecks {
		t.Fatal("lost backup on return")
	}
	command(idShowBackup, 0)
	if !v.home() || v.earlier != second || !shown(idOpenBackup) || !strings.Contains(textOf(ui.controls[idOpenBackup]), "only") {
		t.Fatal("source forgotten on return")
	}
	before := dialogs
	command(idOpenBackup, 0)
	earlierUIWait(t)
	if dialogs != before || !v.separateBackup() || v.earlier != second {
		t.Fatal("prompted for same source")
	}
	command(idShowBackup, 0)
	command(idClearEarlier, 0)
	setText(ui.controls[idRoot], root)
	pick = wrapper
	command(idAddEarlier, 0)
	if v.earlier != dir || !v.home() {
		t.Fatal("dual folder pick", v.earlier)
	}
	command(idEasyScan, 0)
	earlierUIWait(t)
	if v.separateBackup() || v.scan.Root != root || !shown(idShowBackup) || v.matches.Plan == nil || v.matches.Plan.Backup.Root != dir {
		t.Fatal("dual scan after manual", textOf(ui.labels["status"]))
	}
	command(idClearEarlier, 0)
	command(mProperties, 0)
	setText(ui.controls[idPrefEarlier], "\""+wrapper+"\"")
	command(idPrefSave, 0)
	earlierUIWait(t)
	p, _, e := readPreferences(ui.settingsPath)
	if e != nil || p.Earlier != dir || v.earlier != dir || p.Root != root {
		t.Fatal("saved backup", e, p)
	}
}
