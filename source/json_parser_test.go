package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONStrictGrammarAndLocations(t *testing.T) {
	ctx := context.Background()
	for _, input := range []string{`{"arr":[1,true,false,null,"\\","\u0000","😀","\ud800\udc00",{"nested":"a,b}"}],"wide":1e9999}`, "  null\n", "[1,2]", "-0.1e+20", `{"a":0,"b":{"a":1}}`} {
		a, e := auditJSON(ctx, []byte(input), false, true)
		if e != nil || a.valid() != 1 || a.invalid()+a.uncertain() != 0 {
			t.Fatal(e, a)
		}
	}
	for _, test := range []struct {
		input     string
		line, col int64
		reason    string
	}{
		{"{\r\n \"a\": 1,\r\n \"b\": ]}", 3, 7, "syntax"},
		{"  {} \t []", 1, 8, "Extra data"},
		{"{\"汉\":0,}", 1, 10, "syntax"},
		{"{\"a\":", 1, 6, "complete"},
		{"\n {\"a\":1,\"\\u0061\":2}", 2, 9, "Duplicate"},
		{`{"n":"\ud800"}`, 1, 7, "Unicode"},
		{"  {\"x\":\"a\x00c\"}", 1, 10, "NUL inside"},
	} {
		a, e := auditJSON(ctx, []byte(test.input), false, true)
		if e != nil || len(a.Examples) != 1 {
			t.Fatal(e, a)
		}
		p := a.Examples[0]
		if p.Line != test.line || p.ByteColumn != test.col || !strings.Contains(p.Reason, test.reason) {
			t.Errorf("got %+v, want line %d column %d %s", p, test.line, test.col, test.reason)
		}
	}
	for _, bad := range []string{"{}{}", "1 2", "-01", "false!", "[1,]", "{\"a\":1,}", `"\q"`, "/*comment*/{}", "{\"a\":NaN}", "[1e]", "[+1]", "{\"a\":1,\"a\":2}", "\"\x00\""} {
		if strictJSON([]byte(bad)) {
			t.Fatal("accepted invalid or ambiguous input")
		}
	}
	a, e := auditJSON(ctx, []byte(strings.Repeat("[", 10005)+strings.Repeat("]", 10005)), false, true)
	if e != nil || a.Limit != 1 || !a.reviewOnly() {
		t.Fatal("depth", e, a)
	}
}
func TestJSONLinesSeparateSyntaxFromStructure(t *testing.T) {
	ctx := context.Background()
	raw := []byte("{\"a\":null}\r\nnull\n\"\\u0000\"\n[]\n \n{}\t{}\n {\"b\":}\n {\"id\":2}")
	a, e := auditJSON(ctx, raw, true, true)
	if e != nil || a.Objects != 2 || a.Scalars != 2 || a.Arrays != 1 || a.Blank != 1 || a.Trailing != 1 || a.Syntax != 1 || a.invalid() != 2 || !a.reviewOnly() || len(a.Examples) != 4 {
		t.Fatal(a, e)
	}
	for _, n := range []string{"state.jsonl", roll("mixed"), roll("z") + ".zst"} {
		root := t.TempDir()
		b := raw
		if compressed(n) {
			b, e = encodeCheckedLog(n, raw)
			if e != nil {
				t.Fatal(e)
			}
		}
		path := put(t, root, n, b)
		f := checkedFile(ctx, root, n)
		c, _ := verifyCopy(ctx, root, f)
		if f.Status != review || canPick(f) || f.VerifiedIssue || c.Confirmed || c.Verdict != chainReview || c.JSON == nil || c.JSON.jsonCounts != a.jsonCounts || !bytes.Equal(read(t, path), b) {
			t.Fatal(n, f.Detail, c)
		}
	}
	root := t.TempDir()
	put(t, root, "history.jsonl", []byte("{\"ok\":0}\n{\"next\":"))
	f := checkedFile(ctx, root, "history.jsonl")
	c, _ := verifyCopy(ctx, root, f)
	if canPick(f) || c.Verdict != chainReview || c.Confirmed || c.JSON.Syntax != 1 {
		t.Fatal("incomplete", c)
	}
}

// A skippable Zstandard frame changes the on-disk zero count without
// changing a single decoded byte. All content below is synthetic.
func syntheticJSONZeros(t *testing.T, raw []byte) []byte {
	t.Helper()
	frame, e := encodeCheckedLog("sample.jsonl.zst", raw)
	if e != nil {
		t.Fatal(e)
	}
	for n := 0; n <= 1473; n++ {
		hdr := [8]byte{0x50, 0x2a, 0x4d, 0x18}
		binary.LittleEndian.PutUint32(hdr[4:], uint32(n))
		if n+bytes.Count(hdr[:], []byte{0})+bytes.Count(frame, []byte{0}) == 1473 {
			return append(append(hdr[:], make([]byte, n)...), frame...)
		}
	}
	t.Fatal("fixture failed")
	return nil
}
func TestJSONLine213SameCountsDifferentFindings(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	zeros := strings.Repeat("\x00", 396)
	for _, test := range []struct {
		line, verdict, word string
		missing             int
	}{
		{zeros, chainNULLine, "NUL-only lines 1", 1},
		{" {\"text\":1}" + zeros, chainPadding, "Values with exterior NULs 1", 0},
		{"{\"text\":\"ab" + zeros + "cd\"}", chainDamage, "Other NUL errors 1", 1},
	} {
		before := strings.Repeat("{\"id\":1}\n", 212)
		after := strings.Repeat("{\"id\":2}\n", 68)
		body := []byte(before + test.line + "\n" + after)
		name := roll("sample") + ".zst"
		data := syntheticJSONZeros(t, body)
		path := put(t, root, name, data)
		result, e := checkOneLocally(ctx, root, name, out, root, false)
		c := result.Chain
		if e != nil || !c.Confirmed || c.Verdict != test.verdict || !c.RoundTrip || c.RawZeros != 1473 || c.TextZeros != 396 || c.FirstLine != 213 || c.Good != 280 || c.Bad != 1 || c.JSON == nil || c.JSON.Examples[0].Line != 213 || !strings.Contains(analysisPrompt(result), test.word) {
			t.Fatal(e, c, result.Summary)
		}
		fixed, missing, _ := repairText(repairItem{Name: name, Kind: "ROLLOUT"}, data)
		expect := before + after
		if test.missing == 0 {
			expect = before + " {\"text\":1}\n" + after
		}
		if missing != test.missing || string(fixed) != expect {
			t.Fatal("wrong preservation", missing, len(fixed))
		}
		if !bytes.Equal(read(t, path), data) {
			t.Fatal("source changed")
		}
		copyPath := put(t, out, "sample.jsonl(1).zst", data)
		one, e := checkJSONFile(ctx, copyPath)
		if e != nil || one.Verdict != c.Verdict || one.JSON.jsonCounts != c.JSON.jsonCounts || !one.RoundTrip || !bytes.Equal(read(t, copyPath), data) {
			t.Fatal("single file", one, e)
		}
	}
}
func TestJSONDuplicateKeysAndPrivacy(t *testing.T) {
	ctx := context.Background()
	root, out, old := t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range []string{"settings.json", "config.jsonl", roll("private") + ".zst"} {
		data := []byte("{\"nested\":{\"secret_key\":\"do_not_share\",\"\\u0073ecret_key\":\"private_value\"}}\n")
		good := []byte("{\"ok\":true}\n")
		if compressed(name) {
			data, _ = encodeCheckedLog(name, data)
			good, _ = encodeCheckedLog(name, []byte(verifiedMsg))
		}
		path := put(t, root, name, data)
		put(t, old, name, good)
		r, e := checkOneLocally(ctx, root, name, out, root, false)
		if e != nil || r.File.Status != review || canPick(r.File) || r.Chain.Confirmed || r.Chain.JSON == nil || r.Chain.JSON.Duplicate != 1 || !strings.Contains(r.Summary, "Duplicate key") {
			t.Fatal(e, r)
		}
		if _, e = validatedUpdateBytes(ctx, root, r.File); e == nil {
			t.Fatal("duplicate accepted into healthy backup")
		}
		for _, v := range []string{"secret_key", "do_not_share", "private_value", root} {
			if strings.Contains(r.Summary+analysisPrompt(r), v) {
				t.Fatal("leaked parser content")
			}
		}
		if !bytes.Equal(read(t, path), data) {
			t.Fatal("source changed")
		}
	}
	res, e := scanDesktop(ctx, testCheck(t, root), out, old, false, nil, nil)
	if e != nil || res.Plan == nil {
		t.Fatal(e)
	}
	for _, entry := range res.Plan.Entries {
		if entry.Decision != retainGood {
			t.Fatal("duplicate could displace backup", entry.Decision)
		}
	}
	if !retainsJSONShape([]byte(`{"n":1e9999}`), []byte(`{"n":2}`)) || retainsJSONShape([]byte(`{"n":1}`), []byte(`{"n":1,"n":2}`)) {
		t.Fatal("numeric shape or duplicate")
	}
}
func TestJSONDuplicateMembersRemainAvailableForSalvage(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	raw := []byte("{\"type\":\"message\",\"text\":\"original value\",\"text\":\"second value\"}\n")
	name := roll("duplicate")
	path := put(t, root, name, raw)
	if _, _, e := chatDecode(bytes.TrimSpace(raw), &ChatHit{}); e == nil {
		t.Fatal("duplicate silently decoded as one chat message")
	}
	r, e := deepSalvage(context.Background(), root, name, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range r.Artifacts {
		if p.Kind == "ambiguous-json" {
			if !bytes.Equal(read(t, filepath.Join(r.Folder, p.Path)), raw) || !bytes.Equal(read(t, path), raw) {
				t.Fatal("values changed")
			}
			return
		}
	}
	t.Fatal("missing review copy")
}

func TestJSONStandaloneReadOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for name, body := range map[string][]byte{
		"list.json": []byte("[\n 1,\n null\n]"), "scalar.json": []byte("null"), "a.ndjson": goodRecords(), "history.jsonl (2).zst": rawZstd(goodRecords()), "download.json.zst": rawZstd([]byte("{\"ok\":true}")),
	} {
		path := put(t, root, name, body)
		c, e := checkJSONFile(ctx, path)
		if e != nil || c.Verdict != chainPass || !bytes.Equal(read(t, path), body) {
			t.Fatal(name, c, e)
		}
	}
	for name, body := range map[string][]byte{
		"encoding.json": utf16Bytes("{}", true, false), "bad.jsonl.zst": []byte("not zstd"), "short.jsonl": []byte("{\"pending\":"), "blank.json": nil,
	} {
		c, e := checkJSONFile(ctx, put(t, root, name, body))
		if e != nil || c.Verdict != chainReview || c.Confirmed {
			t.Fatal(name, c, e)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := checkJSONFile(canceled, filepath.Join(root, "list.json")); e != context.Canceled {
		t.Fatal("cancellation")
	}
	if _, e := checkJSONFile(ctx, filepath.Join(root, "no.txt")); e == nil {
		t.Fatal("extension")
	}
	if files, e := os.ReadDir(root); e != nil || len(files) != 9 {
		t.Fatal("unexpected file changes", e)
	}
}
