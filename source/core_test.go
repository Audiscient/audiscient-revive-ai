package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func put(t *testing.T, root, rel string, b []byte) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func read(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func roll(name string) string {
	return filepath.Join("sessions", "2026", "12", "06", "rollout-"+name+".jsonl")
}
func goodRecords() []byte {
	return []byte("{\"id\":1,\"value\":null}\n{\"id\":2,\"escaped\":\"\\u0000\"}\n")
}
func damagedRecords() []byte {
	return append(append([]byte("{\"id\":1,\"value\":null}\r\n"), []byte("{\"id\":\x00}\n{\"bad\":\xff}\n{\"id\":2,\"escaped\":\"\\u0000\"}\n")...), []byte("{\"truncated\":")...)
}
func utf16Bytes(s string, bom bool, be bool) []byte {
	var b []byte
	if bom {
		if be {
			b = []byte{0xfe, 0xff}
		} else {
			b = []byte{0xff, 0xfe}
		}
	}
	for _, v := range utf16.Encode([]rune(s)) {
		x := make([]byte, 2)
		if be {
			binary.BigEndian.PutUint16(x, v)
		} else {
			binary.LittleEndian.PutUint16(x, v)
		}
		b = append(b, x...)
	}
	return b
}
func find(t *testing.T, s ScanResult, rel string) Finding {
	t.Helper()
	for _, f := range s.Findings {
		if f.Relative == rel {
			return f
		}
	}
	t.Fatalf("missing %s", rel)
	return Finding{}
}

// Positive cases use records that pass the format and session checks.
// Keep arbitrary JSON for parser tests and refusal cases.
func trustedPair() []byte { return []byte(verifiedMsg) }
func brokenPair() []byte  { return []byte(verifiedMeta + "\x00\n\x00\n" + testMsg + "\x00\n") }
func historyPair() []byte {
	return []byte("{\"session_id\":\"demo\",\"ts\":1,\"text\":\"one\"}\n{\"session_id\":\"demo\",\"ts\":2,\"text\":\"two\"}\n")
}
func keyedMeta() string { return strings.Replace(verifiedMeta, "demo", exampleSessionID, 1) }

func scanFixture(t *testing.T) (string, string, ScanResult) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, ".codex")
	out := filepath.Join(base, "output")
	os.Mkdir(root, 0700)
	os.Mkdir(out, 0700)
	put(t, root, roll("damaged"), brokenPair())
	put(t, root, "config.toml", make([]byte, 300))
	put(t, root, "history.jsonl", historyPair())
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	return root, out, s
}
func TestStrictScopeDoesNotInventoryMedia(t *testing.T) {
	root := t.TempDir()
	paths := []string{"config.toml", "history.jsonl", "session_index.jsonl", roll("good"), filepath.Join("archived_sessions", "rollout-old.jsonl")}
	for _, p := range paths {
		put(t, root, p, goodRecords())
	}
	excluded := []string{"auth.json", "state.sqlite", "output.pdf", "image.png", "video.mp4", "audio.wav", "audio.mp3", "upload.jpg", filepath.Join("uploads", "rollout-bait.jsonl"), filepath.Join("generated", "config.toml"), filepath.Join("sessions", "2026", "12", "06", "rollout-bait.mp4"), filepath.Join("sessions", "2026", "12", "06", "other.jsonl"), filepath.Join("sessions", "2026", "12", "06", "output", "rollout-bait.jsonl"), filepath.Join("archived_sessions", "upload.png"), filepath.Join("sessions", "x2026", "12", "06", "rollout-bait.jsonl")}
	for _, p := range excluded {
		put(t, root, p, make([]byte, 1024))
		if classify(p) != "" {
			t.Fatalf("allowlist accepted %s", p)
		}
	}
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(s.Findings) != len(paths) || len(s.Warnings) != 0 {
		t.Fatalf("unexpected inventory: %+v", s)
	}
	for _, p := range paths {
		find(t, s, p)
	}
	for _, p := range excluded {
		if !bytes.Equal(read(t, filepath.Join(root, p)), make([]byte, 1024)) {
			t.Fatal("excluded file changed")
		}
	}
}
func TestNullLiteralAndEscapedNull(t *testing.T) {
	f := inspectBytes(roll("good"), []byte(verifiedNulls))
	if f.Status != healthy || f.Valid != 2 || f.Invalid != 0 || f.ZeroBytes != 0 || f.CanInstall || f.CanIsolate {
		t.Fatalf("%+v", f)
	}
	f = inspectBytes("history.jsonl", []byte("null\n"))
	if f.Invalid != 0 || f.Valid != 1 || f.CanInstall || f.CanIsolate {
		t.Fatalf("%+v", f)
	}
}
func TestUTF16NormalZeros(t *testing.T) {
	for _, be := range []bool{false, true} {
		for _, bom := range []bool{false, true} {
			f := inspectBytes(roll("unicode"), utf16Bytes(string(goodRecords()), bom, be))
			if f.Status != review || f.Valid != 2 || f.Invalid != 0 || f.ZeroBytes == 0 || f.CanInstall || f.CanIsolate {
				t.Fatalf("%+v", f)
			}
		}
	}
}
func TestRecoveryOnlyIntactRecords(t *testing.T) {
	f := inspectBytes(roll("damaged"), damagedRecords())
	if f.Status != review || f.CanInstall || f.CanIsolate || f.Valid != 2 || f.Invalid != 3 || f.ZeroBytes != 1 {
		t.Fatalf("mixed failures must stop automatic repair: %+v", f)
	}
	f = inspectBytes(roll("damaged"), brokenPair())
	if f.Status != partial || f.Valid != 2 || f.Invalid != 3 || !f.CanInstall || !f.CanIsolate || f.ZeroBytes != 3 {
		t.Fatalf("%+v", f)
	}
	r := parseRecords(damagedRecords(), true)
	if !bytes.Equal(r.recovered, goodRecords()) {
		t.Fatalf("%q", r.recovered)
	}
	if len(r.rejected) != 3 || r.rejected[0] != 2 || r.rejected[1] != 3 || r.rejected[2] != 5 {
		t.Fatalf("%v", r.rejected)
	}
}
func TestAllZeroAndEmptyRequireDifferentTreatment(t *testing.T) {
	f := inspectBytes("config.toml", make([]byte, 100))
	if f.Status != backupNeeded || f.Valid != 0 || f.CanInstall || !f.CanIsolate {
		t.Fatalf("%+v", f)
	}
	f = inspectBytes("config.toml", nil)
	if f.Status != review || f.CanIsolate {
		t.Fatalf("%+v", f)
	}
	f = inspectBytes("history.jsonl", nil)
	if f.Status != review || f.CanIsolate {
		t.Fatalf("%+v", f)
	}
	f = inspectBytes(roll("empty"), nil)
	if f.Status != review || f.VerifiedIssue || f.CanInstall {
		t.Fatalf("%+v", f)
	}
}
func TestFullConfigurationValidation(t *testing.T) {
	for _, b := range []string{"model = \"abc\" # good\n[features]\nmulti_agent = true\n", "model = \"a#b\"\n", "notify = [\n  \"x\",\n]\n"} {
		f := inspectBytes("config.toml", []byte(b))
		if f.Status != healthy || f.CanIsolate || f.CanInstall {
			t.Fatalf("%+v", f)
		}
	}
	f := inspectBytes("config.toml", []byte("model = \"unterminated\n"))
	if f.Status != review || !strings.Contains(f.Detail, "TOML syntax error") || f.CanIsolate {
		t.Fatalf("%+v", f)
	}
	f = inspectBytes("config.toml", []byte("model = \x00\n"))
	if f.Status != backupNeeded || !f.CanIsolate {
		t.Fatalf("%+v", f)
	}
}
func TestMisnamedMediaStopsBeforeProcessing(t *testing.T) {
	root := t.TempDir()
	put(t, root, roll("mislabeled"), append([]byte("%PDF-1.7"), make([]byte, 128)...))
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, roll("mislabeled"))
	if f.Status != notValidated || f.CanBackup || f.CanInstall || f.SHA256 != "" || !strings.Contains(f.Detail, "Detected binary") || fileLabel(f) != "Unsupported" {
		t.Fatalf("%+v", f)
	}
}
func TestPreservationVerifiedAndOriginalUntouched(t *testing.T) {
	root, out, s := scanFixture(t)
	p, e := preserve(s, out, false, nil)
	if e != nil || p.Errors != 0 || len(p.Generated) != 1 || len(p.Entries) != 2 {
		t.Fatalf("%+v %v", p, e)
	}
	for _, ent := range p.Entries {
		src := read(t, filepath.Join(root, ent.Relative))
		if hash(src) != ent.SHA256 || !bytes.Equal(src, read(t, ent.Quarantine)) {
			t.Fatalf("bad copy %+v", ent)
		}
	}
	if !bytes.Equal(read(t, p.Generated[0].Output), trustedPair()) {
		t.Fatal("bad recovery")
	}
	if !bytes.Equal(read(t, filepath.Join(root, roll("damaged"))), brokenPair()) {
		t.Fatal("source changed")
	}
	if _, e := os.Stat(filepath.Join(p.Folder, "backup", "history.jsonl")); !os.IsNotExist(e) {
		t.Fatal("healthy file included in issue-only operation")
	}
	all, e := preserve(s, out, true, nil)
	if e != nil || all.Errors != 0 || len(all.Entries) != 3 {
		t.Fatalf("%+v %v", all, e)
	}
	report, e := saveReport(s, out)
	if e != nil || !strings.Contains(string(read(t, report)), "SHA256") {
		t.Fatal(e)
	}
}
func TestNoOutputUnderCodexAndNoOverwrites(t *testing.T) {
	root, out, s := scanFixture(t)
	if _, e := preserve(s, root, true, nil); e == nil {
		t.Fatal("allowed live output")
	}
	if _, e := saveReport(s, root); e == nil {
		t.Fatal("allowed live report")
	}
	p := filepath.Join(out, "existing.txt")
	put(t, out, "existing.txt", []byte("keep"))
	if e := writeNew(p, []byte("replace")); e == nil || string(read(t, p)) != "keep" {
		t.Fatal("overwrote")
	}
}
func TestChangedSourceRefusesPreservation(t *testing.T) {
	root, out, s := scanFixture(t)
	put(t, root, roll("damaged"), trustedPair())
	p, e := preserve(s, out, false, nil)
	if e != nil || p.Errors != 1 || len(p.Generated) != 0 {
		t.Fatalf("%+v %v", p, e)
	}
	if !bytes.Equal(read(t, filepath.Join(root, roll("damaged"))), trustedPair()) {
		t.Fatal("source modified")
	}
}
func TestLivePreparationRequiresExplicitConfirmation(t *testing.T) {
	root, out, s := scanFixture(t)
	f := find(t, s, roll("damaged"))
	p, e := preserve(s, out, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Generated) != 1 {
		t.Fatalf("expected one validated repair: %+v", p)
	}
	g := p.Generated[0]
	for _, c := range []struct {
		typed  string
		closed bool
	}{{"", true}, {"replace", true}, {"REPLACE", false}} {
		if _, _, _, e := prepareLive(s, f, &g, out, "REPLACE", c.typed, c.closed); e == nil {
			t.Fatal("confirmation bypass")
		}
	}
	d, orig, repl, e := prepareLive(s, f, &g, out, "REPLACE", "REPLACE", true)
	if e != nil || !bytes.Equal(orig, brokenPair()) || !bytes.Equal(repl, trustedPair()) || !bytes.Equal(read(t, filepath.Join(d, "original", f.Relative)), orig) {
		t.Fatalf("%s %v", d, e)
	}
	if !bytes.Equal(read(t, filepath.Join(root, f.Relative)), orig) {
		t.Fatal("preparation modified source")
	}
}
func TestLivePreparationRefusesTamperedOutputAndStaleSource(t *testing.T) {
	root, out, s := scanFixture(t)
	f := find(t, s, roll("damaged"))
	p, e := preserve(s, out, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Generated) != 1 {
		t.Fatalf("expected one validated repair: %+v", p)
	}
	g := p.Generated[0]
	if e := os.WriteFile(g.Output, []byte("{\"changed\":true}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e := prepareLive(s, f, &g, out, "REPLACE", "REPLACE", true); e == nil {
		t.Fatal("tampered output accepted")
	}
	put(t, root, f.Relative, trustedPair())
	if _, _, _, e := prepareLive(s, f, &g, out, "REPLACE", "REPLACE", true); e == nil {
		t.Fatal("stale source accepted")
	}
}
func TestSymlinkRefused(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "state")
	os.Mkdir(root, 0700)
	outside := put(t, base, "media.wav", make([]byte, 10))
	if e := os.Symlink(outside, filepath.Join(root, "config.toml")); e != nil {
		t.Skip("symlink creation unavailable")
	}
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(s.Findings) != 0 || len(s.Warnings) == 0 {
		t.Fatalf("linked state read: %+v", s)
	}
}
func TestLargeZeroFilledRolloutVerifiedWithoutLiveAction(t *testing.T) {
	root := t.TempDir()
	p := put(t, root, roll("large"), nil)
	if e := os.Truncate(p, maxFile+1); e != nil {
		t.Fatal(e)
	}
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, roll("large"))
	if !f.CanBackup || f.SHA256 == "" || f.Status != backupNeeded || !f.VerifiedIssue || f.CanInstall || f.CanIsolate || f.ZeroBytes != maxFile+1 {
		t.Fatalf("%+v", f)
	}
}
