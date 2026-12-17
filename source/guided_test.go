package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const exampleID = "aaaaaaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee"

func guidedFixture(t *testing.T) (ScanResult, Finding, string, []byte, []byte, []byte) {
	t.Helper()
	root, out := t.TempDir(), t.TempDir()
	rel := roll("2026-11-22T23-23-11-"+exampleID) + ".zst"
	var healthy, damaged, salvage bytes.Buffer
	for i := 1; i <= 281; i++ {
		line := []byte(fmt.Sprintf("{\"id\":%d,\"type\":\"event_msg\",\"timestamp\":\"2026-12-12T11:01:00Z\",\"payload\":{\"type\":\"user_message\",\"message\":%q}}\n", i, "synthetic record"))
		if i == 1 {
			line = []byte(fmt.Sprintf("{\"id\":1,\"type\":\"session_meta\",\"timestamp\":\"2026-12-12T11:00:00Z\",\"payload\":{\"id\":%q}}\n", exampleID))
		}
		healthy.Write(line)
		if i == 213 {
			damaged.Write(make([]byte, 396))
			damaged.WriteByte('\n')
		} else {
			damaged.Write(line)
			salvage.Write(line)
		}
	}
	raw, e := rawFrame(damaged.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, rel, raw)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if f.Status != partial || !f.VerifiedIssue || f.Valid != 280 || f.Invalid != 1 || f.ZeroBytes != 396 || f.DestroyedRecords != 1 || f.DamagedRecords != 0 || len(f.Damage) != 1 || f.Damage[0].Line != 213 || f.Damage[0].Bytes != 397 || !f.Damage[0].PaddingOnly {
		t.Fatalf("wrong diagnosis: %+v", f)
	}
	return s, f, out, raw, healthy.Bytes(), salvage.Bytes()
}
func TestGuidedExactIncidentSalvage(t *testing.T) {
	s, f, out, raw, _, salvage := guidedFixture(t)
	p, e := prepareGuided(s, f, out, nil, nil)
	if e != nil || !p.Installable || p.Records != 280 || p.Missing != 1 || p.Restored != 0 {
		t.Fatalf("%+v %v", p, e)
	}
	a, b, e := verifyGuidedPlan(s, f, p, out)
	if e != nil || !bytes.Equal(a, raw) {
		t.Fatalf("%v", e)
	}
	got, e := decodedLive(f.Relative, b)
	if e != nil || !bytes.Equal(got, salvage) {
		t.Fatal("wrong prepared payload", e)
	}
	if !bytes.Equal(read(t, p.Original), raw) || !bytes.Equal(read(t, filepath.Join(s.Root, f.Relative)), raw) {
		t.Fatal("original not preserved")
	}
	if _, _, e := applyGuided(s, f, p, out, false); e == nil {
		t.Fatal("unapproved live write")
	}
	p2, e := prepareGuided(s, f, out, nil, nil)
	if e != nil || p2.Prepared != p.Prepared || p2.Original != p.Original {
		t.Fatal("duplicate or failed plan", e)
	}
}
func TestGuidedMatchingCopyAcrossFormats(t *testing.T) {
	s, f, out, raw, healthy, _ := guidedFixture(t)
	extra := t.TempDir()
	candidate := put(t, extra, "rollout-relocated-"+exampleID+".jsonl", healthy)
	// Deliberately similar names in excluded upload directories must not be read.
	put(t, extra, filepath.Join("uploads", filepath.Base(candidate)), healthy)
	put(t, extra, filepath.Join("generated", filepath.Base(candidate)), healthy)
	put(t, extra, "unrelated.mp4", make([]byte, 200))
	r := findEarlier(context.Background(), s, f, out, []string{extra}, false, nil)
	var match *EarlierCopy
	for _, c := range r.Copies {
		if c.Path == candidate {
			cc := c
			match = &cc
		}
		if within(c.Path, filepath.Join(extra, "uploads")) || within(c.Path, filepath.Join(extra, "generated")) {
			t.Fatal("excluded upload found")
		}
	}
	if match == nil || !match.Eligible || match.Records != 281 {
		t.Fatalf("%+v", r)
	}
	p, e := prepareGuided(s, f, out, match, nil)
	if e != nil || !p.Installable || p.Restored != 1 || p.Records != 281 {
		t.Fatalf("%+v %v", p, e)
	}
	_, b, e := verifyGuidedPlan(s, f, p, out)
	if e != nil {
		t.Fatal(e)
	}
	d, e := decodedLive(f.Relative, b)
	if e != nil || !bytes.Equal(d, healthy) {
		t.Fatal("did not restore candidate", e)
	}
	if !bytes.Equal(read(t, filepath.Join(s.Root, f.Relative)), raw) {
		t.Fatal("live changed")
	}
	if e = os.WriteFile(candidate, append(append([]byte{}, healthy...), []byte("{\"extra\":1}\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = verifyGuidedPlan(s, f, p, out); e == nil {
		t.Fatal("changed candidate accepted")
	}
}
func TestGuidedDivergentAndSiblingBlocked(t *testing.T) {
	s, f, out, raw, healthy, _ := guidedFixture(t)
	d := bytes.Replace(healthy, []byte(`"id":1,`), []byte(`"id":9999,`), 1)
	p := put(t, t.TempDir(), filepath.Base(f.Relative[:len(f.Relative)-4]), d)
	original, _ := decodedLive(f.Relative, raw)
	c := candidateFor(f, original, p)
	if c.Eligible {
		t.Fatal("divergent snapshot accepted")
	}
	put(t, s.Root, f.Relative[:len(f.Relative)-4], healthy)
	plan, e := prepareGuided(s, f, out, nil, nil)
	if e != nil || plan.Installable || plan.Original == "" || plan.Export == "" {
		t.Fatalf("%+v %v", plan, e)
	}
}
func TestGuidedPreparedTamperingAndReviewBlock(t *testing.T) {
	s, f, out, raw, _, _ := guidedFixture(t)
	p, e := prepareGuided(s, f, out, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p.Prepared, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = verifyGuidedPlan(s, f, p, out); e == nil {
		t.Fatal("tampered stage accepted")
	}
	if _, e = saveDecision(s, f, out, "PASSED"); e != nil {
		t.Fatal(e)
	}
	if _, e = prepareGuided(s, f, out, nil, nil); e == nil {
		t.Fatal("stored pass ignored")
	}
	if !bytes.Equal(read(t, filepath.Join(s.Root, f.Relative)), raw) {
		t.Fatal("live changed")
	}
}
func TestGuidedNoIntactRecordsNeedsBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("allzeros-"+exampleID) + ".zst"
	raw, _ := rawFrame(append(make([]byte, 396), '\n'))
	put(t, root, rel, raw)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	if f.Status != backupNeeded || f.Valid != 0 {
		t.Fatalf("%+v", f)
	}
	p, e := prepareGuided(s, f, out, nil, nil)
	if e != nil || p.Installable || p.Export != "" || p.Original == "" {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestGuidedZstdMultipleRawBlocks(t *testing.T) {
	b := bytes.Repeat([]byte("abcdefghij"), 50000)
	z, e := rawFrame(b)
	if e != nil {
		t.Fatal(e)
	}
	d, e := decodedLive("x.jsonl.zst", z)
	if e != nil || !bytes.Equal(d, b) {
		t.Fatal("multi-block encoding failed", e)
	}
	// Optional test artifact, synthetic only; used for reference libzstd validation.
	if path := os.Getenv("CODEX_TEST_FRAME"); path != "" {
		if e = os.WriteFile(path, z, 0600); e != nil {
			t.Fatal(e)
		}
	}
}
func TestGuidedCanceledSearch(t *testing.T) {
	s, f, out, _, _, _ := guidedFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := findEarlier(ctx, s, f, out, nil, false, nil)
	if !r.Incomplete || len(r.Copies) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestGuidedUndoRequiresExactInstalledBytes(t *testing.T) {
	s, f, out, raw, _, _ := guidedFixture(t)
	p, e := prepareGuided(s, f, out, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	live := filepath.Join(s.Root, f.Relative)
	replacement := read(t, p.Prepared)
	// Simulate platform commit in isolated fixture, never real data.
	if e = os.WriteFile(live, replacement, 0600); e != nil {
		t.Fatal(e)
	}
	a, b, e := verifyUndoGuided(p)
	if e != nil || !bytes.Equal(a, replacement) || !bytes.Equal(b, raw) {
		t.Fatal("undo preview invalid", e)
	}
	if _, _, e = undoGuided(p, false); e == nil {
		t.Fatal("unapproved undo")
	}
	if e = os.WriteFile(live, append(replacement, 0), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = verifyUndoGuided(p); e == nil {
		t.Fatal("undo would discard changed live bytes")
	}
}
func TestGuidedTOMLFromManagedBackup(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	good := []byte("model = \"synthetic\"\n[profiles.demo]\nmodel = \"demo\"\n")
	if !trustedBackup("config.toml", good) {
		t.Fatal("Known-good TOML failed native parser or schema validation")
	}
	put(t, root, "config.toml", good)
	runPreserve(t, root, out)
	bad := make([]byte, 300)
	put(t, root, "config.toml", bad)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, "config.toml")
	r := findEarlier(context.Background(), s, f, out, nil, false, nil)
	if len(r.Copies) != 1 || !r.Copies[0].Eligible {
		t.Fatalf("%+v", r)
	}
	p, e := prepareGuided(s, f, out, &r.Copies[0], nil)
	if e != nil || !p.Installable {
		t.Fatalf("%+v %v", p, e)
	}
	a, b, e := verifyGuidedPlan(s, f, p, out)
	if e != nil || !bytes.Equal(a, bad) || !bytes.Equal(b, good) {
		t.Fatal("wrong config restoration", e)
	}
}
