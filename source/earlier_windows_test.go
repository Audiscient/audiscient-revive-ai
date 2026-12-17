//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func heldEarlier(t *testing.T, root, out, name string) repairBatch {
	t.Helper()
	if err := checkCodexClosed(); err != nil {
		t.Skip(err)
	}
	s := testCheck(t, root)
	b, e := buildPlan(context.Background(), s, out, nil, true, repairSelection{name: find(t, s, name).SHA256})
	if e != nil || len(b.Items) != 1 || b.heldCount() != 1 {
		t.Fatal(e, b)
	}
	return b
}

func TestEarlierRestoreOneCompressedAndUndo(t *testing.T) {
	ctx := context.Background()
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	plain := roll("chat-" + exampleSessionID)
	name := plain + ".zst"
	damaged := mustLog310(t, []byte(keyedMeta()+"\x00\x00\n"+verifiedReply))
	target := put(t, live, name, damaged)
	other := put(t, live, "settings.json", []byte("{}\x00"))
	data := []byte(keyedMeta() + testMsg + verifiedReply)
	source := put(t, cp, plain, data)
	put(t, cp, "settings.json", []byte("{}"))
	b := heldEarlier(t, live, out, name)
	compare := func() earlierMatch { return earlierScan(t, live, out, cp, ScanResult{}, b).Items[name] }
	m := compare()
	if !m.Usable {
		t.Fatal(m)
	}
	normal := b.ready(b.Items[0])
	repair := read(t, normal)
	if e := b.stageEarlier(ctx, 0, m); e != nil {
		t.Fatal(e)
	}
	staged := b.ready(b.Items[0])
	if staged == normal || b.Items[0].Selected || b.Items[0].Lost != 0 || b.Items[0].DecodedSHA256 != hash(data) || b.Items[0].FromBackup != source {
		t.Fatal(b)
	}
	if e := b.act(batchRestore, true, nil); e == nil {
		t.Fatal("unchecked backup installed")
	}
	if _, e := os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("staging wrote to live")
	}
	b.Items[0].Selected = true
	b.Items[0].resetEarlier()
	if b.Items[0].Selected || b.ready(b.Items[0]) != normal || b.Items[0].Lost != 1 {
		t.Fatal("lost original proposal")
	}
	if e := b.stageEarlier(ctx, 0, m); e != nil {
		t.Fatal(e)
	}
	b.Items[0].Selected = true
	if !strings.Contains(batchPrompt(b, batchRestore), m.date()) {
		t.Fatal("missing modification date")
	}
	if e := b.act(batchRestore, false, nil); e == nil {
		t.Fatal("no confirmation")
	}
	if e := b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if e := checkEncodedLog(name, read(t, target), data); e != nil {
		t.Fatal(e)
	}
	if e := b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(staged); !os.IsNotExist(e) {
		t.Fatal("staged duplicate retained")
	}
	if e := b.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	for path, expected := range map[string][]byte{source: data, target: damaged, b.original(b.Items[0]): damaged, b.heldPath(b.Items[0]): damaged, other: []byte("{}\x00"), normal: repair} {
		if !bytes.Equal(read(t, path), expected) {
			t.Fatal("unexpected change", path)
		}
	}
}
func TestEarlierReopenAndTamperProtection(t *testing.T) {
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	ctx := context.Background()
	name := "settings.json"
	target := put(t, live, name, []byte("\x00"))
	put(t, cp, name, []byte("{\"v\":1}"))
	b := heldEarlier(t, live, out, name)
	b, e := resumeSafety(ctx, live, b.Folder, nil)
	if e != nil {
		t.Fatal(e)
	}
	compare := func() earlierMatch { return earlierScan(t, live, out, cp, ScanResult{}, b).Items[name] }
	initial := compare()
	put(t, cp, name, []byte("{\"v\":2}"))
	if e = b.stageEarlier(ctx, 0, initial); e == nil {
		t.Fatal("stale source accepted")
	}
	if e = b.stageEarlier(ctx, 0, compare()); e != nil {
		t.Fatal(e)
	}
	b.Items[0].Selected = true
	put(t, cp, name, []byte("{\"v\":3}"))
	if e = b.act(batchRestore, true, nil); e == nil {
		t.Fatal("source changed after selection")
	}
	b.Items[0].resetEarlier()
	if e = b.stageEarlier(ctx, 0, compare()); e != nil {
		t.Fatal(e)
	}
	b.Items[0].Selected = true
	put(t, b.readyRoot(b.Items[0]), name, []byte("{\"v\":4}"))
	if e = b.act(batchRestore, true, nil); e == nil {
		t.Fatal("staged bytes changed")
	}
	if _, e = os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("destination modified")
	}
	if e = b.act(batchReturn, true, nil); e != nil || !bytes.Equal(read(t, target), []byte("\x00")) {
		t.Fatal("could not return original", e)
	}
}
func TestEarlierSQLiteCompanionsAndValidation(t *testing.T) {
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	name := "state_5.sqlite"
	put(t, live, name, invalidDB())
	source := put(t, cp, name, testDatabase)
	s := testCheck(t, live)
	compare := func() earlierMatch { return earlierScan(t, live, out, cp, s, repairBatch{}).Items[name] }
	if m := compare(); !m.Usable {
		t.Fatal(m)
	}
	for _, suffix := range []string{"-journal", "-shm", "-wal"} {
		other := put(t, cp, name+suffix, []byte("active"))
		if m := compare(); m.Usable {
			t.Fatal(m)
		}
		if err := os.Remove(other); err != nil {
			t.Fatal(err)
		}
	}
	broken := bytes.Clone(testDatabase)
	broken[100] = 0
	put(t, cp, name, broken)
	if m := compare(); m.Usable {
		t.Fatal("accepted damaged database")
	}
	put(t, cp, name, testDatabase)
	b := heldEarlier(t, live, out, name)
	if e := b.stageEarlier(context.Background(), 0, earlierScan(t, live, out, cp, ScanResult{}, b).Items[name]); e != nil {
		t.Fatal(e)
	}
	b.Items[0].Selected = true
	put(t, cp, name+"-wal", []byte("active"))
	if e := b.act(batchRestore, true, nil); e == nil {
		t.Fatal("sidecar ignored")
	}
	if !bytes.Equal(read(t, source), testDatabase) {
		t.Fatal("source changed")
	}
}

func TestUpdateDatabaseActivityBlocksWrite(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "state_5.sqlite", testDatabase)
	first := doUpdateForTest(t, auditForTest(t, root, out, ""), out)
	cp := first.Folder
	backup := put(t, cp, "state_5.sqlite", invalidDB())
	p := auditForTest(t, root, out, cp)
	if x, _ := p.entry("state_5.sqlite"); x.Decision != replaceBad {
		t.Fatal(x.Why)
	}
	put(t, cp, "state_5.sqlite-wal", []byte("busy"))
	r := doUpdateForTest(t, p, out)
	if r.Replaced > 0 || r.Skipped != 1 || !bytes.Equal(read(t, backup), invalidDB()) {
		t.Fatal(r.summary())
	}
}
func earlierUIWait(t *testing.T) {
	t.Helper()
	until := time.Now().Add(25 * time.Second)
	for ui.busy && time.Now().Before(until) {
		handleEvents()
		time.Sleep(time.Millisecond)
	}
	if ui.busy {
		t.Fatal("background comparison did not finish")
	}
}
func exerciseEarlierUI(t *testing.T, shown, enabled func(int) bool) {
	t.Helper()
	v := &ui.easy
	if v.batch.heldCount() == 0 {
		return
	}
	i := -1
	for j, r := range v.batch.Items {
		if r.Name == "settings.json" {
			i = j
		}
	}
	if i < 0 {
		t.Fatal("missing test file")
	}
	if !shown(idAddEarlier) || !enabled(idAddEarlier) || !shown(idEarlier) {
		t.Fatal("missing backup picker")
	}
	cp := t.TempDir()
	source := put(t, cp, "settings.json", []byte("{\"volume\":50}"))
	chooseEarlier(cp)
	earlierUIWait(t)
	item := lvitem{State: 3, StateMask: 3}
	sendMessage.Call(ui.controls[idEasyList], lvmSetItemState, uintptr(i), uintptr(unsafe.Pointer(&item)))
	if !shown(idClearEarlier) || !shown(idUseEarlier) || !enabled(idUseEarlier) || !strings.Contains(textOf(ui.labels["detail"]), "Backup found") {
		t.Fatal("backup unavailable", textOf(ui.labels["detail"]), v.matches)
	}
	if info, ok := selectedInfo(idEasyList); !ok || !strings.Contains(info.summary, source) {
		t.Fatal("source path missing")
	}
	command(idUseEarlier, 0)
	earlierUIWait(t)
	if v.batch.Items[i].Earlier == nil || v.batch.Items[i].Selected || v.batch.selected() != 0 || !strings.Contains(textOf(ui.controls[idUseEarlier]), "Undo") {
		t.Fatal("wrong selection", v.batch)
	}
	v.markRows(i, i, true)
	if v.batch.selected() != 1 {
		t.Fatal("tick did not apply")
	}
	command(idUseEarlier, 0)
	if v.batch.Items[i].Earlier != nil || v.batch.selected() != 0 {
		t.Fatal("undo did not reset selection")
	}
	command(idUseEarlier, 0)
	earlierUIWait(t)
	command(idClearEarlier, 0)
	if v.batch.Items[i].Earlier != nil || shown(idUseEarlier) || v.earlier != "" || protectedCopy.Load() != nil || v.batch.selected() != 0 || string(read(t, source)) != "{\"volume\":50}" {
		t.Fatal("clear changed backup or left stale state")
	}
}
