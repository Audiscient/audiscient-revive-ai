package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testCheck(t *testing.T, root string) ScanResult {
	t.Helper()
	s, e := checkFiles(context.Background(), root, nil)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func testPrepare(t *testing.T, root, out string) repairBatch {
	t.Helper()
	b, e := prepareBatch(context.Background(), testCheck(t, root), out, nil)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func repairByName(t *testing.T, b *repairBatch, n string) *repairItem {
	t.Helper()
	for i := range b.Items {
		if b.Items[i].Name == n {
			return &b.Items[i]
		}
	}
	t.Fatal("no repair for", n, b.Items)
	return nil
}
func TestEasyFilesAdditionalFormats(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		"version.json": "{\"version\":1}", "bad.json": "{bad", "history.jsonl": validHistory,
		"settings.toml": "x = 2\n", "more.jsonl": "{\"x\":1}\n{\"x\":2}\n",
		"config.toml": "allow_login_shell = true\n", "auth.json": "private", "credentials.json": "private", "not.txt": "no",
		"secret.json": "no", "empty.json": "", "nested/config.json": "{}", "session_index.jsonl": "{",
		"wide.json": "\xff\xfe{\x00}\x00", "other.db": "unrecognized",
	} {
		put(t, root, filepath.FromSlash(name), []byte(data))
	}
	got := testCheck(t, root)
	for name, expected := range map[string]string{
		"version.json": "Format valid", "bad.json": "Needs review", "config.toml": "Verified", "settings.toml": "Format valid",
		"more.jsonl": "Format valid", "history.jsonl": "Verified", "empty.json": "Needs review", "session_index.jsonl": "Needs review",
		"wide.json": "Needs review", "other.db": "Needs review",
	} {
		if f := find(t, got, name); fileLabel(f) != expected {
			t.Fatal(name, f)
		} else if expected == "Needs review" && (f.VerifiedIssue || healthIssue(f) == "" || canPick(f)) {
			t.Fatal("ambiguous data must not be treated as damaged or cleared for backup", name, f)
		}
	}
	if len(got.Findings) != 10 {
		t.Fatal("unexpected scope", got.Findings)
	}
	for _, s := range []string{"../state.json", "auth.json", "secrets.json", "state.sqlite-journal", "sqlite/state.sqlite-wal", "foo/state.json", "auth.toml", "version.json:one"} {
		if checkKind(filepath.FromSlash(s)) != "" {
			t.Fatal("unsafe path", s)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := checkFiles(ctx, root, nil); err == nil {
		t.Fatal("check ignored cancellation")
	}
}
func TestEasyRecoveryPreservesOriginalsAndGaps(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	input := map[string]string{
		"settings.json": "\x00{\"data\":42}\x00\n", "config.toml": "model = \"demo42\"\n\x00\x00",
		"version.json": "{\"n\":1\x002}\n", roll("broken"): verifiedMsg + "\x00\x00\n" + verifiedReply,
		roll("padding"): "\x00\x00" + verifiedMsg + verifiedReply, roll("gone"): strings.Repeat("\x00", 123),
		"history.jsonl": verifiedMsg + "\x00\n" + verifiedReply,
	}
	for n, d := range input {
		put(t, root, n, []byte(d))
	}
	b := testPrepare(t, root, out)
	for n, d := range input {
		r := repairByName(t, &b, n)
		if !r.OriginalSaved || string(read(t, b.original(*r))) != d || string(read(t, filepath.Join(root, n))) != d {
			t.Fatal("original was not retained", n, r)
		}
	}
	if b.selected() != 3 || b.count(readyState) != 4 {
		t.Fatal(b.Items)
	}
	r := repairByName(t, &b, roll("broken"))
	if r.Selected || r.Lost != 1 || string(read(t, b.ready(*r))) != verifiedMsg+verifiedReply {
		t.Fatal(r)
	}
	r = repairByName(t, &b, "version.json")
	if r.State == readyState || !strings.Contains(r.Note, "guess") {
		t.Fatal("guessed value offered", r)
	}
	if !bytes.Equal(read(t, filepath.Join(b.Folder, "Review", "version.json.trial.txt")), []byte("{\"n\":12}\n")) {
		t.Fatal("trial missing")
	}
	if repairByName(t, &b, "history.jsonl").State == readyState {
		t.Fatal("lossy index installed")
	}
	if repairByName(t, &b, roll("gone")).State == readyState {
		t.Fatal("all zero file offered")
	}
	for _, a := range []string{batchRestore, batchUndo, batchClean} {
		if e := b.act(a, false, nil); e == nil {
			t.Fatal("confirmation bypass")
		}
	}
}
func TestEasySnapshotPreservesChatTree(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	archive := filepath.Join("archived_sessions", "rollout-sample.jsonl.zst")
	z, _ := rawFrame([]byte(verifiedReply))
	for rel, data := range map[string][]byte{archive: z, roll("active"): []byte(verifiedMsg), roll("damaged"): []byte("\x00\x00"), "session_index.jsonl": []byte("{}\n"), "auth.json": []byte("private"), "history.jsonl": []byte(verifiedReply), "config.toml": []byte("x = 1\n")} {
		put(t, root, rel, data)
	}
	ctx := context.Background()
	snap, e := saveAllChats(ctx, root, out, nil)
	if e != nil || len(snap.Files) != 4 {
		t.Fatal(snap, e)
	}
	if !bytes.Equal(read(t, filepath.Join(snap.Folder, archive)), z) {
		t.Fatal("compressed backup bytes changed")
	}
	if _, e = os.Stat(filepath.Join(snap.Folder, "auth.json")); !os.IsNotExist(e) {
		t.Fatal("copied auth")
	}
	hits, e := findChats(ctx, snap.Folder, "", true, nil)
	if e != nil || len(hits.Rows) != 3 {
		t.Fatal(hits, e)
	}
	if _, e = saveAllChats(ctx, root, root, nil); e == nil {
		t.Fatal("backup inside root")
	}
	again, e := saveAllChats(ctx, root, out, nil)
	if e != nil || again.Folder == snap.Folder {
		t.Fatal("lost previous backup")
	}
}
func TestEasyBackupCanRepairZeroedFiles(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("older")
	put(t, root, rel, []byte(verifiedMsg+verifiedReply))
	put(t, root, "settings.json", []byte("{\"safe\":true}"))
	put(t, root, "config.toml", []byte("model=\"sample\"\n"))
	s := testCheck(t, root)
	snap, e := saveSnapshot(context.Background(), s, out, false, nil)
	if e != nil || len(snap.Files) != 3 {
		t.Fatal(snap, e)
	}
	put(t, root, rel, make([]byte, 512))
	put(t, root, "settings.json", []byte("\x00\x00"))
	put(t, root, "config.toml", make([]byte, 40))
	b := testPrepare(t, root, out)
	if b.count(readyState) != 3 || b.selected() != 0 {
		t.Fatal(b.Items)
	}
	for _, r := range b.Items {
		if !strings.HasPrefix(r.FromBackup, snap.Folder) {
			t.Fatal(r)
		}
	}
	if compatibleLog([]byte(verifiedMsg+verifiedReply), []byte(verifiedReply+verifiedMsg)) || compatibleLog([]byte(verifiedMsg+verifiedReply), []byte(verifiedMsg)) {
		t.Fatal("incompatible backup")
	}
}
func TestEasyReviewAndStaleFilesBlockRepair(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("earlier")
	put(t, root, rel, []byte(verifiedMsg+"\x00\n"+verifiedReply))
	put(t, root, "settings.json", []byte("{}\x00"))
	s := testCheck(t, root)
	if _, e := saveDecision(s, find(t, s, rel), out, "PASSED"); e != nil {
		t.Fatal(e)
	}
	put(t, root, "settings.json", []byte("{\"new\":true}"))
	b, e := prepareBatch(context.Background(), s, out, nil)
	if e != nil || b.count(readyState) != 0 || b.count("Skipped") != 2 {
		t.Fatal(b, e)
	}
}
func TestEasyCompressedRepair(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	z, _ := rawFrame([]byte(verifiedMsg + "\x00\x00\n" + verifiedReply))
	rel := roll("compressed") + ".zst"
	put(t, root, rel, z)
	b := testPrepare(t, root, out)
	r := b.Items[0]
	if r.State != readyState || r.Selected || r.Lost != 1 {
		t.Fatal(r)
	}
	d, e := decodedLive(rel, read(t, b.ready(r)))
	if e != nil || string(d) != verifiedMsg+verifiedReply {
		t.Fatal(e)
	}
	put(t, root, strings.TrimSuffix(rel, ".zst"), []byte(verifiedMsg))
	if e = canRestoreHere(root, r); e == nil {
		t.Fatal("ambiguous siblings")
	}
}
