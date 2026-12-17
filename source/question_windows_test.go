//go:build windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// The child accepts only synthetic test input. It never launches Codex,
// touches the clipboard or connects to an account.
const fakeQuestion = "Check this masked sample.\r\n\r\nLine 213, [00 x 396], 280 objects."

func TestAssistantPipeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "--recovery-pipe-test" {
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 8193))
	if string(raw) != fakeQuestion || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("CODEX_API_KEY") != "" {
		os.Exit(2)
	}
	files, _ := os.ReadDir(".")
	if len(files) != 0 {
		os.Exit(3)
	}
	io.WriteString(os.Stderr, "Do not display this private diagnostic.\n")
	io.WriteString(os.Stdout, "{\"type\":\"turn.started\"}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"Test receipt.\\nOnly the sample was provided.\"}}\n{\"type\":\"turn.completed\"}\n")
	os.Exit(0)
}
func TestAssistantPipeEndToEnd(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fake-test-only")
	t.Setenv("CODEX_API_KEY", "fake-test-only")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestAssistantPipeChild$", "--", "--recovery-pipe-test")
	r := readDiagnosticReply(ctx, cmd, t.TempDir(), reviewDraft{text: fakeQuestion})
	if r.reply != "Test receipt.\r\nOnly the sample was provided." || strings.Contains(r.status, "private") {
		t.Fatal(r)
	}
	args := strings.Join(codexRequestArgs(), " ")
	for _, flag := range []string{"exec --json", "--ephemeral", "--sandbox read-only", "--ignore-user-config", "--disable shell_tool", "--disable apps", "--disable plugins"} {
		if !strings.Contains(args, flag) {
			t.Fatal("missing", flag)
		}
	}
	if !strings.HasSuffix(args, " -") || strings.Contains(args, "dangerously") || strings.Contains(args, "--trust") || strings.Contains(args, "--ignore-rules") {
		t.Fatal(args)
	}
}
func TestCodexRejectIncompleteAndUnexpected(t *testing.T) {
	line := func(s string) string {
		j, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": s}})
		return string(j) + "\n"
	}
	start := "{\"type\":\"turn.started\"}\n"
	done := "{\"type\":\"turn.completed\"}\n"
	for _, s := range []string{"", start + done, start + line("partial"), line("unexpected") + done, start + line("x") + done + "garbage", start + line("x") + "\n{\"type\":\"error\"}\n" + done, start + line("x") + "\n{\"type\":\"turn.failed\"}", start + line("a\x00b") + done, start + line(strings.Repeat("x", 48001)) + done, start + "{\"type\":\"item.completed\",\"item\":{\"type\":\"command_execution\",\"text\":\"tool output\"}}\n" + done} {
		if msg, e := codexReply([]byte(s)); msg != "" || e == nil {
			t.Fatal("false success")
		}
	}
	if msg, e := codexReply([]byte(start + line("progress") + line("final") + done)); msg != "final" || e != nil {
		t.Fatal(msg, e)
	}
	for _, s := range []string{"401", "unexpected argument", "usage limit", "something else"} {
		if strings.Contains(codexFailure(s+" PRIVATE"), "PRIVATE") {
			t.Fatal("raw stderr included")
		}
	}
	b := cappedOutput{limit: 7}
	if n, _ := b.Write([]byte("too much data")); !b.overflow || b.buf.Len() != 7 || n != 13 {
		t.Fatal("output not bounded")
	}
}
func TestAssistantClosedByDefault(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := sendDiagnostic(ctx, reviewDraft{text: "Canceled"}); r.reply != "" || !strings.Contains(r.status, "Nothing") {
		t.Fatal(r)
	}
	root := t.TempDir()
	before := protectedCopy.Load()
	protectedCopy.Store(&root)
	defer protectedCopy.Store(before)
	t.Setenv("CODEX_HOME", filepath.Join(root, ".codex"))
	if !protectedCodexHome() {
		t.Fatal("CLI home in backup")
	}
	t.Setenv("USERPROFILE", root)
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("ProgramFiles", root)
	t.Setenv("ProgramW6432", root)
	protectedCopy.Store(nil)
	for _, p := range codexLocations() {
		if !within(p, root) {
			t.Fatal("unexpected path")
		}
		put(t, root, strings.TrimPrefix(p, root+string(filepath.Separator)), []byte("fake program"))
	}
	if p, release := trustedCodex(); p != "" {
		release()
		t.Fatal("unsigned binary accepted")
	}
}
func TestQuestionClipboardParts(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	d := reviewDraft{fakeQuestion, "Check-damage-line-213.txt"}
	p, e := d.save(out, root, root)
	if e != nil {
		t.Fatal(e)
	}
	id, b, e := partBytes(d, p, promptPart)
	if e != nil || id != 13 || len(b) < 2 || b[0] != 'C' {
		t.Fatal("text-only paste")
	}
	id, b, e = partBytes(d, p, filePart)
	if e != nil || id != 15 || len(b) <= 24 || b[0] != 20 {
		t.Fatal("file-only paste")
	}
	if _, _, e = partBytes(reviewDraft{text: fakeQuestion}, p, filePart); e == nil {
		t.Fatal("counts-only attached a file")
	}
	if err := os.WriteFile(p, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, e = partBytes(d, p, filePart); e == nil {
		t.Fatal("file changed")
	}
	if id, _, e = partBytes(d, p, promptPart); e != nil || id != 13 {
		t.Fatal("lost text fallback")
	}
}
func TestComposerLabelsAndReadback(t *testing.T) {
	for _, bad := range []string{"Codex terminal", "Search Codex", "Sign in", "Email", "command", "Browser address", "filter", "Rename thread"} {
		if labeledChatBox("prompt-textarea", "Ask Codex", bad) {
			t.Fatal(bad)
		}
	}
	if !labeledChatBox("codex-composer", "", "") || !labeledChatBox("", "Ask Codex…", "") {
		t.Fatal("Codex composer refused")
	}
	if !composerMatches("A\nB\n", "A\r\nB") || composerMatches("hello", "") || composerMatches("old\nA", "A") || composerMatches("a\nb\nc", "a\nb") {
		t.Fatal("wrong match")
	}
	if _, ok := chatPackage("Vendor.CODEX!App", "CODEX"); ok {
		t.Fatal("arbitrary CODEX app")
	}
}
func TestDesktopAttachmentFollowsExactText(t *testing.T) {
	for _, scenario := range []string{"both", "counts", "edited draft", "switched", "clipboard", "tamper", "offer failed", "last second", "cancel", "paste failed"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
			defer cancel()
			seq := uintptr(3)
			offers, checks, pastes := 0, 0, 0
			ops := followChecks{
				onTarget:  func() bool { return scenario != "switched" && !(scenario == "last second" && offers != 0) },
				unchanged: func(n uintptr) bool { return n == seq && scenario != "clipboard" },
				textMatches: func() bool {
					checks++
					if scenario == "edited draft" {
						cancel()
						return false
					}
					return true
				},
				ready:  func() bool { return true },
				fileOK: func() bool { return scenario != "tamper" },
				offer: func() (uintptr, error) {
					offers++
					seq++
					if scenario == "offer failed" {
						return 0, os.ErrPermission
					}
					return seq, nil
				},
				paste: func() bool { pastes++; return scenario != "paste failed" },
			}
			if scenario == "cancel" {
				cancel()
			}
			msg := followPrompt(ctx, seq, scenario != "counts", ops, time.Millisecond)
			if (scenario == "both" || scenario == "paste failed") != (pastes == 1) || pastes > 1 || offers > 1 || pastes > 0 && checks < 3 {
				t.Fatal(checks, offers, pastes, msg)
			}
			if (scenario == "both") != strings.Contains(msg, "File paste requested") {
				t.Fatal(msg)
			}
			if strings.Contains(msg, "uploaded") || strings.Contains(msg, "sent successfully") {
				t.Fatal("false confirmation")
			}
		})
	}
}
func TestQuestionLooseFile(t *testing.T) {
	root := t.TempDir()
	data, e := encodeCheckedLog("test.jsonl.zst", []byte("{\"message\":\"private-message\"}\n"+strings.Repeat("\x00", 396)+"\n{}\n"))
	if e != nil {
		t.Fatal(e)
	}
	for _, rel := range []string{"auth.jsonl.zst", "tokens.jsonl(1).zst", "private.ndjson", "notes.txt", filepath.Join("..", "x.json.zst")} {
		if supportsQuestion(rel) {
			t.Fatal("unsupported path", rel)
		}
	}
	for _, rel := range []string{"test.jsonl(1).zst", "test.ndjson.zst", "export.jsonl.zst"} {
		path := put(t, root, rel, data)
		a := rowInfo{root: root, rel: rel, digest: hash(data)}
		r, e := reviewSelection(context.Background(), a, "", "", analysisAction)
		if e != nil || r.source != root || !r.Chain.RoundTrip {
			t.Fatal(rel, e, r.Chain)
		}
		d := prepareDraft(r, true)
		if d.filename == "" || !strings.Contains(d.text, "[00 x 396]") || strings.Contains(d.text, "private-message") || strings.Contains(d.text, rel) {
			t.Fatal("wrong sample", rel)
		}
		if e := os.WriteFile(path, []byte("changed"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := reviewSelection(context.Background(), a, "", "", countsAction); e == nil {
			t.Fatal("stale source")
		}
	}
}

func exerciseQuestion(t *testing.T, shown, enabled func(int) bool, out, marker string) {
	t.Helper()
	prev := submitToCodex
	defer func() { submitToCodex = prev }()
	calls := make(chan reviewDraft, 3)
	submitToCodex = func(ctx context.Context, d reviewDraft) assistantResult {
		calls <- d
		return assistantResult{status: "Test completed", reply: "Synthetic answer. No network was used."}
	}
	prior := ui.ask
	defer func() { ui.ask = prior }()
	if !shown(idAskGPT) || !enabled(idAskGPT) {
		t.Fatal("missing Ask button")
	}
	before, _ := os.ReadDir(out)
	command(idAskGPT, 0)
	earlierUIWait(t)
	if ui.mode != modeAsk || ui.ask.draft.filename != "" || shown(idShowSample) || shown(idCopySample) || strings.Contains(ui.ask.draft.text, marker) || !shown(idSampleToggle) {
		t.Fatal("default must be counts only", ui.ask.draft)
	}
	counts := ui.ask.draft
	command(idSampleToggle, 0)
	command(idSampleToggle, 0)
	if ui.ask.draft != counts || shown(idShowSample) || len(calls) != 0 {
		t.Fatal("removing a sample must restore counts without sending")
	}
	command(idSampleToggle, 0)
	if ui.mode != modeAsk || !shown(idSendCodex) || !shown(idOpenChat) || !shown(idCopyPrompt) || !shown(idCopySample) || !shown(idShowSample) || shown(idAskStop) {
		t.Fatal("missing request actions", ui.mode, ui.ask.message)
	}
	d := ui.ask.draft
	if d.filename == "" || !strings.Contains(d.text, marker) || strings.Contains(d.text, "a=5") || strings.Contains(d.text, "config.toml") || textOf(ui.labels["pageAskBody"]) != d.text {
		t.Fatal("wrong preview", d)
	}
	rectOf := func(id int) rect {
		var r rect
		user32.NewProc("GetWindowRect").Call(ui.controls[id], uintptr(unsafe.Pointer(&r)))
		return r
	}
	if rectOf(idOpenChat).Right >= rectOf(idCopyPrompt).Left {
		t.Fatal("overlapping buttons")
	}
	pageKey(msg{Message: 0x100, WParam: 27})
	after, _ := os.ReadDir(out)
	if len(calls) != 0 || len(before) != len(after) || ui.mode != modeChecks || !ui.easy.separateBackup() {
		t.Fatal("back did not cancel")
	}
	command(idAskGPT, 0)
	earlierUIWait(t)
	if ui.ask.draft != counts {
		t.Fatal("sample selection carried across requests")
	}
	command(idSampleToggle, 0)
	command(idSendCodex, 0)
	command(idSendCodex, 0)
	earlierUIWait(t)
	if len(calls) != 1 || <-calls != d || !ui.ask.result || !shown(idCopyAnswer) || shown(idSendCodex) || textOf(ui.labels["pageAskBody"]) != ui.ask.answer {
		t.Fatal("wrong answer state", ui.ask)
	}
	command(idSeeRequest, 0)
	if shown(idSendCodex) || !shown(idCopyPrompt) || textOf(ui.labels["pageAskBody"]) != d.text {
		t.Fatal("request lost")
	}
	command(idAskBack, 0)
	a, ok := selectedInfo(idEasyList)
	if !ok {
		t.Fatal("result lost")
	}
	runReview(a, countsAction)
	earlierUIWait(t)
	if shown(idCopySample) || shown(idShowSample) || strings.Contains(ui.ask.draft.text, "[00 x") {
		t.Fatal("unexpected attachment")
	}
	submitToCodex = func(ctx context.Context, d reviewDraft) assistantResult {
		<-ctx.Done()
		return assistantResult{status: "Stopped."}
	}
	command(idSendCodex, 0)
	if !shown(idAskStop) || enabled(idSendCodex) {
		t.Fatal("stop unavailable")
	}
	command(idAskStop, 0)
	earlierUIWait(t)
	if ui.busy || ui.ask.result || !enabled(idCopyPrompt) {
		t.Fatal("fallback unavailable")
	}
	command(idAskBack, 0)
}
