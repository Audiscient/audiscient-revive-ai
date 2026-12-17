package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Synthetic, independent of any customer session data. A small legal raw Zstd
// frame: single segment, one raw final block, no dictionary or checksum.
func rawZstd(b []byte) []byte {
	if len(b) > 255 {
		panic("test frame too long")
	}
	n := len(b)<<3 | 1
	return append([]byte{0x28, 0xb5, 0x2f, 0xfd, 0x20, byte(len(b)), byte(n), byte(n >> 8), byte(n >> 16)}, b...)
}
func TestLegalUnusualSeparatorsRemainHealthy(t *testing.T) {
	root := t.TempDir()
	rel := roll("legal-separators")
	b := []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"demo\"},\"text\":\"A\u2028B\u2029C\u0085D\",\"value\":null,\"escaped\":\"\\u0000\"}\n")
	p := put(t, root, rel, b)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if !streamTrusted(f) || f.VerifiedIssue || f.UnusualSeparators != 3 || f.OutsideSeparators != 0 || f.ZeroBytes != 0 || f.Valid != 1 || len(f.Characters) != 3 {
		t.Fatalf("%+v", f)
	}
	if f.Characters[0].Offset != int64(bytes.Index(b, []byte("\u2028"))) || f.Characters[0].Context != "inside string" {
		t.Fatal(f.Characters)
	}
	v, e := loadTextView(s, f)
	if e != nil || !strings.Contains(v.page(0), `\u2028`) {
		t.Fatalf("%v %v", v, e)
	}
	if !bytes.Equal(read(t, p), b) {
		t.Fatal("scan/view changed source")
	}
}
func TestSeparatorOutsideJSONAndSecondPass(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("outside")
	b := []byte("{\"id\":1}\n{\"id\":2}\u2028\x00{\"id\":3}\n{\"id\":4}\n")
	put(t, root, rel, b)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if f.Status != partial || !f.VerifiedIssue || f.OutsideSeparators != 1 || f.Invalid != 1 || f.Valid != 2 || f.RejectedBytes != int64(len("{\"id\":2}\u2028\x00{\"id\":3}\n")) {
		t.Fatalf("%+v", f)
	}
	p, e := preserveMode(s, out, "recover", nil)
	if e != nil || p.Errors != 0 || len(p.Generated) != 1 {
		t.Fatalf("%+v %v", p, e)
	}
	if string(read(t, p.Generated[0].Output)) != "{\"id\":1}\n{\"id\":4}\n" {
		t.Fatal("invalid line partially rewritten")
	}
}
func TestBlankOrUnfinishedWriteIsNotConfirmedDamage(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ name, b string }{{"blank", " \t\n"}, {"empty", ""}, {"tail", "{\"id\":1}\n{\"id\":"}, {"valid-with-blank", "{\"id\":1}\n\n"}, {"literal-null", "null\n"}} {
		rel := roll(tc.name)
		put(t, root, rel, []byte(tc.b))
		f := inspectState(context.Background(), root, rel, nil)
		if f.VerifiedIssue || f.CanIsolate || f.CanInstall || f.Status != review {
			t.Fatalf("%s: %+v", tc.name, f)
		}
	}
}
func TestCompressedAndPlainCoexistWithoutFalsePositive(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("same")
	zrel := rel + ".zst"
	b := []byte(verifiedNulls)
	raw := rawZstd(b)
	put(t, root, rel, b)
	put(t, root, zrel, raw)
	s, e := scan(root, nil)
	if e != nil || len(s.Findings) != 2 {
		t.Fatalf("%+v %v", s, e)
	}
	a, z := find(t, s, rel), find(t, s, zrel)
	if !streamTrusted(a) || !streamTrusted(z) || !z.Compressed || z.Valid != 2 || z.ZeroBytes != 0 || !bytes.Contains(raw, []byte{0}) {
		t.Fatalf("%+v %+v", a, z)
	}
	p, e := preserveMode(s, out, "backup", nil)
	if e != nil || p.Errors != 0 || len(p.Entries) != 2 {
		t.Fatalf("%+v %v", p, e)
	}
	for _, ent := range p.Entries {
		if ent.Relative == zrel && !bytes.Equal(read(t, ent.Backup), raw) {
			t.Fatal("compressed backup changed bytes")
		}
	}
	v, e := loadTextView(s, z)
	if e != nil || !strings.Contains(v.page(0), `"value":null`) {
		t.Fatalf("%v %v", v, e)
	}
}
func TestCompressedDamagedRecoveryExportOnly(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("zbad") + ".zst"
	raw := rawZstd(brokenPair())
	p := put(t, root, rel, raw)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if f.Status != partial || !f.VerifiedIssue || f.CanInstall || f.CanIsolate || f.Valid != 2 || f.Invalid != 3 {
		t.Fatalf("%+v", f)
	}
	r, e := preserveMode(s, out, "recover", nil)
	if e != nil || r.Errors != 0 || len(r.Generated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	if !bytes.Equal(read(t, r.Generated[0].Output), trustedPair()) || !bytes.Equal(read(t, p), raw) || !bytes.Equal(read(t, r.Entries[0].Quarantine), raw) {
		t.Fatal("incorrect recovery or changed original")
	}
}
func TestCompressedMismatchAndTruncationNeverAuthorize(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		rel string
		b   []byte
	}{{roll("wrong-extension"), rawZstd(goodRecords())}, {roll("wrong-header") + ".zst", goodRecords()}, {roll("truncated-zstd") + ".zst", rawZstd(goodRecords())[:12]}} {
		put(t, root, tc.rel, tc.b)
		f := inspectState(context.Background(), root, tc.rel, nil)
		if f.Status != notValidated || f.VerifiedIssue || f.CanBackup || f.CanInstall || f.CanIsolate {
			t.Fatalf("%+v", f)
		}
	}
}
func TestZstdCompressedBlocksWithChecksum(t *testing.T) {
	root := t.TempDir()
	rel := roll("compressed-blocks") + ".zst"
	raw, e := hex.DecodeString("28b52ffd04585d010024027b2274657874223a22616263e280a8646566222c2276616c7565223a6e756c6c7d0a01001a69f1d513fd72658c")
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, rel, raw)
	f := inspectState(context.Background(), root, rel, nil)
	if f.Status != review || f.VerifiedIssue || f.Compatibility == "" || canPick(f) || f.Valid != 100 || f.UnusualSeparators != 100 || f.OutsideSeparators != 0 {
		t.Fatalf("%+v", f)
	}
	raw[len(raw)-1] ^= 1
	put(t, root, rel, raw)
	f = inspectState(context.Background(), root, rel, nil)
	if f.Status != notValidated || f.VerifiedIssue || f.CanBackup {
		t.Fatalf("%+v", f)
	}
}
func TestSavedPassNeverAuthorizesRepairOrBadBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("review")
	good := trustedPair()
	put(t, root, rel, good)
	first := runPreserve(t, root, out)
	if len(first.Entries) != 1 {
		t.Fatalf("expected one entry: %+v", first)
	}
	prior := first.Entries[0].Backup
	put(t, root, rel, brokenPair())
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	g, e := saveDecision(s, f, out, "PASSED")
	if e != nil || g.Decision != "PASSED" || g.Status != partial {
		t.Fatalf("%+v %v", g, e)
	}
	if e = attachDecisions(&s, out); e != nil {
		t.Fatal(e)
	}
	if d := find(t, s, rel); d.Decision != "PASSED" || !strings.Contains(d.BackupComparison, "Prior validated copy") {
		t.Fatalf("%+v", d)
	}
	for _, mode := range []string{"backup", "recover", "quarantine"} {
		r, e := preserveMode(s, out, mode, nil)
		if e != nil || r.Errors != 1 || len(r.Generated) != 0 {
			t.Fatalf("%s: %+v %v", mode, r, e)
		}
	}
	if _, _, _, e = prepareLive(s, f, nil, out, "ISOLATE", "ISOLATE", true); e == nil {
		t.Fatal("persisted pass bypassed via stale finding")
	}
	if !bytes.Equal(read(t, prior), good) {
		t.Fatal("bad backup overwrote good")
	}
	put(t, root, rel, append(brokenPair(), []byte("x\n")...))
	s, e = scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = attachDecisions(&s, out); e != nil || find(t, s, rel).Decision != "" {
		t.Fatal("approval not invalidated")
	}
}
func TestRestorePreparationUsesValidatedExactPath(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("restore")
	put(t, root, rel, trustedPair())
	runPreserve(t, root, out)
	bad := make([]byte, 100)
	p := put(t, root, rel, bad)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = attachDecisions(&s, out); e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if _, _, _, e = prepareLive(s, f, nil, out, "RESTORE", "", true); e == nil {
		t.Fatal("restore authorized without typed confirmation")
	}
	_, a, b, e := prepareLive(s, f, nil, out, "RESTORE", "RESTORE", true)
	if e != nil || !bytes.Equal(a, bad) || !bytes.Equal(b, trustedPair()) || !bytes.Equal(read(t, p), bad) {
		t.Fatalf("restore staging failed: %v", e)
	}
}
func TestReviewAndUndoKeepAutomatedVerdict(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("review-undo")
	put(t, root, rel, []byte(verifiedMsg))
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if _, e = saveDecision(s, f, out, "CONFIRMED"); e == nil {
		t.Fatal("manual confirmation promoted healthy file to issue")
	}
	g, e := saveDecision(s, f, out, "DEFERRED")
	if e != nil || g.Status != healthy || g.Decision != "DEFERRED" {
		t.Fatalf("%+v %v", g, e)
	}
	g, e = saveDecision(s, g, out, "")
	if e != nil || g.Decision != "" || g.Status != healthy {
		t.Fatalf("%+v %v", g, e)
	}
	if e = attachDecisions(&s, out); e != nil || find(t, s, rel).Decision != "" {
		t.Fatal("undo not persisted")
	}
}
func TestLargeHealthyRolloutWith18MiBRecords(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic stream")
	}
	root, out := t.TempDir(), t.TempDir()
	rel := roll("large-healthy")
	p := put(t, root, rel, nil)
	f, e := os.OpenFile(p, os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	record := append([]byte("{\"text\":\""), bytes.Repeat([]byte("x"), 18*1024*1024)...)
	prefix := append(record, []byte("\u2028\",")...)
	for i := 0; i < 8; i++ {
		suffix := testMsg
		if i == 0 {
			suffix = verifiedMeta
		}
		record = append(prefix, suffix[1:]...)
		if _, e = f.Write(record); e != nil {
			f.Close()
			t.Fatal(e)
		}
	}
	f.Close()
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	g := find(t, s, rel)
	if !streamTrusted(g) || g.Valid != 8 || g.Size <= maxFile || g.UnusualSeparators != 8 || g.OutsideSeparators != 0 || g.VerifiedIssue {
		t.Fatalf("%+v", g)
	}
	unvalidated := g
	unvalidated.SHA256 = ""
	unvalidated.Status = notValidated
	unvalidated.CanBackup = false
	v, e := loadTextView(s, unvalidated)
	if e != nil || !v.Large || len(v.Data) != 0 || v.pages() < 100 || !strings.HasPrefix(v.page(0), `{"text":"`) {
		t.Fatalf("large viewer: %v", e)
	}
	r, e := preserveMode(s, out, "backup", nil)
	if e != nil || r.Errors != 0 || len(r.Entries) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	h, n, e := digestPath(r.Entries[0].Backup)
	if e != nil || h != g.SHA256 || n != g.Size {
		t.Fatal("streamed backup verification failed")
	}
	r, e = preserveMode(s, out, "backup", nil)
	if e != nil || r.Errors != 0 || !strings.Contains(r.Entries[0].Note, "reused") {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestOversizedValidRecordFailsClosed(t *testing.T) {
	if testing.Short() {
		t.Skip("large record test")
	}
	root := t.TempDir()
	rel := roll("overlong")
	p := put(t, root, rel, nil)
	f, e := os.OpenFile(p, os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString(`{"text":"`)
	buf := bytes.Repeat([]byte("x"), 1024*1024)
	for i := 0; i < 65; i++ {
		if _, e = f.Write(buf); e != nil {
			f.Close()
			t.Fatal(e)
		}
	}
	f.WriteString("\"}\n")
	f.Close()
	g := inspectState(context.Background(), root, rel, nil)
	if g.Status != notValidated || g.VerifiedIssue || g.CanInstall || g.CanIsolate || g.CanBackup {
		t.Fatalf("%+v", g)
	}
}
func TestStreamCancellationInsideFile(t *testing.T) {
	root := t.TempDir()
	rel := roll("cancel-stream")
	put(t, root, rel, bytes.Repeat(goodRecords(), 100000))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, e := scanContext(ctx, root, func(file string, i, n int) {
		if strings.Contains(file, "MiB") {
			cancel()
		}
	})
	if e != context.Canceled || len(s.Findings) != 0 {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestCompressedStateInUploadsNotEnumerated(t *testing.T) {
	root := t.TempDir()
	put(t, root, filepath.Join("uploads", "rollout-bait.jsonl.zst"), rawZstd(goodRecords()))
	put(t, root, filepath.Join("archived_sessions", "rollout-bait.mp4"), []byte{0, 0, 0})
	s, e := scan(root, nil)
	if e != nil || len(s.Findings) != 0 {
		t.Fatalf("%+v %v", s, e)
	}
}
