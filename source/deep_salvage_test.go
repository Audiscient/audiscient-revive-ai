package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeepSalvageBOMlessUTF32NeverDeletesEncodingZeros(t *testing.T) {
	for _, big := range []bool{false, true} {
		for _, compressedInput := range []bool{false, true} {
			root, out := t.TempDir(), t.TempDir()
			rel := roll("utf32-no-bom")
			var raw []byte
			for _, r := range "{\"text\":\"wide characters\"}\n" {
				var b [4]byte
				if big {
					binary.BigEndian.PutUint32(b[:], uint32(r))
				} else {
					binary.LittleEndian.PutUint32(b[:], uint32(r))
				}
				raw = append(raw, b[:]...)
			}
			if compressedInput {
				rel += ".zst"
				var e error
				raw, e = rawFrame(raw)
				if e != nil {
					t.Fatal(e)
				}
			}
			put(t, root, rel, raw)
			r, e := deepSalvage(context.Background(), root, rel, out, nil)
			if e != nil {
				t.Fatal(e)
			}
			if r.Complete || len(r.Artifacts) != 1 || r.Artifacts[0].Kind != "original" {
				t.Fatalf("Wide encoding treated as removable zeros: %+v", r)
			}
		}
	}
}

func deepTestArtifacts(r SalvageResult, kind string) []SalvageArtifact {
	var out []SalvageArtifact
	for _, a := range r.Artifacts {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

func deepTestRead(t *testing.T, r SalvageResult, a SalvageArtifact) []byte {
	t.Helper()
	p, e := salvageArtifactPath(r.Folder, a.Path)
	if e != nil {
		t.Fatal(e)
	}
	return read(t, p)
}

func deepTestJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return append(b, '\n')
}

func TestDeepSalvageZeroFilledRecordAndDedup(t *testing.T) {
	s, f, out, original, _, intact := guidedFixture(t)
	r, e := deepSalvage(context.Background(), s.Root, f.Relative, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !r.Complete || r.SourceSHA256 != hash(original) {
		t.Fatalf("unexpected report: %+v", r)
	}
	got := deepTestArtifacts(r, "intact-records")
	if len(got) != 1 || !bytes.Equal(deepTestRead(t, r, got[0]), intact) {
		t.Fatal("did not recover exactly the 280 intact records")
	}
	originals := deepTestArtifacts(r, "original")
	if len(originals) != 1 || !bytes.Equal(deepTestRead(t, r, originals[0]), original) {
		t.Fatal("exact original not preserved")
	}
	rejected := deepTestArtifacts(r, "rejected-record")
	if len(rejected) != 1 || rejected[0].Line != 213 || rejected[0].Bytes != 397 {
		t.Fatalf("incorrect damaged line provenance: %+v", rejected)
	}
	if !bytes.Equal(deepTestRead(t, r, rejected[0]), append(make([]byte, 396), '\n')) {
		t.Fatal("rejected original bytes changed")
	}
	if len(deepTestArtifacts(r, "nul-candidate")) != 0 || len(deepTestArtifacts(r, "fragment")) != 0 {
		t.Fatal("invented text or a repair candidate for an all-zero record")
	}
	if !bytes.Equal(read(t, filepath.Join(s.Root, f.Relative)), original) {
		t.Fatal("source changed")
	}
	r2, e := deepSalvage(context.Background(), s.Root, f.Relative, out, nil)
	if e != nil || r2.Folder != r.Folder {
		t.Fatalf("identical inputs did not reuse the export: %s %s %v", r.Folder, r2.Folder, e)
	}
	if e = os.WriteFile(filepath.Join(r.Folder, filepath.FromSlash(got[0].Path)), []byte("tampered"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = deepSalvage(context.Background(), s.Root, f.Relative, out, nil); e == nil {
		t.Fatal("tampered preserved export was silently overwritten")
	}
}

func TestDeepSalvageNULTrialNeverJoinsTrustedRecords(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("nul-trial")
	good := []byte("{\"id\":1,\"text\":\"before\"}\r\n")
	bad := []byte("{\"id\":2,\"value\":12\x0034,\"text\":\"keep this\"}\n")
	last := []byte("{\"id\":3,\"text\":\"after\"}\n")
	raw := append(append(append([]byte{}, good...), bad...), last...)
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	intact := deepTestArtifacts(r, "intact-records")
	if len(intact) != 1 || !bytes.Equal(deepTestRead(t, r, intact[0]), append(append([]byte{}, good...), last...)) {
		t.Fatal("a trial reconstruction leaked into intact records, or line endings changed")
	}
	trials := deepTestArtifacts(r, "nul-candidate")
	if len(trials) != 1 || trials[0].Line != 2 || !strings.Contains(trials[0].Confidence, "Untrusted") {
		t.Fatalf("trial not identified: %+v", trials)
	}
	if !bytes.Contains(deepTestRead(t, r, trials[0]), []byte("\"value\":1234")) || !strings.Contains(trials[0].Note, "not proof") {
		t.Fatal("syntactic validity was represented as proven restoration")
	}
	fragments := deepTestArtifacts(r, "fragment")
	if len(fragments) != 2 {
		t.Fatalf("readable spans should remain separated across NUL: %+v", fragments)
	}
	if fragments[0].Offset != int64(len(good)) || fragments[1].Offset != int64(len(good)+bytes.IndexByte(bad, 0)+1) {
		t.Fatal("fragment offsets do not point to the original decoded bytes")
	}
	for _, a := range fragments {
		part := deepTestRead(t, r, a)
		if !bytes.Equal(part, raw[a.Offset:a.Offset+int64(len(part))]) {
			t.Fatal("fragment bytes were changed or joined")
		}
	}
	if !bytes.Equal(read(t, filepath.Join(root, rel)), raw) {
		t.Fatal("source was rewritten")
	}
}

func TestDeepSalvageLegalUnicodeAndEscapesRemainExact(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("unicode")
	// Raw U+2028/U+2029 inside a JSON string are legal. An escaped zero is not
	// a raw zero byte and must not create a removal candidate.
	raw := []byte("{\"text\":\"one\u2028two\u2029three\",\"zero\":\"\\u0000\",\"literal\":null}\n")
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	a := deepTestArtifacts(r, "intact-records")
	if len(a) != 1 || !bytes.Equal(deepTestRead(t, r, a[0]), raw) {
		t.Fatal("legal JSON bytes were altered")
	}
	if len(deepTestArtifacts(r, "nul-candidate")) != 0 || len(deepTestArtifacts(r, "rejected-record")) != 0 {
		t.Fatal("legal JSON triggered corruption handling")
	}
}

func TestDeepSalvageUTF16NeverDeletesEncodingZeros(t *testing.T) {
	for _, compressedInput := range []bool{false, true} {
		for _, bom := range []bool{false, true} {
			for _, be := range []bool{false, true} {
				t.Run(fmt.Sprintf("compressed=%v-bom=%v-be=%v", compressedInput, bom, be), func(t *testing.T) {
					root, out := t.TempDir(), t.TempDir()
					rel := roll("utf16")
					raw := utf16Bytes("{\"text\":\"a normal UTF16 message\"}\n", bom, be)
					if compressedInput {
						rel += ".zst"
						var e error
						raw, e = rawFrame(raw)
						if e != nil {
							t.Fatal(e)
						}
					}
					put(t, root, rel, raw)
					r, e := deepSalvage(context.Background(), root, rel, out, nil)
					if e != nil {
						t.Fatal(e)
					}
					if r.Complete || len(r.Artifacts) != 1 || r.Artifacts[0].Kind != "original" ||
						len(deepTestArtifacts(r, "nul-candidate")) != 0 {
						t.Fatalf("encoding zeros were treated as damaged text: %+v", r)
					}
					if !bytes.Equal(deepTestRead(t, r, r.Artifacts[0]), raw) {
						t.Fatal("encoding original not preserved")
					}
				})
			}
		}
	}
}

func TestDeepSalvageTruncatedTailAndInvalidUTF8(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("truncated-tail")
	good := []byte("{\"text\":\"still readable\"}\n")
	raw := append(append([]byte{}, good...), []byte("{\"text\":\"left\xffright\x00end")...)
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(deepTestArtifacts(r, "intact-records")) != 1 || len(deepTestArtifacts(r, "rejected-record")) != 1 {
		t.Fatal("permanently truncated record blocked useful export")
	}
	if len(deepTestArtifacts(r, "fragment")) != 3 {
		t.Fatal("invalid UTF-8 and raw NUL must separate readable spans")
	}
	if len(deepTestArtifacts(r, "nul-candidate")) != 0 {
		t.Fatal("NUL removal attempted on an invalid UTF-8 record")
	}
}

func TestDeepSalvageCodeAndPatchExtractionWithProvenance(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("code")
	fence := strings.Repeat(string(rune(96)), 3)
	text := "Example:\n" + fence + "python\nprint('survives')\n" + fence + "\n"
	patch := "*** Begin Patch\n*** Add File: ../../outside.html\n+<script>neverExecute()</script>\n+kept\n*** Update File: existing.py\n@@\n-old\n+new\n*** End Patch\n"
	nested, e := json.Marshal(map[string]string{"command": "apply_patch <<'PATCH'\n" + patch + "PATCH\n"})
	if e != nil {
		t.Fatal(e)
	}
	data := append(deepTestJSON(t, map[string]any{"payload": map[string]string{"text": text}}),
		deepTestJSON(t, map[string]any{"payload": map[string]string{"arguments": string(nested)}})...)
	put(t, root, rel, data)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	code := deepTestArtifacts(r, "code")
	if len(code) != 1 || string(deepTestRead(t, r, code[0])) != "print('survives')\n" ||
		!strings.Contains(code[0].Note, "$[\"payload\"][\"text\"]") || code[0].Line != 1 {
		t.Fatalf("fence extraction missing provenance: %+v", code)
	}
	files := deepTestArtifacts(r, "file-content")
	if len(files) != 1 || string(deepTestRead(t, r, files[0])) != "<script>neverExecute()</script>\nkept\n" ||
		files[0].OriginalPath != "../../outside.html" || !strings.Contains(files[0].Note, "may never have been applied") ||
		!strings.Contains(files[0].Note, "decoded-json") {
		t.Fatalf("Add File body not isolated or labelled: %+v", files)
	}
	if len(deepTestArtifacts(r, "patch")) != 1 {
		t.Fatal("complete update patch text was not preserved separately")
	}
	if _, e := os.Stat(filepath.Join(root, "outside.html")); !os.IsNotExist(e) {
		t.Fatal("embedded patch path was used as a destination")
	}
	for _, a := range append(code, files...) {
		if !strings.HasSuffix(a.Path, ".txt") || strings.Contains(a.Path, "..") {
			t.Fatalf("unsafe executable output name: %s", a.Path)
		}
	}
	report := read(t, r.ReportPath)
	if bytes.Contains(report, []byte("<script>neverExecute()")) || !bytes.Contains(report, []byte("&lt;script&gt;neverExecute()")) {
		t.Fatal("code content was not safely escaped in the report")
	}
	if !bytes.Equal(read(t, filepath.Join(root, rel)), data) {
		t.Fatal("source changed while extracting project material")
	}
}

func TestDeepSalvageCandidateCodeStaysUntrusted(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("candidate-code")
	fence := strings.Repeat(string(rune(96)), 3)
	raw := deepTestJSON(t, map[string]string{"text": fence + "js\nconst value = TOKEN;\n" + fence + "\n"})
	raw = bytes.Replace(raw, []byte("TOKEN"), []byte("12\x0034"), 1)
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(deepTestArtifacts(r, "intact-records")) != 0 || len(deepTestArtifacts(r, "code")) != 0 {
		t.Fatal("candidate-derived data was described as intact")
	}
	a := deepTestArtifacts(r, "code-candidate")
	if len(a) != 1 || !strings.Contains(a[0].Confidence, "Untrusted") || !bytes.Contains(deepTestRead(t, r, a[0]), []byte("1234")) {
		t.Fatal("candidate extraction was not isolated and labelled")
	}
}

func TestDeepSalvagePartialZstandardContainer(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("broken-container") + ".zst"
	var b bytes.Buffer
	for i := 0; i < 6000; i++ {
		fmt.Fprintf(&b, "{\"id\":%d,\"text\":\"a useful line recorded before damage\"}\n", i)
	}
	encoded, e := rawFrame(b.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	// Leave the first raw block intact and truncate a later block.
	encoded = encoded[:200000]
	put(t, root, rel, encoded)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	intact := deepTestArtifacts(r, "intact-records")
	if r.Complete || len(intact) != 1 || !strings.Contains(intact[0].Confidence, "unverified partial decode") {
		t.Fatalf("failed container did not yield explicitly partial review material: %+v", r)
	}
	payload := deepTestRead(t, r, intact[0])
	if len(payload) == 0 || len(payload) >= b.Len() || !bytes.HasPrefix(b.Bytes(), payload) {
		t.Fatal("decoded intact prefix did not match the earlier recorded bytes")
	}
	if !bytes.Equal(deepTestRead(t, r, deepTestArtifacts(r, "original")[0]), encoded) {
		t.Fatal("broken compressed original was not preserved exactly")
	}
}

func TestDeepSalvageMismatchAndScope(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	raw := []byte("{\"text\":\"plain JSON under a compressed filename\"}\n")
	rel := roll("mismatch") + ".zst"
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil || r.Complete || len(r.Artifacts) != 1 || r.Artifacts[0].Kind != "original" {
		t.Fatalf("extension mismatch was guessed: %+v %v", r, e)
	}
	put(t, root, "config.toml", []byte("x = 1\n"))
	put(t, root, filepath.Join("uploads", "rollout-private.jsonl"), raw)
	for _, path := range []string{"config.toml", filepath.Join("uploads", "rollout-private.jsonl"), "../outside.jsonl"} {
		if _, e = deepSalvage(context.Background(), root, path, out, nil); e == nil {
			t.Fatalf("unsupported source scope accepted: %s", path)
		}
	}
	media := roll("media")
	put(t, root, media, append([]byte("%PDF-1.7"), make([]byte, 40)...))
	if _, e = deepSalvage(context.Background(), root, media, out, nil); e == nil {
		t.Fatal("known media was read as session data")
	}
	if _, e = deepSalvage(context.Background(), root, rel, root, nil); e == nil {
		t.Fatal("export inside source tree accepted")
	}
}

func TestDeepSalvageCancellationKeepsSourceAndNoCommittedExport(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("cancel")
	raw := bytes.Repeat([]byte("{\"text\":\"example\"}\n"), 1000)
	put(t, root, rel, raw)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, e := deepSalvage(ctx, root, rel, out, func(label string, _, _ int) {
		if strings.HasPrefix(label, "Reading decoded record") {
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("cancellation not propagated: %v", e)
	}
	if !bytes.Equal(read(t, filepath.Join(root, rel)), raw) {
		t.Fatal("cancel modified source")
	}
	e = filepath.WalkDir(out, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(de.Name(), ".preparing-") || de.Name() == "manifest.json" {
			t.Fatalf("cancel left a committed/unfinished export: %s", p)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestDeepSalvageBOMDamageOffsetsAndIncompleteFences(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("bom-damage")
	raw := append([]byte{0xef, 0xbb, 0xbf}, []byte("{\"value\":12\x0034}\n")...)
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	a := deepTestArtifacts(r, "rejected-record")
	if len(a) != 1 || a[0].Offset != 0 || !bytes.Equal(deepTestRead(t, r, a[0]), raw) {
		t.Fatal("BOM-bearing rejected original or offset was changed")
	}
	fence := strings.Repeat(string(rune(96)), 3)
	if got := deepTextBlocks(strings.Repeat(fence+"python\nunfinished\n", 10000)); len(got) != 0 {
		t.Fatal("unfinished fences were treated as complete blocks")
	}
	incompletePatch := "*** Begin Patch\n*** Add File: missing.py\n+do_not_apply()\n"
	if got := deepTextBlocks(incompletePatch); len(got) != 0 {
		t.Fatal("unfinished patch was treated as a complete file")
	}
}

func TestDeepSalvageLargeFieldNamesCannotAmplifyMetadata(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("large-metadata")
	fence := strings.Repeat(string(rune(96)), 3)
	values := make([]string, 50)
	for i := range values {
		values[i] = fence + "js\nkept();\n" + fence + "\n"
	}
	raw := deepTestJSON(t, map[string]any{strings.Repeat("large-key-", 10000): values})
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(deepTestArtifacts(r, "code")) != 0 {
		t.Fatal("oversized JSON field path should stop bounded field traversal, retaining the raw record")
	}
	intact := deepTestArtifacts(r, "intact-records")
	if len(intact) != 1 || !bytes.Equal(deepTestRead(t, r, intact[0]), raw) {
		t.Fatal("metadata budget lost the intact original record")
	}
	if b := read(t, r.ReportPath); len(b) > 128*1024 {
		t.Fatalf("large field name amplified report metadata: %d bytes", len(b))
	}
}

func TestDeepSalvageLongFenceAndPatchLabelsAreBounded(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("large-label")
	fence := strings.Repeat(string(rune(96)), 3)
	label := strings.Repeat("label", 20000)
	target := strings.Repeat("long-path", 12000) + ".py"
	text := fence + label + "\nx = 1\n" + fence + "\n*** Begin Patch\n*** Add File: " + target + "\n+x = 2\n*** End Patch\n"
	raw := deepTestJSON(t, map[string]string{"text": text})
	put(t, root, rel, raw)
	r, e := deepSalvage(context.Background(), root, rel, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete {
		t.Fatal("truncated display metadata was not disclosed")
	}
	code, files := deepTestArtifacts(r, "code"), deepTestArtifacts(r, "file-content")
	if len(code) != 1 || len(files) != 1 || string(deepTestRead(t, r, code[0])) != "x = 1\n" ||
		string(deepTestRead(t, r, files[0])) != "x = 2\n" {
		t.Fatal("metadata limits must not alter the extracted bodies")
	}
	if len(code[0].Note) > 4096 || len(files[0].OriginalPath) > 1024 ||
		!strings.Contains(code[0].Note, hash([]byte(label))) || !strings.Contains(files[0].OriginalPath, hash([]byte(target))) {
		t.Fatal("long metadata was not bounded with its complete-value fingerprint")
	}
}

func TestDeepSalvageBudgetStopDoesNotClaimContainerValidation(t *testing.T) {
	for _, z := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", z), func(t *testing.T) {
			root, out := t.TempDir(), t.TempDir()
			rel := roll("bounded-stream")
			fence := strings.Repeat(string(rune(96)), 3)
			first := deepTestJSON(t, map[string]string{"text": fence + "js\nfirst();\n" + fence + "\n"})
			raw := append(append([]byte{}, first...), []byte("{\"more\":\"records\"}\n{\"last\":\"record\"}\n")...)
			if z {
				rel += ".zst"
				var e error
				raw, e = rawFrame(raw)
				if e != nil {
					t.Fatal(e)
				}
			}
			put(t, root, rel, raw)
			r, e := deepSalvageWithDecodedBudget(context.Background(), root, rel, out, nil, int64(len(first)))
			if e != nil {
				t.Fatal(e)
			}
			intact, code := deepTestArtifacts(r, "intact-records"), deepTestArtifacts(r, "code")
			if r.Complete || len(intact) != 1 || len(code) != 1 {
				t.Fatalf("incorrect bounded export: %+v", r)
			}
			if !strings.Contains(intact[0].Confidence, "partial stream read") ||
				!strings.Contains(code[0].Confidence, "container/stream not verified") {
				t.Fatal("budget stop overclaimed stream/container validation")
			}
			if !bytes.Equal(deepTestRead(t, r, intact[0]), first) {
				t.Fatal("bounded pass failed to retain earlier intact record")
			}
		})
	}
}
