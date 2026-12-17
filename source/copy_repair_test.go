package main

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

//go:embed testdata/state.sqlite
var testDatabase []byte

func TestCopyCompressedOffline(t *testing.T) {
	base := t.TempDir()
	live := filepath.Join(base, "no-profile")
	out := t.TempDir()
	rel := roll("sample") + ".zst"
	var plain, want bytes.Buffer
	for n := 1; n <= 281; n++ {
		if n == 213 {
			plain.Write(make([]byte, 396))
			plain.WriteString("\r\n")
			continue
		}
		line := fmt.Sprintf("{\"timestamp\":\"2026-12-16T16:10:00Z\",\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\",\"index\":%d}}  \r\n", n)
		if n == 1 {
			line = verifiedMeta
		}
		plain.WriteString(line)
		want.WriteString(line)
	}
	frame, e := encodeCheckedLog(rel, plain.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	for _, dir := range []string{"Safety", "Originals", "Current", "manual-backup"} {
		root := filepath.Join(base, dir)
		put(t, root, rel, frame)
		f := filepath.Join(root, rel)
		item, e := pickedCopy(f, hash(frame))
		if e != nil || item.Relative != rel {
			t.Fatal(item, e)
		}
		saved := root
		protectedCopy.Store(&saved)
		c, e := repairCopies(context.Background(), live, out, []copyInput{item}, nil)
		protectedCopy.Store(nil)
		if e != nil || c.count() != 1 {
			t.Fatal(e, c)
		}
		r := c.Files[0]
		if r.Omitted != 1 || r.Kept != 280 || !strings.Contains(r.Note, "213") {
			t.Fatal(r)
		}
		if !bytes.Equal(read(t, f), frame) || !bytes.Equal(read(t, filepath.Join(c.Folder, "Originals", rel)), frame) {
			t.Fatal("source changed")
		}
		data, e := decodedLive(rel, read(t, c.ready(r)))
		if e != nil || !bytes.Equal(data, want.Bytes()) || hash(data) != r.DecodedSHA256 {
			t.Fatal("decoded mismatch", e)
		}
		if _, e = os.Stat(live); !os.IsNotExist(e) {
			t.Fatal("accessed missing profile")
		}
	}
}
func TestCopyRepairMixedInputs(t *testing.T) {
	root, out, live := t.TempDir(), t.TempDir(), t.TempDir()
	inputs := []copyInput{}
	for _, x := range []struct{ name, bytes string }{
		{"settings.json", "{\"n\":123}\x00\x00"},
		{"config.toml.disabled", "model = \"demo\"\n\x00\x00"},
		{"valid.json", "{\"n\":1}"},
		{"ambiguous.json", "{\"n\":1,\"n\":2}\x00"},
		{"internal.json", "{\"a\":\"t\x00t\"}"},
		{"empty.json", ""},
		{"state_5.sqlite", string(testDatabase)},
		{"bad.jsonl.zst", "unreadable"},
		{"zero.jsonl", "\x00\x00"},
	} {
		put(t, root, x.name, []byte(x.bytes))
		inputs = append(inputs, copyInput{root, x.name, hash([]byte(x.bytes))})
	}
	c, e := repairCopies(context.Background(), live, out, inputs, nil)
	if e != nil || c.count() != 2 || len(c.Files) != len(inputs) {
		t.Fatal(c, e)
	}
	if !strings.HasSuffix(c.ready(c.Files[1]), "config.toml") || runtime.GOOS == "windows" && c.Files[6].State != "Passed" {
		t.Fatal(c.Files)
	}
	for i, r := range c.Files {
		if hash(read(t, r.Input.path())) != inputs[i].Expected {
			t.Fatal("source changed")
		}
		if i > 1 {
			if _, e = os.Stat(c.ready(r)); !os.IsNotExist(e) {
				t.Fatal("unexpected candidate", r)
			}
		}
	}
	a, e := os.ReadDir(live)
	if e != nil || len(a) != 0 {
		t.Fatal(a, e)
	}
}
func TestCopyGuards(t *testing.T) {
	root, out, live := t.TempDir(), t.TempDir(), t.TempDir()
	src := copyInput{root, "settings.json", "stale"}
	put(t, root, src.Relative, []byte("{}\x00"))
	if c, e := repairCopies(context.Background(), live, out, []copyInput{src}, nil); e != nil || c.count() != 0 || c.Files[0].State != "Skipped" {
		t.Fatal(e, c)
	}
	for _, dest := range []string{root, live} {
		if _, e := repairCopies(context.Background(), live, dest, []copyInput{src}, nil); e == nil {
			t.Fatal("overlap", dest)
		}
	}
	for _, rel := range []string{"auth.json", "token.jsonl.zst", "../fake.json", "file.exe", "unrelated.txt"} {
		if _, e := repairCopies(context.Background(), live, out, []copyInput{{root, rel, ""}}, nil); e == nil {
			t.Fatal("unsafe path", rel)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := repairCopies(ctx, live, out, []copyInput{src}, nil); e != context.Canceled {
		t.Fatal("cancellation", e)
	}
}
func TestCopyNumberedAndPadded(t *testing.T) {
	d := t.TempDir()
	b, e := encodeCheckedLog("log.jsonl.zst", []byte("\x00{\"one\":1}\x00\r\n{\"two\":2}\n"))
	if e != nil {
		t.Fatal(e)
	}
	name := "rollout-session.jsonl(1).zst"
	put(t, d, name, b)
	c, e := repairCopies(context.Background(), "", t.TempDir(), []copyInput{{d, name, ""}}, nil)
	if e != nil || c.count() != 1 || c.Files[0].Omitted != 0 || c.Files[0].Kept != 2 {
		t.Fatal(e, c)
	}
	a, e := decodedLive("log.jsonl.zst", read(t, c.ready(c.Files[0])))
	if e != nil || string(a) != "{\"one\":1}\r\n{\"two\":2}\n" {
		t.Fatal(e, string(a))
	}
}
