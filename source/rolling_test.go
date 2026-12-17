package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func runPreserve(t *testing.T, root, out string) Preservation {
	t.Helper()
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := preserve(s, out, true, nil)
	if e != nil || p.Errors != 0 {
		t.Fatalf("%+v %v", p, e)
	}
	return p
}
func regularCount(t *testing.T, p string) int {
	t.Helper()
	n := 0
	e := filepath.WalkDir(p, func(_ string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type().IsRegular() {
			n++
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return n
}
func TestRollingAppendUpdatesSameBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("append")
	a := trustedPair()
	put(t, root, rel, a)
	p := runPreserve(t, root, out)
	if len(p.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", p)
	}
	backup := p.Entries[0].Backup
	if backup == "" {
		t.Fatal(p)
	}
	n := regularCount(t, p.Folder)
	b := append(append([]byte{}, a...), []byte(verifiedReply)...)
	put(t, root, rel, b)
	q := runPreserve(t, root, out)
	if len(q.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", q)
	}
	if q.Folder != p.Folder || q.Entries[0].Backup != backup || !bytes.Equal(read(t, backup), b) || regularCount(t, q.Folder) != n {
		t.Fatalf("backup not rolled: %+v", q)
	}
	runPreserve(t, root, out)
	if regularCount(t, p.Folder) != n {
		t.Fatal("repeat grew store")
	}
}

// Only a verified readable snapshot can be quarantined. Unsupported
// encodings or missing digests must stay unmodified and out of backups.
func checkRejectedSnapshot(t *testing.T, root, rel, backup string, prior, input []byte, q Preservation) {
	t.Helper()
	if !bytes.Equal(read(t, backup), prior) || !bytes.Equal(read(t, filepath.Join(root, rel)), input) || len(q.Generated) > 0 {
		t.Fatalf("changed input, previous backup or produced an unsafe repair: %+v", q)
	}
	s, err := scan(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := find(t, s, rel)
	if !f.CanBackup || f.SHA256 == "" {
		if len(q.Entries) != 0 || f.Status == healthy || f.CanInstall {
			t.Fatalf("unverified source accepted: %+v", f)
		}
		return
	}
	if len(q.Entries) != 1 || q.Entries[0].Quarantine == "" || !bytes.Equal(read(t, q.Entries[0].Quarantine), input) {
		t.Fatalf("missing byte-exact quarantine: %+v", q)
	}
}
func TestCorruptSourceNeverReplacesGoodBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("protect")
	a := trustedPair()
	put(t, root, rel, a)
	p := runPreserve(t, root, out)
	if len(p.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", p)
	}
	backup := p.Entries[0].Backup
	for _, b := range [][]byte{make([]byte, 120), []byte(" \r\n\t\x00\x00 "), damagedRecords(), []byte("\n\t \n"), []byte("{\"id\":99}\n"), []byte("{\"id\":1,\"value\":null}\n"), nil} {
		put(t, root, rel, b)
		q := runPreserve(t, root, out)
		checkRejectedSnapshot(t, root, rel, backup, a, b, q)
		n := regularCount(t, q.Folder)
		runPreserve(t, root, out)
		if regularCount(t, q.Folder) != n {
			t.Fatal("duplicate quarantine generated")
		}
	}
}
func TestRollingConfigProtection(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := "config.toml"
	a := []byte("model = \"old\"\nmodel_reasoning_effort = \"high\"\n")
	put(t, root, rel, a)
	p := runPreserve(t, root, out)
	if len(p.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", p)
	}
	backup := p.Entries[0].Backup
	if backup == "" {
		t.Fatal(p)
	}
	b := []byte("model = \"new-model\"\nmodel_reasoning_effort = \"high\"\n")
	put(t, root, rel, b)
	runPreserve(t, root, out)
	if !bytes.Equal(read(t, backup), b) {
		t.Fatal("valid update refused")
	}
	for _, c := range [][]byte{[]byte("model = nonsense\n"), []byte("model = \"x\"\nmodel = \"y\"\n"), []byte("model = \"broken"), make([]byte, 500), []byte("model = [\"x\"]\n"), []byte("model = \"x\"\n\x00"), []byte("\u00a0model = \"x\"\n")} {
		put(t, root, rel, c)
		q := runPreserve(t, root, out)
		checkRejectedSnapshot(t, root, rel, backup, b, c, q)
	}
}
func TestBackupRootSeparation(t *testing.T) {
	a, b, out := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, a, "history.jsonl", []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n"))
	put(t, b, "history.jsonl", []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"other\"}\n"))
	p, q := runPreserve(t, a, out), runPreserve(t, b, out)
	if p.Folder == q.Folder || p.Entries[0].Backup == q.Entries[0].Backup {
		t.Fatal("roots collide")
	}
}
func TestDiscoveryCustomPathAndNoMediaReads(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "moved", "custom-state")
	put(t, home, "config.toml", []byte("x = true\n"))
	put(t, home, "history.jsonl", goodRecords())
	media := put(t, home, filepath.Join("uploads", "image.png"), make([]byte, 12))
	named := filepath.Join(base, "elsewhere", ".codex")
	if e := os.MkdirAll(named, 0700); e != nil {
		t.Fatal(e)
	}
	d := discover(false, []string{base}, nil)
	seen := map[string]bool{}
	for _, p := range d.Roots {
		seen[rootKey(p)] = true
	}
	if !seen[rootKey(home)] || !seen[rootKey(named)] {
		t.Fatalf("missing discovered roots %+v", d)
	}
	if !bytes.Equal(read(t, media), make([]byte, 12)) {
		t.Fatal("media changed")
	}
	t.Setenv("CODEX_HOME", home)
	d = discover(false, nil, nil)
	if len(d.Roots) == 0 || rootKey(d.Roots[0]) != rootKey(home) {
		t.Fatalf("CODEX_HOME not first: %+v", d)
	}
}
func TestDiagnosticsWhitespaceAndEncoding(t *testing.T) {
	cases := []struct {
		b               []byte
		pattern, status string
	}{{[]byte(" \r\n\t\u2003"), "whitespace-only", review}, {[]byte("\x00\x00 \t\n"), "NUL/whitespace padding only", backupNeeded}, {[]byte("\xef\xbb\xbf"), "empty decoded text", review}, {[]byte("\u200b\u200b"), "invisible-format-only", review}}
	for _, c := range cases {
		f := inspectBytes(roll("pad"), c.b)
		if f.Pattern != c.pattern || f.Status != c.status || f.CanInstall {
			t.Fatalf("%+v", f)
		}
	}
	f := inspectBytes("config.toml", []byte(" \t\n"))
	if f.Status != review || f.CanIsolate {
		t.Fatal(f)
	}
	b := []byte{0, 0, 0xfe, 0xff}
	for _, r := range string(goodRecords()) {
		v := make([]byte, 4)
		binary.BigEndian.PutUint32(v, uint32(r))
		b = append(b, v...)
	}
	f = inspectBytes(roll("utf32"), b)
	if f.Valid != 2 || f.Diagnostics.TextNUL != 0 || f.ZeroBytes == 0 || f.Status != review || !strings.Contains(f.Encoding, "UTF-32") {
		t.Fatal(f)
	}
	_ = utf8.Valid(b)
}
func TestBackupLockAndExistingCopyRefusesOverwrite(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "history.jsonl", []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n"))
	p := runPreserve(t, root, out)
	path := p.Entries[0].Backup
	unlock, e := storeLock(p.Folder)
	if e != nil {
		t.Fatal(e)
	}
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = preserve(s, out, true, nil); e == nil {
		t.Fatal("concurrent backup accepted")
	}
	unlock()
	if e = dedupCopy(path, []byte("bad")); e == nil {
		t.Fatal("dedup overwrote good backup")
	}
	if !bytes.Equal(read(t, path), []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n")) {
		t.Fatal("backup changed")
	}
}
func TestPaddingDoesNotReplaceGoodBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, "history.jsonl", []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n"))
	p := runPreserve(t, root, out)
	put(t, root, "history.jsonl", append([]byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n"), []byte("   \n")...))
	runPreserve(t, root, out)
	if !bytes.Equal(read(t, p.Entries[0].Backup), []byte("{\"session_id\":\"demo\",\"ts\":1234,\"text\":\"synthetic\"}\n")) {
		t.Fatal("padding replaced previous backup")
	}
}
func TestConfigMissingKeyCannotReplaceEvenWhenLarger(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	a := []byte("model = \"a\"\nmodel_reasoning_effort = \"high\"\n")
	put(t, root, "config.toml", a)
	p := runPreserve(t, root, out)
	put(t, root, "config.toml", []byte("model = \"a-much-longer-model-value\"\n"))
	runPreserve(t, root, out)
	if !bytes.Equal(read(t, p.Entries[0].Backup), a) {
		t.Fatal("config with missing key replaced backup")
	}
}
func TestCanceledDiscovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := discoverContext(ctx, false, []string{t.TempDir()}, nil)
	if !d.Cancelled {
		t.Fatal("discovery cancellation ignored")
	}
}
