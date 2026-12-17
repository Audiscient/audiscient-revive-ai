package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const testMsg = `{"type":"event_msg","timestamp":"2026-12-02T02:01:20Z","payload":{"type":"user_message","message":"Which vocal take?"}}` + "\n"
const testMirror = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Which vocal take?"}]}}` + "\n"
const testReply = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Use take 3."},{"type":"text","text":"Leave the original."}]}}` + "\n"

func TestChatSearchActiveArchiveIndexAndNoWrites(t *testing.T) {
	root := t.TempDir()
	rel := roll("plain")
	data := []byte(`{"type":"session_meta","payload":{"id":"mock-id","cwd":"D:\\Projects\\Demo"}}` + "\n" + testMsg + testMirror + testReply)
	source := put(t, root, rel, data)
	put(t, root, "session_index.jsonl", []byte(`{"id":"mock-id","thread_name":"Unusual title"}`+"\n"+`{"id":"mock-id","thread_name":"Final mix notes"}`))
	put(t, root, filepath.Join("uploads", "rollout-hidden.jsonl"), data)
	put(t, root, "history.jsonl", data)
	zip, e := rawFrame([]byte(testMsg + testReply))
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, filepath.Join("archived_sessions", "rollout-other.jsonl.zst"), zip)
	ctx := context.Background()
	for _, q := range []string{"FINAL mix", "mock-id", "pROjects", "plain", "vocal", "LEAVE THE", ""} {
		s, e := findChats(ctx, root, q, false, nil)
		if e != nil || len(s.Rows) != 1 || s.Scanned != 1 || !s.Complete {
			t.Fatal(q, s, e)
		}
		h := s.Rows[0]
		if h.Messages != 2 || h.Mirrors != 1 || h.Title != "Final mix notes" || h.SHA256 != hash(data) || h.Source != "Active" {
			t.Fatal(h)
		}
		if q == "LEAVE THE" && (h.Matches != 1 || !strings.Contains(h.Snippet, "assistant")) {
			t.Fatal(h)
		}
	}
	got, e := findChats(ctx, root, "vocal", true, nil)
	if e != nil || !got.Complete || len(got.Rows) != 2 {
		t.Fatal(e, got)
	}
	found := false
	for _, h := range got.Rows {
		if h.Source == "Archive" && h.SHA256 == hash(zip) && h.Messages == 2 {
			found = true
		}
	}
	if !found {
		t.Fatal("compressed backup unavailable")
	}
	if !bytes.Equal(read(t, source), data) {
		t.Fatal("source modified")
	}
	items, e := os.ReadDir(root)
	if e != nil || len(items) != 5 {
		t.Fatal("unexpected write", items, e)
	}
}
func TestChatFiltersMachineOnlyFieldsAndMirrors(t *testing.T) {
	root := t.TempDir()
	rel := roll("filtered")
	machine := []string{
		`{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"hide-me"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"system","content":"hide-me"}}`,
		`{"type":"event_msg","payload":{"type":"agent_reasoning","message":"hide-me"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","output":"hide-me"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"<environment_context>hide-me</environment_context>"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"# AGENTS.md instructions\r\n<INSTRUCTIONS>hide-me</INSTRUCTIONS>"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_image","text":"hide-me"}]}}`,
	}
	put(t, root, rel, []byte(strings.Join(machine, "\n")+"\n"+testMsg+testMirror+testMsg+testMsg+testReply))
	r, e := readLocalChat(context.Background(), root, rel, "hide-me", true, chatDecodedMax)
	if e != nil || r.matched || r.hit.Messages != 4 || r.hit.Gaps != 0 || r.hit.Mirrors != 1 || len(r.lines) != 4 || r.lines[3].Text != "Use take 3.\nLeave the original." {
		t.Fatal(e, r)
	}
}
func TestChatGapsAndLiteralText(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("messy")
	script := `</div><script>alert("foo")</script><img src="https://example.invalid/">`
	message, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]string{"type": "agent_message", "message": script + "\nمرحبا 🎵\x00"}})
	data := []byte(testMsg + "\x00\x00\n{\"invalid\":\"\xff\"}\n" + string(message) + "\n{\"unfinished\"")
	p := put(t, root, rel, data)
	r, e := exportTranscript(context.Background(), root, rel, out, hash(data), nil)
	if e != nil || r.Complete || len(r.Warnings) == 0 || len(r.Artifacts) != 2 {
		t.Fatal(r, e)
	}
	page := string(read(t, r.ReportPath))
	if strings.Contains(page, script) || strings.Contains(page, "<img src=") || !strings.Contains(page, "&lt;script&gt;") || !strings.Contains(page, "Partial transcript") || !strings.Contains(page, `id="line-5"`) {
		t.Fatal("unsafe or inaccurate transcript")
	}
	var doc transcriptDocument
	if err := json.Unmarshal(read(t, filepath.Join(r.Folder, "messages.json")), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Session.Gaps != 3 || len(doc.Lines) != 5 || doc.Lines[3].Text != script+"\nمرحبا 🎵\x00" || doc.Lines[0].Line != 1 || doc.Lines[1].Role != "gap" {
		t.Fatal(doc)
	}
	if !bytes.Equal(read(t, p), data) {
		t.Fatal("source changed")
	}
}
func TestChatTranscriptCannotBecomeStaleOrOverwrite(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	rel := roll("verified")
	data := []byte(testMsg + testReply)
	p := put(t, root, rel, data)
	run := func() (SalvageResult, error) { return exportTranscript(ctx, root, rel, out, hash(data), nil) }
	a, e := run()
	if e != nil || !a.Complete {
		t.Fatal(a, e)
	}
	b, e := run()
	if e != nil || b.Folder != a.Folder {
		t.Fatal("unchanged copy should reuse", e)
	}
	doc := filepath.Join(a.Folder, "transcript.txt")
	if e = os.WriteFile(doc, []byte("my own notes"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = run(); e == nil || string(read(t, doc)) != "my own notes" {
		t.Fatal("edited file not protected")
	}
	if e = os.WriteFile(p, []byte(testMsg), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = run(); e == nil || !strings.Contains(e.Error(), "changed since") {
		t.Fatal("stale selection accepted", e)
	}
}
func TestChatDoesNotFollowLinksOrOtherInputs(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	rel := roll("guard")
	p := put(t, root, rel, []byte(testMsg))
	for _, f := range []string{"config.toml", "session_index.jsonl", "history.jsonl", p, "../rollout-hidden.jsonl", filepath.Join("uploads", "rollout-any.jsonl"), rel + ":secret.jsonl"} {
		if _, e := exportTranscript(ctx, root, f, out, "", nil); e == nil {
			t.Fatal("unsupported file accepted", f)
		}
	}
	if _, e := exportTranscript(ctx, root, rel, root, "", nil); e == nil {
		t.Fatal("in-tree export accepted")
	}
	if items, _ := os.ReadDir(out); len(items) != 0 {
		t.Fatal("invalid path still produced output")
	}
	link := roll("link")
	if os.Symlink(p, filepath.Join(root, link)) == nil {
		if _, e := exportTranscript(ctx, root, link, out, "", nil); e == nil {
			t.Fatal("linked session accepted")
		}
	}
}
func TestChatCompressedTruncationAndFormatMismatch(t *testing.T) {
	data, e := rawFrame([]byte(testMsg + testReply))
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	put(t, root, roll("frame")+".zst", append(data, 0x28, 0xb5, 0x2f, 0xfd))
	put(t, root, roll("false")+".zst", []byte(testMsg))
	r, e := findChats(context.Background(), root, "", true, nil)
	if e != nil || r.Complete || r.Partial != 1 || r.Skipped != 1 {
		t.Fatal(r, e)
	}
	for _, h := range r.Rows {
		if strings.Contains(h.Relative, "frame") && (h.Messages != 2 || h.Issue == "") {
			t.Fatal(h)
		}
	}
}
func TestChatStopsAtLimitAndPreservesFollowingRecords(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := roll("limit")
	put(t, root, rel, []byte(testMsg+testReply))
	a, e := readLocalChat(ctx, root, rel, "", true, int64(len(testMsg)))
	if e != nil || a.hit.Issue == "" || a.hit.Messages != 1 {
		t.Fatal(a, e)
	}
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 20000)+"\nnext\n"), 64)
	if _, over, e := readChatLine(ctx, r, 200); !over || e != nil {
		t.Fatal("missing limit")
	}
	if next, over, e := readChatLine(ctx, r, 200); over || e != nil || string(next) != "next\n" {
		t.Fatal("later record swallowed")
	}
	rel = roll("big")
	put(t, root, rel, []byte(strings.Repeat("a", chatLineMax+1)+"\n"+testMsg))
	a, e = readLocalChat(ctx, root, rel, "", true, chatDecodedMax)
	if e != nil || a.hit.Gaps != 1 || a.hit.Messages != 1 || a.lines[1].Line != 2 {
		t.Fatal(e, a.hit)
	}
}
func TestChatCancellationAndUnreadableIndex(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, root, roll("short"), []byte(testMsg))
	put(t, root, "session_index.jsonl", []byte("truncated"))
	r, e := findChats(context.Background(), root, "", true, nil)
	if e != nil || r.Complete || len(r.Notes) == 0 || len(r.Rows) != 1 {
		t.Fatal(r, e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, e = findChats(ctx, root, "", true, func(string, int, int) { cancel() }); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e = exportTranscript(ctx, root, roll("short"), out, "", nil); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if items, _ := os.ReadDir(out); len(items) != 0 {
		t.Fatal("canceled operation created output")
	}
}
func TestChatLongUnicodePreview(t *testing.T) {
	s := strings.Repeat("K語", 300) + "ViOlÍn" + strings.Repeat("♪", 300)
	snippet, ok := chatExcerpt(s, "violín")
	if !ok || !utf8.ValidString(snippet) || !strings.Contains(snippet, "ViOlÍn") || len(snippet) > 450 {
		t.Fatal(snippet)
	}
}
func TestChatEmptyWindowAndNoMessageWrites(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	ctx := context.Background()
	s, e := findChats(ctx, root, "", true, nil)
	if e != nil || s.Complete || len(s.Notes) == 0 {
		t.Fatal(e, s)
	}
	data := []byte(`{"type":"response_item","payload":{"type":"function_call","arguments":"invisible"}}`)
	put(t, root, roll("empty"), data)
	if _, e = exportTranscript(ctx, root, roll("empty"), out, "", nil); e == nil {
		t.Fatal("no messages exported as valid chat")
	}
	if n, _ := os.ReadDir(out); len(n) != 0 {
		t.Fatal(n)
	}
}
