package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const verifiedMeta = `{"type":"session_meta","timestamp":"2026-12-12T11:01:00Z","payload":{"id":"demo"}}` + "\n"
const verifiedNulls = `{"type":"session_meta","payload":{"id":"demo"},"value":null,"escaped":"\u0000"}` + "\n" + testMsg
const verifiedMsg = verifiedMeta + testMsg
const verifiedReply = `{"type":"response_item","timestamp":"2026-12-12T11:02:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Use take 3."}]}}` + "\n"
const validHistory = `{"session_id":"demo","text":"test","ts":1780000000}` + "\n"
const validIndexRow = `{"id":"demo","thread_name":"test","updated_at":"2026-12-12T11:00:00Z"}`

func invalidDB() []byte {
	b := bytes.Clone(testDatabase)
	b[100] = 0
	return b
}

func TestAccuracyConfigRules(t *testing.T) {
	r, e := readRules()
	if e != nil || len(r.Properties) < 100 || len(r.Definitions) < 200 {
		t.Fatal("embedded rules", e)
	}
	for _, s := range []string{"model='demo'", "model_reasoning_effort='high'", "approval_policy='never'", "[projects.'myTest']\ntrust_level='trusted'", "[features]\nmulti_agent=true", "[profiles.review]\nmodel='demo'", "[history]\npersistence='save-all'", "notify=['run','log']"} {
		if why := configMismatch([]byte(s)); why != "" {
			t.Error(s, why)
		}
	}
	for _, s := range []string{"model_reasoning_effort=42", "model_reasoning_effort=''", "model=true", "approval_policy='not-a-real-option'", "[profiles.review]\nmodel=false", "[projects.'PRIVATE_DATA']\ntrust_level=3", "PRIVATE_DATA='sensitive'", "[features]\nmulti_agent='yes'", "notify=['run',12]"} {
		f := inspectBytes(configName, []byte(s))
		if f.Status != review || f.Compatibility == "" || strings.Contains(f.Detail, "PRIVATE_DATA") || canPick(f) || f.CanBackup || f.VerifiedIssue {
			t.Errorf("expected compatibility review for %s, got %s", s, f.Detail)
		}
	}
}
func TestAccuracyProtectBothTrees(t *testing.T) {
	ctx := context.Background()
	root, prior, out := t.TempDir(), t.TempDir(), t.TempDir()
	rel := roll("odd") + ".zst"
	different := []byte(verifiedMsg + "{\"something_else\":1}\n")
	for _, x := range []struct {
		name      string
		good, odd []byte
	}{
		{configName, []byte("model_reasoning_effort='high'\n"), []byte("model_reasoning_effort=42\n")},
		{"history.jsonl", []byte(validHistory), []byte(validHistory + "{\"not_history\":true}\n")},
		{"session_index.jsonl", []byte(validIndexRow + "\n"), []byte("{\"id\":\"a\"}\n")},
		{roll("other"), []byte(verifiedMsg), different},
		{rel, rawZstd([]byte(verifiedMsg)), rawZstd(different)},
	} {
		p := put(t, prior, x.name, x.good)
		s := put(t, root, x.name, x.odd)
		a, b := checkedFile(ctx, root, x.name), checkedFile(ctx, prior, x.name)
		if a.Status != review || a.VerifiedIssue || a.CanBackup || a.CanInstall || a.CanIsolate || canPick(a) || healthIssue(a) == "" || fileLabel(b) != "Verified" {
			t.Fatal(x.name, a.Detail, b.Detail)
		}
		if _, e := validatedUpdateBytes(ctx, root, a); e == nil {
			t.Fatal("accepted unrecognized structure")
		}
		if d, _ := decideUpdate(ctx, root, prior, updateEntry{Name: x.name, Live: a, Backup: b}, false); d != retainGood {
			t.Fatal(d)
		}
		if d, _ := decideUpdate(ctx, root, prior, updateEntry{Name: x.name, Live: a}, false); d != skipCheck {
			t.Fatal(d)
		}
		if c, _ := verifyCopy(ctx, root, a); c.Confirmed || c.Verdict != chainReview {
			t.Fatal(c)
		}
		if !bytes.Equal(read(t, p), x.good) || !bytes.Equal(read(t, s), x.odd) {
			t.Fatal("modified input")
		}
	}
	p := auditForTest(t, root, out, prior)
	if p.Changes != 0 || p.Retained != 5 {
		t.Fatal(p.summary())
	}
}
func TestAccuracyRolloutVariants(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := roll("verify-11111111-2222-3333-4444-555555555555")
	good := strings.ReplaceAll(verifiedMsg, "demo", "11111111-2222-3333-4444-555555555555")
	for _, s := range []string{verifiedMsg, good + verifiedMeta, good + `{"type":"future","timestamp":"2026-12-16T00:00:00Z","payload":{}}` + "\n", strings.Replace(good, "2026-", "not-time-", 1), testMsg, "{}\n", "{\"data\":true}\n", good + "{unfinished", good + "[1]\n", good + "{\"trailing\":true,}\n"} {
		put(t, root, rel, []byte(s))
		f := checkedFile(ctx, root, rel)
		if f.Status == healthy || f.VerifiedIssue || canPick(f) {
			t.Fatalf("unexpected approval %s", f.Detail)
		}
	}
	put(t, root, rel, []byte(good))
	if f := checkedFile(ctx, root, rel); fileLabel(f) != "Verified" {
		t.Fatal(f.Detail)
	}
	for _, s := range []string{"", "   \n", "{}", "{ unfinished", "{\n\"a\":1\n}\n", "{\"id\":3,\"id\":4}", "{\"type\":\"something-new\"}\n"} {
		put(t, root, rel, []byte(s))
		f := checkedFile(ctx, root, rel)
		if f.VerifiedIssue || canPick(f) || f.Status == healthy {
			t.Fatalf("ambiguous data marked damaged or safe %s", f.Detail)
		}
	}
}
func TestAccuracyStandaloneZstd(t *testing.T) {
	root := t.TempDir()
	data := rawZstd([]byte("{\"example\":1}"))
	p := put(t, root, "example.json.zst", data)
	put(t, root, "auth.json.zst", data)
	s := testCheck(t, root)
	if len(s.Findings) != 1 {
		t.Fatal("sensitive or missed file")
	}
	f := s.Findings[0]
	if !f.FormatOnly || !f.Compressed || fileLabel(f) != "Format valid" || f.VerifiedIssue || canPick(f) || f.CanBackup || repairAllowed(f.Relative) {
		t.Fatal(f)
	}
	if !bytes.Equal(read(t, p), data) {
		t.Fatal("modified compressed document")
	}
}
func TestAccuracyContentAndPreservation(t *testing.T) {
	ctx := context.Background()
	root, live, out := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range [][]byte{[]byte("PK\x03\x04hello"), []byte("SQLite format 3\x00abc"), {31, 139, 8, 42}, rawZstd([]byte("{}")), []byte("model='example'\n"), []byte("{bad}"), {255, 254, 123, 0, 125, 0}} {
		p := put(t, root, "prefs.json", d)
		f := checkedFile(ctx, root, "prefs.json")
		if f.Status == healthy || f.VerifiedIssue || canPick(f) || !bytes.Equal(d, read(t, p)) {
			t.Fatal(f.Detail)
		}
	}
	data := rawZstd([]byte("{}\n{}\n"))
	p := put(t, root, "renamed.txt", data)
	c, e := checkJSONFile(ctx, p)
	if e != nil || c.Confirmed || !c.RoundTrip || !c.Decoded || !strings.Contains(c.Note, "JSON Lines") || c.Verdict != chainReview {
		t.Fatal(e, c)
	}
	wrong := []byte("model_reasoning_effort=42\n\x00")
	put(t, root, configName, wrong)
	batch, e := repairCopies(ctx, live, out, []copyInput{{root, configName, hash(wrong)}}, nil)
	if e != nil || batch.count() != 0 || batch.savedCount() != 1 || !bytes.Equal(read(t, filepath.Join(batch.Folder, "Originals", configName)), wrong) {
		t.Fatal(e, batch)
	}
	if _, e := os.Stat(filepath.Join(batch.Folder, "Ready", configName)); !os.IsNotExist(e) {
		t.Fatal("published incompatible config")
	}
}
