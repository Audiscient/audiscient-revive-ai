package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveCheckCompleteAndInterrupted(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"history.jsonl", "config.toml", "session_index.jsonl", "preferences.json", roll("abc"), filepath.Join("archived_sessions", "rollout-two.jsonl")} {
		put(t, root, rel, nil)
	}
	var events []checkNotice
	s, e := checkFilesLive(context.Background(), root, nil, func(n checkNotice) { events = append(events, n) })
	if e != nil || len(s.Findings) != 6 || len(events) != 18 {
		t.Fatal(e, len(s.Findings), len(events))
	}
	for i := 0; i < 6; i++ {
		q, b, a := events[i], events[6+2*i], events[7+2*i]
		if q.Index != i || a.Index != i || b.Index != i || q.Stage != "Queued" || b.Stage != "Checking" || a.Stage != "Checked" || q.File.Relative != a.File.Relative || q.File.Relative != b.File.Relative || a.Total != 6 || a.File.Status == "" {
			t.Fatal(q, b, a)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s, e = checkFilesLive(ctx, root, nil, func(n checkNotice) {
		if n.Stage == "Checking" {
			stop()
		}
	})
	if !errors.Is(e, context.Canceled) || s.Root != "" || len(s.Findings) > 0 {
		t.Fatal(s, e)
	}
}
func readCSV39(t *testing.T, p string) [][]string {
	t.Helper()
	d := read(t, p)
	if !bytes.HasPrefix(d, []byte{239, 187, 191}) {
		t.Fatal("No BOM")
	}
	rows, e := csv.NewReader(bytes.NewReader(d[3:])).ReadAll()
	if e != nil {
		t.Fatal(e)
	}
	return rows
}
func TestExportAllActiveArchivedPartialAndProtection(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	ctx := context.Background()
	raw := testMsg + testMirror + "unreadable\n" + testReply
	put(t, root, roll("one"), []byte(raw))
	d, e := rawFrame([]byte(strings.Replace(testMsg, "Which vocal take?", `=SUM(1,2)\n✔ \"idea\"`, 1) + testReply))
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, filepath.Join("archived_sessions", "rollout-other.jsonl.zst"), d)
	put(t, root, "settings.json", []byte("{}\x00"))
	s, e := checkFiles(ctx, root, nil)
	if e != nil {
		t.Fatal(e)
	}
	b, e := prepareBatch(ctx, s, out, nil)
	if e != nil {
		t.Fatal(e)
	}
	a := exportRequest{Mode: fullMode, Root: root, Out: out, Scan: s, Batch: b}
	r, e := exportResults(ctx, a, nil)
	if e != nil || r.Sessions != 2 || r.Messages != 4 || r.Gaps != 1 {
		t.Fatal(e, r)
	}
	rows := readCSV39(t, filepath.Join(r.Folder, "All-chats.csv"))
	found := false
	for _, row := range rows {
		if row[11] == "'=SUM(1,2)\n✔ \"idea\"" {
			found = true
		}
	}
	if !found || len(readCSV39(t, filepath.Join(r.Folder, "File-checks.csv"))) != 4 || len(readCSV39(t, filepath.Join(r.Folder, "Repairs.csv"))) != len(b.Items)+1 {
		t.Fatal(rows)
	}
	for p, digest := range r.SHA256 {
		if hash(read(t, filepath.Join(r.Folder, p))) != digest {
			t.Fatal("hash", p)
		}
	}
	if string(read(t, filepath.Join(root, roll("one")))) != raw {
		t.Fatal("touched session")
	}
	ctx2, cancel := context.WithCancel(ctx)
	_, e = exportResults(ctx2, a, func(string, int, int) { cancel() })
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	files, _ := os.ReadDir(out)
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".codex-export-") {
			t.Fatal("partial export published")
		}
	}
	a.Out = root
	if _, e = exportResults(ctx, a, nil); e == nil {
		t.Fatal("accepted source as output")
	}
}

const conversationFixture = `{"id":"thread-id","current_node":"a2","update_time":1766000001,"title":"=Music","mapping":{"n":{"message":null},"q":{"parent":"n","message":{"author":{"role":"user"},"create_time":1766000000,"content":{"parts":["one { take }"]}}},"a2":{"parent":"q","message":{"author":{"role":"assistant"},"content":{"parts":["New take\nVocal"]}}},"a1":{"parent":"q","message":{"author":{"role":"assistant"},"content":{"parts":["Old mix"]}}},"d":{"parent":"q","message":{"author":{"role":"developer"},"content":{"parts":["HIDDEN"]}}},"x":{"parent":"n","message":{"author":{"role":"user"},"metadata":{"is_visually_hidden_from_conversation":true},"content":{"parts":["HIDDEN"]}}}}}`

func TestGPTBackupPartialBranchesSearchAndMerge(t *testing.T) {
	ctx := context.Background()
	root, out, in := t.TempDir(), t.TempDir(), t.TempDir()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, raw := range map[string]string{"data/conversations-000.json": "[" + conversationFixture + ",{\"broken\":\x00},{\"bad\":", "conversations-001.json": "[" + strings.Replace(conversationFixture, `"id":`, `"is_archived":true,"id":`, 1) + "]", "../unwanted.cmd": "NO", "image.png": "NO"} {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(raw)); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	p := put(t, in, "download.zip", buf.Bytes())
	g, e := recoverChatGPT(ctx, p, out, root, nil)
	if e != nil || len(g.Chats.Rows) != 2 || g.Messages != 6 || g.Chats.Complete || g.Chats.Skipped != 2 {
		t.Fatal(e, g)
	}
	if !bytes.Equal(read(t, g.Backup), buf.Bytes()) || !bytes.Equal(read(t, p), buf.Bytes()) {
		t.Fatal("lost backup")
	}
	if _, e = os.Stat(filepath.Join(g.Chats.Root, "unwanted.cmd")); !os.IsNotExist(e) {
		t.Fatal("extraction")
	}
	h := g.Chats.Rows[0]
	text := string(read(t, filepath.Join(g.Chats.Root, h.Relative)))
	if strings.Contains(text, "HIDDEN") || !strings.Contains(text, "Other branches") || strings.Index(text, "New take") >= strings.Index(text, "Old mix") {
		t.Fatal(text)
	}
	s, e := g.search(ctx, "VoCAL", false)
	if e != nil || len(s.Rows) != 1 || s.Rows[0].Matches != 1 {
		t.Fatal(s, e)
	}
	only, e := exportResults(ctx, exportRequest{Root: filepath.Join(in, "missing-codex"), Out: out, Mode: fullMode, GPT: &g}, nil)
	if e != nil || only.Messages != 6 || only.Sessions != 2 || len(readCSV39(t, filepath.Join(only.Folder, "All-chats.csv"))) != 7 {
		t.Fatal("ChatGPT only", only, e)
	}
	put(t, root, roll("test"), []byte(testMsg))
	r, e := exportResults(ctx, exportRequest{Root: root, Out: out, Mode: allChatMode, GPT: &g}, nil)
	if e != nil || r.Sessions != 3 || r.Messages != 7 {
		t.Fatal(e, r)
	}
	rows := readCSV39(t, filepath.Join(r.Folder, "All-chats.csv"))
	if len(rows) != 8 || rows[2][1] != "'=Music" {
		t.Fatal(rows)
	}
}
func TestGPTStandaloneAndUnrecoverable(t *testing.T) {
	ctx := context.Background()
	root, out, in := t.TempDir(), t.TempDir(), t.TempDir()
	for name, data := range map[string]string{"chat.json": conversationFixture + "\x00\x00", "bad.zip": "wrong zip", "empty.json": ""} {
		p := put(t, in, name, []byte(data))
		g, e := recoverChatGPT(ctx, p, out, root, nil)
		if (name == "chat.json") != (e == nil) || string(read(t, p)) != data || string(read(t, g.Backup)) != data {
			t.Fatal(name, g, e)
		}
		if _, e = recoverChatGPT(ctx, p, root, root, nil); e == nil {
			t.Fatal("accepted live output")
		}
	}
}
