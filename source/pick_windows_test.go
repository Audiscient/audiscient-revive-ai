//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestPickIsolatesOnlyCheckedFile(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	root, out := t.TempDir(), t.TempDir()
	picked := roll("checked") + ".zst"
	raw := []byte(verifiedMsg + verifiedReply)
	compressed := mustLog310(t, append(bytes.Clone(raw), make([]byte, 10996)...))
	put(t, root, picked, compressed)
	ignored := map[string][]byte{"settings.json": []byte("{}\x00"), "config.toml": []byte("model=\"demo\"\n\x00"), "version.json": []byte("{}"), "session_index.jsonl": nil, roll("also"): []byte(verifiedMsg + "\x00\n")}
	for n, v := range ignored {
		put(t, root, n, v)
	}
	s := testCheck(t, root)
	ctx := context.Background()
	for _, bad := range []repairSelection{nil, {}, {"missing": "?"}, {picked: "wrong"}, {"version.json": hash(ignored["version.json"])}} {
		if _, e := buildPlan(ctx, s, out, nil, true, bad); e == nil {
			t.Fatal("unchecked/stale file accepted", bad)
		}
		if entries, _ := os.ReadDir(out); len(entries) > 0 {
			t.Fatal("empty request wrote files")
		}
	}
	sel := repairSelection{picked: hash(compressed)}
	b, e := buildPlan(ctx, s, out, nil, true, sel)
	if e != nil || len(b.Items) != 1 || b.heldCount() != 1 || b.Items[0].Name != picked || b.Items[0].State != readyState {
		t.Fatal(e, b)
	}
	it := &b.Items[0]
	if _, e := os.Stat(filepath.Join(root, picked)); !os.IsNotExist(e) {
		t.Fatal("original still present")
	}
	it.Selected = true
	expected := it.DecodedSHA256
	it.DecodedSHA256 = "bad"
	if e = b.act(batchRestore, true, nil); e == nil {
		t.Fatal("bad decoded hash accepted")
	}
	it.DecodedSHA256 = expected
	if e = b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if e = checkEncodedLog(picked, read(t, filepath.Join(root, picked)), raw); e != nil {
		t.Fatal(e)
	}
	if e = b.act(batchClean, true, nil); e != nil {
		t.Fatal(e)
	}
	if e = b.act(batchUndo, true, nil); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{b.original(*it), b.heldPath(*it), filepath.Join(root, picked)} {
		if !bytes.Equal(read(t, path), compressed) {
			t.Fatal("original changed", path)
		}
	}
	for n, v := range ignored {
		if !bytes.Equal(read(t, filepath.Join(root, n)), v) {
			t.Fatal("unchecked file changed", n)
		}
		for _, d := range []string{"Safety", "Originals", "Ready"} {
			if _, e := os.Stat(filepath.Join(b.Folder, d, n)); !os.IsNotExist(e) {
				t.Fatal("unchecked file processed", n)
			}
		}
	}
}
func TestPickPageAndRoot(t *testing.T) {
	v := easyView{picks: repairSelection{}}
	for i := 0; i < resultsPageSize+4; i++ {
		f := Finding{Relative: roll(fmt.Sprint(i)), Kind: "ROLLOUT", Status: partial, Size: 100, SHA256: fmt.Sprint(i), CanBackup: true, VerifiedIssue: true}
		v.scan.Findings = append(v.scan.Findings, f)
		v.order = append(v.order, i)
		if i == 1 || i == resultsPageSize+2 {
			v.setChecked(i, true)
		}
	}
	if n, total := v.pageSelection(); n != 1 || total != resultsPageSize {
		t.Fatal(n, total)
	}
	v.page++
	if n, total := v.pageSelection(); n != 1 || total != 4 {
		t.Fatal(n, total)
	}
	frozen := v.picks.clone()
	v.setChecked(resultsPageSize+2, false)
	if len(v.picks) != 1 || len(frozen) != 2 {
		t.Fatal("selection leaked")
	}
	if got, e := frozen.subset(v.scan); e != nil || len(got) != 2 {
		t.Fatal(e, got)
	}
}

// Exercise the actual Windows message handlers, including capture, drag
// direction, cancellation, native checkbox hit testing and keyboard control.
func exerciseSelection(t *testing.T) {
	t.Helper()
	h := ui.controls[idEasyList]
	v := &ui.easy
	if !v.picking() || len(v.picks) > 0 {
		t.Fatal("initial selection")
	}
	coords := func(row, x int) uintptr {
		b, ok := itemBox(h, row)
		if !ok {
			t.Fatal("missing row", row)
		}
		return uintptr(uint32(uint16(x)) | (uint32(uint16((b.Top+b.Bottom)/2)) << 16))
	}
	found := false
	for x := 1; x < scale(55); x++ {
		y := coords(0, x)
		if _, flags := pickRowAt(h, point{int32(x), int32(y >> 16)}); flags&8 != 0 {
			sendMessage.Call(h, 0x201, 1, y)
			sendMessage.Call(h, 0x202, 0, y)
			found = true
			break
		}
	}
	if !found || len(v.picks) != 1 {
		t.Fatal("could not tick first file", found, len(v.picks))
	}
	sendMessage.Call(h, 0x100, 32, 0)
	if len(v.picks) != 0 {
		t.Fatal("space did not uncheck")
	}
	drag := func(from, to int, flags uintptr, abort bool) {
		sendMessage.Call(h, 0x201, flags, coords(from, scale(88)))
		sendMessage.Call(h, 0x200, flags, coords(to, scale(280)))
		if !v.drag.dragging {
			t.Fatal("box did not appear")
		}
		if abort {
			sendMessage.Call(h, 0x100, 27, 0)
		}
		sendMessage.Call(h, 0x202, 0, coords(to, scale(280)))
	}
	drag(0, 3, 1, true)
	if len(v.picks) != 0 {
		t.Fatal("canceled drag applied")
	}
	drag(0, 3, 1, false)
	if len(v.picks) != 3 {
		t.Fatal("drag or healthy row check", len(v.picks))
	}
	drag(2, 1, 9, false)
	if len(v.picks) != 1 {
		t.Fatal("reverse Ctrl drag", len(v.picks))
	}
	one, e := v.picks.subset(v.scan)
	if e != nil || len(one) != 1 {
		t.Fatal(e)
	}
	command(idEasyFilter, 0)
	command(idModeRepair, 0)
	if len(v.picks) != 1 || v.picks[one[0].Relative] != one[0].SHA256 {
		t.Fatal("selection lost")
	}
	command(idPickPage, 0)
	if len(v.picks) != 3 {
		t.Fatal("select page")
	}
	command(idPickPage, 0)
	if len(v.picks) != 0 {
		t.Fatal("uncheck page")
	}
	command(idModeChecks, 0)
	command(idEasyFilter, 0)
	c := lvitem{State: 0x2000, StateMask: 0xf000}
	sendMessage.Call(h, lvmSetItemState, 3, uintptr(unsafe.Pointer(&c)))
	if len(v.picks) != 0 {
		t.Fatal("healthy row checked")
	}
	command(idPickPage, 0)
	command(idPickClear, 0)
	if len(v.picks) != 0 {
		t.Fatal("clear selection")
	}
}
