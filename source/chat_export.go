package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

//go:embed transcript.html
var chatHTML string

type transcriptDocument struct {
	Session ChatHit    `json:"session"`
	Lines   []ChatLine `json:"lines"`
}

func transcriptPlain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return '␀'
		}
		if unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n' {
			return '�'
		}
		return r
	}, s)
}
func roleLabel(s string) string {
	if s == "user" {
		return "You"
	}
	if s == "assistant" {
		return "Assistant"
	}
	return "Gap"
}

func renderTranscript(d transcriptDocument) ([]byte, error) {
	funcs := template.FuncMap{"role": roleLabel, "plain": transcriptPlain}
	t, e := template.New("transcript").Funcs(funcs).Parse(chatHTML)
	if e != nil {
		return nil, e
	}
	var buf bytes.Buffer
	if e = t.Execute(&buf, d); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}

// A transcript is an external reading copy. It is not a session replacement,
// does not include a raw log and can never be passed to applyGuided.
func exportTranscript(ctx context.Context, root, rel, out, expected string, progress func(string, int, int)) (SalvageResult, error) {
	r := SalvageResult{Mode: "transcript"}
	root, e := safeRoot(root)
	if e != nil {
		return r, e
	}
	if _, e = safeOutput(out, root); e != nil {
		return r, e
	}
	if progress != nil {
		progress("Reading the selected conversation", 1, 3)
	}
	a, e := readLocalChat(ctx, root, rel, "", true, chatDecodedMax)
	if e != nil {
		return r, e
	}
	h := a.hit
	if expected != "" && expected != h.SHA256 {
		return r, errors.New("Session changed since the search. Search again before exporting")
	}
	if h.Messages == 0 {
		return r, errors.New("No supported conversation text was found. Use File > Extract readable text to inspect the raw records")
	}
	if progress != nil {
		progress("Checking the original against a second read", 2, 3)
	}
	r.Source = filepath.Join(root, rel)
	digest, _, e := digestSalvagePath(ctx, r.Source)
	if e != nil {
		return r, e
	}
	if digest != h.SHA256 {
		return r, errors.New("Session changed during verification. Search again when it is idle")
	}
	r.SourceSHA256 = digest
	r.Complete = h.Issue == ""
	r.Summary = []string{fmt.Sprintf("%d message(s), %d skipped record(s), %d paired copies suppressed.", h.Messages, h.Gaps, h.Mirrors), "Only recognized user and assistant text is shown. Missing messages may not leave a trace."}
	if h.Issue != "" {
		r.Warnings = []string{h.Issue}
	}
	if e = ctx.Err(); e != nil {
		return r, e
	}
	base, stage, e := newSalvageStage(out, root, r.Mode)
	if e != nil {
		return r, e
	}
	defer os.RemoveAll(stage)
	if progress != nil {
		progress("Writing verified reading copies outside the source", 3, 3)
	}
	// Search-only snippets, matches and index hints do not enter the export.
	h.Snippet = ""
	doc := transcriptDocument{h, a.lines}
	var plain strings.Builder
	fmt.Fprintf(&plain, "AUDISCIENT REVIVE AI   /   LOCAL TRANSCRIPT\n%s\n%s   |   %s\n%s\nSHA-256   %s\n\n", h.Title, h.Source, h.ID, h.Relative, digest)
	if h.Project != "" {
		fmt.Fprintf(&plain, "Project   %s\n", h.Project)
	}
	for _, s := range append(r.Summary, r.Warnings...) {
		fmt.Fprintln(&plain, s)
	}
	for _, m := range doc.Lines {
		if e = ctx.Err(); e != nil {
			return r, e
		}
		fmt.Fprintf(&plain, "\n--- %s   |   line %d   %s ---\n%s\n", roleLabel(m.Role), m.Line, m.Time, transcriptPlain(m.Text))
	}
	structured, e := json.Marshal(doc)
	if e != nil {
		return r, e
	}
	for _, f := range []struct {
		name, kind string
		data       []byte
	}{
		{"transcript.txt", "Readable transcript", []byte(plain.String())},
		{"messages.json", "Messages and source lines", append(structured, '\n')},
	} {
		item := SalvageArtifact{Path: f.name, Kind: f.kind, Source: r.Source, SourceSHA256: digest,
			Confidence: "Text from recognized local records", Preview: "Open the transcript to view message text."}
		item, e = writeSalvageArtifact(ctx, stage, item, f.data)
		if e != nil {
			return r, e
		}
		r.Artifacts = append(r.Artifacts, item)
	}
	return finalizeWithReport(ctx, base, stage, r, "3.7.0-transcript-v1", func(SalvageResult) ([]byte, error) {
		return renderTranscript(doc)
	})
}
