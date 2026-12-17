//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type assistantResult struct{ status, reply string }

const noCodex = "No verified Codex CLI found. Choose Open ChatGPT or Copy prompt. Nothing was submitted."
const uncertainReply = "No completed Codex reply was received. The request may have reached Codex. Check your connection or choose Open ChatGPT."

// One reviewed plain-text request on stdin, including the exact previewed
// diagnostic. No source path, prompt, keys or attachment path in arguments.
func codexRequestArgs() []string {
	return []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only",
		"--ignore-user-config", "--color", "never",
		"--disable", "shell_tool", "--disable", "apps", "--disable", "plugins", "--disable", "multi_agent",
		"--disable", "memories", "--disable", "hooks", "-c", "web_search=\"disabled\"",
		"-c", "project_doc_max_bytes=0", "-c", "model_provider=\"openai\"", "-"}
}

func codexEnvironment() []string {
	var env []string
	for _, key := range []string{"SystemRoot", "WINDIR", "SystemDrive", "USERPROFILE", "HOME", "LOCALAPPDATA", "APPDATA", "ProgramData", "ProgramFiles", "ProgramW6432", "USERDOMAIN", "USERNAME", "HOMEPATH", "HOMEDRIVE", "TEMP", "TMP", "CODEX_HOME", "PROCESSOR_ARCHITECTURE"} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	if dir := os.Getenv("SystemRoot"); filepath.IsAbs(dir) {
		env = append(env, "PATH="+filepath.Join(dir, "System32")+";"+dir)
	}
	return env
}

// Drain both pipes even past the limit. Never present raw tool events,
// command lines, diagnostic logs or credentials as an answer.
type cappedOutput struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (w *cappedOutput) Write(p []byte) (int, error) {
	n := min(len(p), max(0, w.limit-w.buf.Len()))
	if n != len(p) {
		w.overflow = true
	}
	w.buf.Write(p[:n])
	return len(p), nil
}

func codexReply(data []byte) (string, error) {
	invalid := errors.New("No complete Codex answer")
	var answer string
	started, done := false, false
	if len(data) > 2<<20 || !utf8.Valid(data) {
		return "", invalid
	}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Type string
			Item struct{ Type, Text string }
		}
		if done || !strictJSON(line) || json.Unmarshal(line, &event) != nil || event.Type == "" {
			return "", invalid
		}
		switch event.Type {
		case "turn.started":
			if started {
				return "", invalid
			}
			started = true
		case "item.completed":
			if event.Item.Type == "agent_message" && started {
				answer = strings.TrimSpace(event.Item.Text)
			}
		case "turn.failed", "error":
			return "", invalid
		case "turn.completed":
			if !started || answer == "" {
				return "", invalid
			}
			done = true
		}
	}
	if !done || len(answer) > 48000 || strings.ContainsRune(answer, 0) {
		return "", invalid
	}
	return strings.ReplaceAll(strings.ReplaceAll(answer, "\r\n", "\n"), "\n", "\r\n"), nil
}

func codexFailure(stderr string) string {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "login") || strings.Contains(s, "sign in") || strings.Contains(s, "unauthorized") || strings.Contains(s, "401"):
		return "Codex needs a working sign-in. Sign in to the Codex CLI or choose Open ChatGPT."
	case strings.Contains(s, "unexpected argument") || strings.Contains(s, "unrecognized feature") || strings.Contains(s, "unknown feature"):
		return "This Codex CLI does not support the requested options. Update it or choose Open ChatGPT."
	case strings.Contains(s, "quota") || strings.Contains(s, "usage limit") || strings.Contains(s, "429"):
		return "Codex reported a usage limit. No answer was returned."
	default:
		return uncertainReply
	}
}

func protectedCodexHome() bool {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		p, e := os.UserHomeDir()
		if e != nil {
			return true
		}
		home = filepath.Join(p, ".codex")
	}
	if !filepath.IsAbs(home) {
		return true
	}
	if cp := protectedCopy.Load(); cp != nil && (within(home, *cp) || within(*cp, home) || sameFolder(home, *cp)) {
		return true
	}
	return false
}

func sendDiagnostic(ctx context.Context, d reviewDraft) assistantResult {
	if ctx.Err() != nil || strings.TrimSpace(d.text) == "" || len(d.text) > 8192 || strings.ContainsRune(d.text, 0) || !utf8.ValidString(d.text) {
		return assistantResult{status: "Invalid or canceled request. Nothing was submitted."}
	}
	if protectedCodexHome() {
		return assistantResult{status: "The CLI home could overlap a protected copy. Choose Open ChatGPT instead. Nothing was submitted."}
	}
	exe, release := trustedCodex()
	defer release()
	if exe == "" {
		return assistantResult{status: noCodex}
	}
	parent, err := safeRoot(os.TempDir())
	if err != nil {
		return assistantResult{status: "Private working folder unavailable. Nothing was submitted."}
	}
	if cp := protectedCopy.Load(); cp != nil && within(parent, *cp) {
		return assistantResult{status: "Choose Open ChatGPT. The temporary folder is inside the backup."}
	}
	work, err := os.MkdirTemp(parent, "Recovery-Question-")
	if err != nil {
		return assistantResult{status: "Cannot create a temporary working folder. Nothing was submitted."}
	}
	defer os.Remove(work) // only our empty scratch directory
	cmd := exec.CommandContext(ctx, exe, codexRequestArgs()...)
	return readDiagnosticReply(ctx, cmd, work, d)
}
func readDiagnosticReply(ctx context.Context, cmd *exec.Cmd, work string, d reviewDraft) assistantResult {
	cmd.Dir = work
	cmd.Env = codexEnvironment()
	cmd.Stdin = strings.NewReader(d.text)
	cmd.WaitDelay = 2 * time.Second
	setSalvageProcess(cmd)
	stdout, stderr := &cappedOutput{limit: 2 << 20}, &cappedOutput{limit: 32 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return assistantResult{status: "Could not start the Codex CLI. Choose Open ChatGPT. Nothing was submitted."}
	}
	err := cmd.Wait()
	if ctx.Err() != nil {
		verb := "Stopped waiting"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			verb = "Timed out"
		}
		return assistantResult{status: fmt.Sprintf("%s. Codex may already have received the request.", verb)}
	}
	if err != nil {
		return assistantResult{status: codexFailure(stderr.buf.String())}
	}
	if !stdout.overflow {
		if reply, e := codexReply(stdout.buf.Bytes()); e == nil {
			return assistantResult{status: "Codex replied. This is advice only. No repair was applied.", reply: reply}
		}
	}
	return assistantResult{status: uncertainReply}
}
