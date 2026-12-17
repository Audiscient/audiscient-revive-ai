package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSampleCompressed396(t *testing.T) {
	ctx := context.Background()
	const hidden = "UNSHARED_chat-content-0193"
	name := roll("sample-private") + ".zst"
	root, out := t.TempDir(), t.TempDir()
	line := `{"message":"` + hidden + `"}` + "\n"
	raw := []byte(strings.Repeat(line, 212) + strings.Repeat("\x00", 396) + "\n" + strings.Repeat(line, 68))
	data, e := encodeCheckedLog(name, raw)
	if e != nil {
		t.Fatal(e)
	}
	path := put(t, root, name, data)
	r, e := checkOneLocally(ctx, root, name, out, root, false)
	if e != nil || !r.Chain.RoundTrip || r.Chain.Good != 280 || r.Chain.FirstLine != 213 || r.Chain.TextZeros != 396 {
		t.Fatal(e, r.Chain)
	}
	if r.sample.line != 213 || r.sample.column != 1 || r.sample.run != 396 || !r.sample.zerosOnly || r.sample.lineSize != 396 {
		t.Fatal("wrong sample", r.sample)
	}
	d := prepareDraft(r, true)
	for _, s := range []string{"Check-damage-line-213.txt", "[00 x 396]", "line 213", "byte column 1", "Objects 280.", "NUL-only lines 1.", "Verified recompression true"} {
		if !strings.Contains(d.preview(), s) {
			t.Fatal("missing", s, d.preview())
		}
	}
	for _, s := range []string{root, out, hidden, r.File.SHA256, name, "\x00", "https://", "file://"} {
		if strings.Contains(d.preview(), s) {
			t.Fatal("unexpected content")
		}
	}
	if count := prepareDraft(r, false); count.filename != "" || strings.Contains(count.text, "[00 x") {
		t.Fatal("counts-only action included a sample")
	}
	if list, _ := os.ReadDir(out); len(list) != 0 {
		t.Fatal("file created before approval")
	}
	saved, e := d.save(out, root, root)
	if e != nil || !within(saved, out) || !d.matches(saved) || string(read(t, saved)) != d.text || !strings.Contains(d.preview(), d.text) {
		t.Fatal(e, "preview mismatch")
	}
	if again, e := d.save(out, root, root); e != nil || again != saved {
		t.Fatal("failed reuse", e)
	}
	if _, e := d.save(root, root, root); e == nil {
		t.Fatal("wrote inside source")
	}
	if e = os.WriteFile(saved, []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := d.save(out, root, root); e == nil || d.matches(saved) || string(read(t, saved)) != "changed" {
		t.Fatal("saved sample collision or change ignored")
	}
	if !bytes.Equal(read(t, path), data) {
		t.Fatal("changed original")
	}
}

func TestSampleOnlyMaskAndBoundedOffsets(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	cases := []struct {
		name, body string
		run        int
	}{
		{"settings.json", "{\"secret\":\"MY_PRIVATE\x00MESSAGE\"}", 1},
		{"history.jsonl", "{\"key\":\"MY_PRIVATE\"}\x00\x00\n{}\n", 2},
		{"config.toml", "key = \"MY_PRIVATE\"\n\x00\x00\x00", 3},
		{"file.json", "{\"private\":\"MY_PRIVATE\",\"x\": }\n", 0},
		{"all.json", strings.Repeat("\x00", 4096), 4096},
	}
	for _, tc := range cases {
		put(t, root, tc.name, []byte(tc.body))
		r, err := checkOneLocally(context.Background(), root, tc.name, out, root, false)
		d := prepareDraft(r, true)
		if err != nil || r.sample.run != tc.run || d.filename == "" || len(d.text) > 1800 || strings.Contains(d.text, "MY_PRIVATE") || strings.Contains(d.text, tc.name) || strings.ContainsRune(d.text, 0) {
			t.Fatal(tc.name, err, r.Chain.Verdict, d.text)
		}
	}
	if strings.ContainsAny(syntaxSample([]byte("MY_PRIVATE\u202ehttps://place.exe\n")), "MYP/\n\u202e") {
		t.Fatal("unsafe alphabet")
	}
}

func TestSampleUncertainAndBinary(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	for name, data := range map[string][]byte{"state_5.sqlite": testDatabase, "settings.json": {}, "history.jsonl": []byte("{\"escaped\":\"\\u0000\"}\n"), roll("incomplete") + ".zst": {0x28, 0xb5, 0x2f, 0xfd, 1}} {
		put(t, root, name, data)
		r, e := checkOneLocally(context.Background(), root, name, out, root, false)
		if e != nil {
			t.Fatal(e)
		}
		d := prepareDraft(r, true)
		if d.filename != "" || !strings.Contains(d.text, "diagnostic counts only") {
			t.Fatal(name, "unexpected attachment", d)
		}
		if dest, err := d.save(out, root, root); err != nil || dest != "" {
			t.Fatal("counts should not write files")
		}
	}
	if dirs, _ := filepath.Glob(filepath.Join(out, "*")); len(dirs) > 0 {
		t.Fatal("files were saved")
	}
}

func TestSampleNumberedDownload(t *testing.T) {
	ctx := context.Background()
	live := t.TempDir()
	plain := []byte("{}\n" + strings.Repeat("\x00", 396) + "\n{}\n")
	packed, e := encodeCheckedLog(roll("outside")+".zst", plain)
	if e != nil {
		t.Fatal(e)
	}
	file := put(t, live, "sensitive-name.jsonl(1).zst", packed)
	r, e := checkDownloadReview(ctx, file)
	d := prepareDraft(r, true)
	if e != nil || r.File.Kind != "JSONL" || r.File.Relative != "" || !r.Chain.RoundTrip || r.sample.run != 396 || r.sample.line != 2 || d.filename == "" || strings.Contains(d.text, "sensitive-name") || !bytes.Equal(read(t, file), packed) {
		t.Fatal("download", e, d)
	}
	files, _ := os.ReadDir(live)
	if len(files) != 1 {
		t.Fatal("unapproved output")
	}
}
