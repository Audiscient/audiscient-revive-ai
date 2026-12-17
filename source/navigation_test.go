package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestResultFilterKeepsOriginalIndices(t *testing.T) {
	s := ScanResult{Root: filepath.Join("C:", "test", ".codex"), Findings: []Finding{{Relative: "config.toml", Status: review}, {Relative: roll("broken"), Status: partial}, {Relative: roll("good"), Status: healthy}}}
	for _, tc := range []struct {
		q    string
		want int
	}{{"broken", 1}, {"RECOVERABLE", 1}, {"GOOD.JSONL", 2}, {"config.toml", 0}, {"sessions\\2026\\12\\06\\rollout-broken", 1}} {
		got := matchingFindings(s, tc.q)
		if len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%q: %v", tc.q, got)
		}
	}
	if got := matchingFindings(s, ""); len(got) != 3 {
		t.Fatal(got)
	}
	if got := matchingFindings(s, "not-a-match"); len(got) != 0 {
		t.Fatal(got)
	}
}
func TestViewerShowsControlsWithoutChangingOriginal(t *testing.T) {
	root := t.TempDir()
	rel := roll("preview")
	b := append([]byte("{\"value\":null,\"escaped\":\"\\u0000\"}\r\n"), []byte{0, 0xff, '\n'}...)
	p := put(t, root, rel, b)
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	v, e := loadTextView(s, find(t, s, rel))
	if e != nil {
		t.Fatal(e)
	}
	got := v.page(0)
	for _, want := range []string{`"value":null`, `\u0000`, `\x00\xFF`, "\r\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.ContainsRune(got, 0) || !bytes.Equal(read(t, p), b) {
		t.Fatal("unexpected NUL or changed file")
	}
}
func TestViewerHonorsScopeAndSignature(t *testing.T) {
	root := t.TempDir()
	rel := roll("binary")
	put(t, root, rel, []byte("%PDF-1.7\x00"))
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := loadTextView(s, find(t, s, rel)); e == nil {
		t.Fatal("binary viewer allowed")
	}
	put(t, root, "upload.wav", []byte("RIFF\x00"))
	if _, e := loadTextView(s, Finding{Relative: "upload.wav", CanBackup: true, SHA256: "fake"}); e == nil {
		t.Fatal("nonallowlisted viewer allowed")
	}
	rel = roll("changed")
	put(t, root, rel, goodRecords())
	s, e = scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, rel, []byte("%PDF-1.7\x00"))
	if _, e := loadTextView(s, find(t, s, rel)); e == nil {
		t.Fatal("new binary contents allowed")
	}
}
func TestViewerPagesPreserveUnicodeAndData(t *testing.T) {
	b := []byte(strings.Repeat("abcdefghij😀é\r\n", 5000))
	starts := pageStarts(b, 33)
	var rebuilt []byte
	for i, start := range starts {
		end := len(b)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if !utf8.Valid(b[start:end]) {
			t.Fatal("split valid rune")
		}
		if end < len(b) && b[end-1] == '\r' && b[end] == '\n' {
			t.Fatal("split CRLF")
		}
		rebuilt = append(rebuilt, b[start:end]...)
	}
	if !bytes.Equal(rebuilt, b) {
		t.Fatal("missing data")
	}
}
func TestViewerDecodesUTF16AndFlagsStale(t *testing.T) {
	root := t.TempDir()
	rel := roll("utf16")
	put(t, root, rel, utf16Bytes("{\"value\":null}\r\n", true, false))
	s, e := scan(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, s, rel)
	v, e := loadTextView(s, f)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(v.page(0), `\x00`) || !strings.Contains(v.page(0), `"value":null`) {
		t.Fatal(v.page(0))
	}
	put(t, root, rel, goodRecords())
	v, e = loadTextView(s, f)
	if e != nil || !strings.Contains(v.Notice, "CHANGED SINCE SCAN") {
		t.Fatalf("%v %v", v, e)
	}
}
