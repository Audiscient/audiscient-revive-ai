//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartupOneApprovalRestoresNewestValidSettings(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	ctx := context.Background()
	home, out, manual := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	bad := []byte("model=[\n")
	good := []byte("model='verified'\n")
	live := put(t, home, configName, bad)
	other := put(t, home, "state.json", []byte("{}\x00"))
	dir := filepath.Join(updateStore(out, home), "snapshots")
	var saved string
	for i, data := range [][]byte{[]byte("older=1\n"), good, []byte("invalid=["), nil, []byte("# defaults\n")} {
		base := manual
		if i > 0 {
			base = filepath.Join(dir, []string{"", "good", "broken", "empty", "comments"}[i])
		}
		p := put(t, base, configName, data)
		stamp := time.Date(2026, 1, i+1, 4, 0, 0, 0, time.UTC)
		if e := os.Chtimes(p, stamp, stamp); e != nil {
			t.Fatal(e)
		}
		if i == 1 {
			saved = p
		}
	}
	scan := func() startupReview {
		s := testCheck(t, home)
		a, e := scanDesktop(ctx, s, out, manual, false, nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		return startupAfterScan(ctx, s, out, a)
	}
	d := scan()
	if !d.MayMove || d.Options.Items[configName].path() != saved || !strings.Contains(d.restorePrompt(), saved) {
		t.Fatal("wrong offer", d.Check, d.Options.Items[configName])
	}
	if _, e := restoreStartup(ctx, d, false); e == nil || !bytes.Equal(read(t, live), bad) {
		t.Fatal("declined")
	}
	t.Setenv("CODEX_HOME", manual)
	if scan().MayMove {
		t.Fatal("offered a project or copy")
	}
	t.Setenv("CODEX_HOME", home)
	put(t, filepath.Dir(saved), configName, []byte("newer=1\n"))
	if _, e := restoreStartup(ctx, d, true); e == nil || !bytes.Equal(read(t, live), bad) {
		t.Fatal("stale backup")
	}
	put(t, filepath.Dir(saved), configName, good)
	d = scan()
	put(t, home, configName, []byte("now=1\n"))
	if _, e := restoreStartup(ctx, d, true); e == nil || string(read(t, live)) != "now=1\n" || scan().MayMove {
		t.Fatal("stale source")
	}
	put(t, home, configName, bad)
	d = scan()
	b, e := restoreStartup(ctx, d, true)
	if e != nil || b.count(installedState) != 1 || b.heldCount() != 0 {
		t.Fatal("restore", e, b)
	}
	r := b.Items[0]
	if !bytes.Equal(read(t, live), good) || !bytes.Equal(read(t, saved), good) || !bytes.Equal(read(t, b.heldPath(r)), bad) || !bytes.Equal(read(t, b.original(r)), bad) || string(read(t, other)) != "{}\x00" {
		t.Fatal("content changed")
	}
	if e = b.act(batchUndo, true, nil); e != nil || !bytes.Equal(read(t, live), bad) {
		t.Fatal("undo failed", e)
	}
}

func TestStartupScanZeroesAndMissingBackup(t *testing.T) {
	ctx := context.Background()
	home, out, manual := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	raw := make([]byte, 32768)
	path := put(t, home, configName, raw)
	for _, ok := range []bool{false, true} {
		if ok {
			put(t, manual, configName, []byte("model='sample'\n"))
		}
		s := testCheck(t, home)
		a, e := scanDesktop(ctx, s, out, manual, false, nil, nil)
		if e != nil || startupAfterScan(ctx, s, out, a).MayMove != ok || !bytes.Equal(read(t, path), raw) {
			t.Fatal("NUL-filled", e, a.Checks[configName])
		}
	}
}

func TestStartupGuardAndRecreatedFile(t *testing.T) {
	ctx := context.Background()
	home, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	put(t, cp, configName, []byte("model=\"sample\"\n"))
	for _, original := range [][]byte{nil, []byte("# intentionally blank\n"), []byte("model='demo'\n"), []byte{255, 254, 0, 1}} {
		p := put(t, home, configName, original)
		d, e := inspectStartup(ctx, home, out, cp, nil)
		if e != nil || d.MayMove {
			t.Fatal("unsafe reset", e, d.Check)
		}
		if _, e = moveStartup(ctx, d, true); e == nil || !bytes.Equal(read(t, p), original) {
			t.Fatal("protected file moved")
		}
	}
	if _, e := inspectStartup(ctx, cp, out, "", nil); e == nil {
		t.Fatal("accepted non-active folder")
	}
	original := []byte("model = [\n")
	p := put(t, home, configName, original)
	d, e := inspectStartup(ctx, home, out, cp, nil)
	if e != nil || !d.MayMove || d.Options.Found != 1 || canPick(d.File) {
		t.Fatal(e, d.Check, d.Options)
	}
	if _, e := moveStartup(ctx, d, false); e == nil || !bytes.Equal(read(t, p), original) {
		t.Fatal("moved without confirmation")
	}
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	put(t, home, configName, []byte("good=true"))
	if _, e = moveStartup(ctx, d, true); e == nil {
		t.Fatal("changed settings moved")
	}
	put(t, home, configName, original)
	d, e = inspectStartup(ctx, home, out, cp, nil)
	if e != nil {
		t.Fatal(e)
	}
	b, e := moveStartup(ctx, d, true)
	if e != nil || !waitingConfig(b) {
		t.Fatal(e, b)
	}
	r := b.Items[0]
	if filepath.Base(b.heldPath(r)) != disabledName || !bytes.Equal(read(t, b.heldPath(r)), original) || !bytes.Equal(read(t, b.original(r)), original) {
		t.Fatal("lost originals")
	}
	if _, e = os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("active path still occupied")
	}
	if h, _ := recreatedConfig(home); h != "" {
		t.Fatal("reported a missing file as new")
	}
	reopened, e := resumeSafety(ctx, home, b.Folder, nil)
	if e != nil || !waitingConfig(reopened) {
		t.Fatal("could not resume", e)
	}
	put(t, home, configName, nil)
	if h, note := recreatedConfig(home); h == "" || !strings.Contains(note, "valid TOML") {
		t.Fatal("new empty file", note)
	}
	if e = reopened.act(batchReturn, true, nil); e == nil || len(read(t, p)) != 0 {
		t.Fatal("recreated file was overwritten")
	}
	put(t, home, configName, []byte("new=1\n"))
	if h, note := recreatedConfig(home); h == "" || !strings.Contains(note, "passed") {
		t.Fatal(note)
	}
}
func TestStartupZeroFilledReturnAndBackup(t *testing.T) {
	if e := checkCodexClosed(); e != nil {
		t.Skip(e)
	}
	home, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	ctx := context.Background()
	good := []byte("model='example'\n")
	orig := make([]byte, 1234)
	p := put(t, home, configName, orig)
	source := put(t, cp, configName, good)
	for _, restore := range []bool{false, true} {
		d, e := inspectStartup(ctx, home, out, cp, nil)
		if e != nil || !d.MayMove {
			t.Fatal(e, d.Check)
		}
		b, e := moveStartup(ctx, d, true)
		if e != nil {
			t.Fatal(e)
		}
		if !restore {
			if e = b.act(batchReturn, true, nil); e != nil || !bytes.Equal(read(t, p), orig) {
				t.Fatal("return", e)
			}
		} else {
			if e = b.stageEarlier(ctx, 0, d.Options.Items[configName]); e != nil || b.selected() != 0 {
				t.Fatal("staging", e)
			}
			b.Items[0].Selected = true
			if e = b.act(batchRestore, true, nil); e != nil || !bytes.Equal(read(t, p), good) || !bytes.Equal(read(t, source), good) {
				t.Fatal("backup restore", e)
			}
		}
	}
}

func TestChainDatabaseZerosAreNotDamage(t *testing.T) {
	root := t.TempDir()
	put(t, root, "state_5.sqlite", testDatabase)
	f := checkedFile(context.Background(), root, "state_5.sqlite")
	c, _ := verifyCopy(context.Background(), root, f)
	if c.Verdict != chainPass || c.RawZeros == 0 || c.Confirmed || c.Decoded {
		t.Fatal(c)
	}
}
