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

func runIndexTest(t *testing.T, settings, live, out, cp string, force bool) earlierResults {
	t.Helper()
	ctx := context.Background()
	ix := loadScanIndex(settings, live, out, cp, force)
	s, err := checkFilesLive(ctx, live, nil, nil, ix)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scanDesktop(ctx, s, out, cp, cp == "", nil, nil, ix)
	if err != nil || r.Plan == nil || r.Plan.Blocked != "" || r.Plan.IndexFile == "" {
		t.Fatal("index failed", err, ix.path, r.Plan)
	}
	return r
}
func TestIndexNoDiskOrScopeMixup(t *testing.T) {
	ctx := context.Background()
	live, cp, other, out := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	put(t, live, "settings.json", []byte("{}"))
	put(t, cp, "settings.json", []byte("{}"))
	put(t, other, "settings.json", []byte("!!"))
	settings := filepath.Join(t.TempDir(), "preferences.json")
	p := runIndexTest(t, settings, live, out, cp, false).Plan
	mem := loadScanIndex("", live, out, cp, false)
	mem.remember(p)
	if mem.path != "" || !mem.check(ctx, live, "settings.json", false).Reused {
		t.Fatal("demo memory index")
	}
	if c := loadScanIndex(filepath.Join(live, "preferences.json"), live, out, cp, false); c.path != "" {
		t.Fatal("inside source")
	}
	if c := loadScanIndex(filepath.Join(cp, "preferences.json"), live, out, cp, false); c.path != "" {
		t.Fatal("inside backup")
	}
	r := runIndexTest(t, settings, live, out, other, false)
	entry, _ := r.Plan.entry("settings.json")
	if !entry.Live.Reused || entry.Backup.Reused || entry.Backup.Status == healthy || entry.Decision == noChange {
		t.Fatal("source mixup")
	}
	if c := loadScanIndex(settings, live, t.TempDir(), cp, false); len(c.rows) != 0 {
		t.Fatal("mixed save destinations")
	}
	if c := loadScanIndex(settings, other, out, cp, false); len(c.rows) != 0 {
		t.Fatal("mixed profiles")
	}
}
func TestIndexLocalExport(t *testing.T) {
	live, out, settings := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "preferences.json")
	ctx := context.Background()
	put(t, live, "settings.json", []byte("{}"))
	download := put(t, t.TempDir(), "conversations.json", []byte(`[{"id":"one","title":"Notes","current_node":"a","mapping":{"a":{"message":{"author":{"role":"user"},"content":{"content_type":"text","parts":["Private sample message"]}}}}}]`))
	g, err := recoverChatGPT(ctx, download, out, live, nil)
	if err != nil || len(g.Chats.Rows) != 1 {
		t.Fatal(err)
	}
	run := func(force bool) *updatePlan {
		ix := loadScanIndex(settings, live, out, "", force)
		r, e := scanDesktop(ctx, testCheck(t, live), out, "", false, &g, nil, ix)
		if e != nil || r.Plan == nil || r.Plan.IndexFile == "" || len(r.Plan.Export) != 4 {
			t.Fatal("import check", e)
		}
		if bytes.Contains(read(t, r.Plan.IndexFile), []byte("Private sample message")) {
			t.Fatal("logged payload")
		}
		return r.Plan
	}
	run(false)
	again := run(false)
	for _, e := range again.Export {
		if !e.Reused || e.Status != "Verified" {
			t.Fatal("expected export reuse", e.Name)
		}
	}
	put(t, g.Chats.Root, g.Chats.Rows[0].Relative, []byte("changed"))
	if err = again.checkExport(ctx, &g, nil, again.exportIndex()); err != nil || again.Export[3].Reused || again.Export[3].Status != skipCheck || !again.Export[0].Reused {
		t.Fatal("changed export", err)
	}
	if p := run(false); p.Export[3].Status != skipCheck || !p.Export[0].Reused {
		t.Fatal("stale export")
	}
	for _, e := range run(true).Export {
		if e.Reused {
			t.Fatal("full export reused")
		}
	}
}

func TestIndexMetadataAndHealth(t *testing.T) {
	live, cp, out, settings := t.TempDir(), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "preferences.json")
	const sample = "do-not-index-this-payload"
	name := roll("compressed") + ".zst"
	for _, dir := range []string{live, cp} {
		put(t, dir, name, rawZstd([]byte(verifiedMsg)))
		put(t, dir, "settings.json", []byte(`{"k":"`+sample+`"}`))
		put(t, dir, "config.toml", []byte("model=\"demo\"\n"))
		put(t, dir, "history.jsonl", []byte(validHistory))
	}
	start := runIndexTest(t, settings, live, out, cp, false).Plan
	if start.Reused != 0 || start.Same != 4 {
		t.Fatal(start.summary())
	}
	path := start.IndexFile
	original := read(t, path)
	if bytes.Contains(original, []byte(sample)) || !bytes.Contains(original, []byte(`"BackupHealth":"Verified"`)) {
		t.Fatal("incorrect log contents")
	}
	ix := loadScanIndex(settings, live, out, cp, false)
	row := ix.rows[rootKey(name)]
	if row.Current == nil || row.Backup == nil || row.Current.IndexMark == nil || row.Current.IndexMark.Stamp.ID == "" || row.Current.SHA256 == "" || !row.Current.Compressed || row.Current.Valid != 2 {
		t.Fatal("stamp", len(ix.rows), row.Current)
	}
	st, _ := os.Stat(path)
	warm := runIndexTest(t, settings, live, out, cp, false).Plan
	if warm.Reused != 8 {
		for _, e := range warm.Entries {
			t.Log(e.Name, e.Live.Reused, e.Live.IndexMark, e.Live.Status, e.Live.Decision, e.Live.CanBackup)
		}
		t.Fatal("expected to reuse all 8", warm.Reused)
	}
	st2, _ := os.Stat(path)
	if !bytes.Equal(original, read(t, path)) || !os.SameFile(st, st2) || !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("unchanged index rewritten")
	}
	f := filepath.Join(live, "settings.json")
	before, _ := os.Stat(f)
	time.Sleep(12 * time.Millisecond)
	put(t, live, "settings.json", bytes.ReplaceAll(read(t, f), []byte(sample), bytes.Repeat([]byte("x"), len(sample))))
	if err := os.Chtimes(f, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	changed := runIndexTest(t, settings, live, out, cp, false).Plan
	e, _ := changed.entry("settings.json")
	if e.Live.Reused || !e.Backup.Reused || e.Live.SHA256 == e.Backup.SHA256 || changed.Reused != 7 {
		t.Fatal("same size edit missed", e.Live.IndexMark, e.Backup.IndexMark, changed.Reused)
	}
	put(t, cp, "config.toml", []byte("\x00\x00"))
	put(t, live, "extra.json", []byte("{}"))
	extra := runIndexTest(t, settings, live, out, cp, false).Plan
	e, _ = extra.entry("config.toml")
	if e.Backup.Reused || !e.Backup.VerifiedIssue || extra.Reused != 7 || len(extra.Entries) != 5 {
		t.Fatal("backup damage", e.Decision, e.Backup.Status, extra.Reused)
	}
	if again := runIndexTest(t, settings, live, out, cp, false).Plan; again.Reused != 8 {
		t.Fatal("reused damage or missed new file", again.Reused)
	}
	if err := os.WriteFile(path, bytes.Replace(original, []byte("BackupFolder"), []byte("BackupFoldeX"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if runIndexTest(t, settings, live, out, cp, false).Plan.Reused != 0 {
		t.Fatal("accepted altered header")
	}
	if err := os.WriteFile(path, original[:len(original)-10], 0600); err != nil {
		t.Fatal(err)
	}
	if runIndexTest(t, settings, live, out, cp, false).Plan.Reused != 0 {
		t.Fatal("accepted broken index")
	}
	if runIndexTest(t, settings, live, out, cp, true).Plan.Reused != 0 {
		t.Fatal("full rescan borrowed results")
	}
}
func TestRescanOnlyPairAndSQLiteCompanion(t *testing.T) {
	live, cp, out, settings := t.TempDir(), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "properties.json")
	ctx := context.Background()
	const db = "state_5.sqlite"
	for _, d := range []string{live, cp} {
		put(t, d, db, testDatabase)
		put(t, d, "settings.json", []byte("{}"))
	}
	runIndexTest(t, settings, live, out, cp, false)
	if runIndexTest(t, settings, live, out, cp, false).Plan.Reused != 4 {
		t.Fatal("expected idle database hits")
	}
	wal := put(t, live, db+"-wal", []byte{1})
	busy := runIndexTest(t, settings, live, out, cp, false)
	d, _ := busy.Plan.entry(db)
	other, _ := busy.Plan.entry("settings.json")
	if busy.Plan.Reused != 3 || d.Live.Status == healthy || d.Live.Reused || !strings.Contains(d.Live.Detail, "Close Codex") || !d.Backup.Reused {
		t.Fatal("database companion ignored", busy.Plan.Reused, d.Live.Detail)
	}
	if err := os.Remove(wal); err != nil {
		t.Fatal(err)
	}
	modified := put(t, live, "settings.json", []byte("{bad}"))
	put(t, cp, "new.json", []byte("{}"))
	got, err := rescanPair(ctx, settings, out, busy, live, db)
	if err != nil {
		t.Fatal(err)
	}
	fresh, _ := got.Plan.entry(db)
	same, _ := got.Plan.entry("settings.json")
	if fresh.Live.Status != healthy || fresh.Live.Reused || fresh.Backup.Reused || fresh.Decision != noChange || same.Live.IndexMark != other.Live.IndexMark || same.Live.SHA256 != other.Live.SHA256 || len(got.Plan.Entries) != 2 || busy.Plan.Same != 1 {
		t.Fatal("unexpected side effects", got.Plan.summary())
	}
	saved := read(t, got.Plan.IndexFile)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = rescanPair(stopped, settings, out, got, cp, "settings.json"); err != context.Canceled || !bytes.Equal(saved, read(t, got.Plan.IndexFile)) {
		t.Fatal("cancellation changed index")
	}
	got, err = rescanPair(ctx, settings, out, got, cp, "settings.json")
	pair, _ := got.Plan.entry("settings.json")
	if err != nil || pair.Live.Status == healthy || pair.Decision != retainGood || pair.Backup.Reused {
		t.Fatal("backup refresh", err, pair.Decision)
	}
	if err = os.Remove(modified); err != nil {
		t.Fatal(err)
	}
	got, err = rescanPair(ctx, settings, out, got, live, "settings.json")
	pair, _ = got.Plan.entry("settings.json")
	if err != nil || pair.Live.Relative != "" || pair.Decision != retainGood || string(read(t, filepath.Join(cp, "settings.json"))) != "{}" {
		t.Fatal("missing live row", err, pair.Decision)
	}
	again := runIndexTest(t, settings, live, out, cp, false)
	if len(again.Plan.Entries) != 3 || again.Plan.Reused != 3 {
		t.Fatal("rediscovery", again.Plan.Reused)
	}
}
func TestIndexBackupOnlyChangedAndLateEdits(t *testing.T) {
	ctx := context.Background()
	live, out, settings := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "preferences.json")
	name := roll("index")
	put(t, live, name, []byte(verifiedMsg))
	put(t, live, "settings.json", []byte("{}"))
	a := runIndexTest(t, settings, live, out, "", false)
	first := doUpdateForTest(t, a.Plan, out)
	_, seeded, err := afterBackup(ctx, settings, out, a, first)
	if err != nil || seeded.Plan.Same != 2 || !seeded.Plan.noWrites() {
		t.Fatal("seed", err)
	}
	cp := first.Folder
	stable := filepath.Join(cp, "settings.json")
	st, _ := os.Stat(stable)
	again := runIndexTest(t, settings, live, out, "", false)
	if again.Plan.Reused != 4 || !again.Plan.noWrites() {
		t.Fatal("second pass", again.Plan.Reused)
	}
	if receipt := doUpdateForTest(t, again.Plan, out); receipt.Report != "" || receipt.Unchanged != 2 || len(receipt.verified) > 0 {
		t.Fatal("unexpected writes")
	}
	put(t, live, name, []byte(verifiedMsg+verifiedReply))
	mixed := runIndexTest(t, settings, live, out, cp, false)
	if mixed.Plan.Reused != 3 || mixed.Plan.Changes != 1 {
		t.Fatal("incremental plan", mixed.Plan.summary(), mixed.Plan.Reused)
	}
	receipt := doUpdateForTest(t, mixed.Plan, out)
	if len(receipt.verified) != 1 || receipt.Unchanged != 1 || receipt.Replaced != 1 || string(read(t, filepath.Join(receipt.Previous, name))) != verifiedMsg {
		t.Fatal(receipt.summary())
	}
	_, newResult, err := afterBackup(ctx, settings, out, mixed, receipt)
	if err != nil || newResult.Plan.Same != 2 || !newResult.Plan.noWrites() {
		t.Fatal("refresh", err)
	}
	st2, _ := os.Stat(stable)
	if !os.SameFile(st, st2) || !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("unchanged file rewritten")
	}
	put(t, live, name, []byte(verifiedMsg+verifiedReply+verifiedMsg))
	runIndexTest(t, settings, live, out, cp, false)
	cached := runIndexTest(t, settings, live, out, cp, false)
	if cached.Plan.Reused != 4 || cached.Plan.Changes != 1 {
		t.Fatal("expected cached comparison")
	}
	put(t, live, name, make([]byte, len(verifiedMsg+verifiedReply+verifiedMsg)))
	stopped := doUpdateForTest(t, cached.Plan, out)
	if stopped.Replaced != 0 || stopped.Skipped != 1 || string(read(t, filepath.Join(cp, name))) != verifiedMsg+verifiedReply {
		t.Fatal("stale cache authorized replacement")
	}
	_, res, err := afterBackup(ctx, settings, out, cached, stopped)
	e, _ := res.Plan.entry(name)
	if err != nil || e.Decision != skipCheck || e.Live.Status == healthy || e.Live.Reused {
		t.Fatal("failed row not invalidated")
	}
}
