package main

import (
	"fmt"
)

// Explicit allowlist. Never pass file content, metadata strings from JSON,
// path, digest, timestamps, parser errors, or the local report to ChatGPT.
func analysisPrompt(r fileReview) string {
	kind := "Unknown"
	switch r.File.Kind {
	case "JSON", "JSONL", "TOML", "ROLLOUT", "SQLite":
		kind = r.File.Kind
	}
	c := r.Chain
	verdict := chainReview
	switch c.Verdict {
	case chainPass, chainPadding, chainNULLine, chainSyntax, chainReview, chainDamage:
		verdict = c.Verdict
	}
	s := fmt.Sprintf("Help me interpret these local file checks. I am providing diagnostic counts only. Do not use tools, inspect files or change anything. Separate confirmed format errors from uncertainty, explain whether the zeros can be normal and suggest a non-destructive next step. Do not assume missing data or recommend deleting originals.\n\nType %s. Local result %s. Copy read %t. Zstandard %t. Zeros on disk %d.", kind, verdict, c.Copied, c.Compressed, c.RawZeros)
	if c.Decoded {
		s += fmt.Sprintf(" Text NUL count %d.", c.TextZeros)
		if c.FirstLine > 0 {
			s += fmt.Sprintf(" First NUL on line %d.", c.FirstLine)
		}
		if c.Compressed {
			s += fmt.Sprintf(" Verified recompression %t.", c.RoundTrip)
		}
		if a := c.JSON; a != nil {
			s += fmt.Sprintf(" Objects %d. Arrays %d. Scalars %d. Blank lines %d. Values with exterior NULs %d. NUL-only lines %d. Other NUL errors %d. Syntax errors %d. Trailing data %d. Duplicate keys %d. Unicode or limit warnings %d.", a.Objects, a.Arrays, a.Scalars, a.Blank, a.Padded, a.ZeroLines, a.Interior, a.Syntax, a.Trailing, a.Duplicate, a.Unicode+a.Limit+a.BadUTF8)
			if len(a.Examples) > 0 {
				p := a.Examples[0]
				s += fmt.Sprintf(" First finding at line %d, byte column %d.", p.Line, p.ByteColumn)
			}
		}
	}
	if r.Checked > 0 {
		s += fmt.Sprintf(" A compatible backup was found %t.", r.Backup.Usable)
	}
	return s
}

// Both the attachment and the clipboard are derived from one immutable draft.
// A decline or a preparation failure must never launch an app or a browser.
func shareDiagnostic(r fileReview, sample bool, confirm func(reviewDraft) bool, prepare func(reviewDraft) error, launch func() error) (bool, error) {
	d := prepareDraft(r, sample)
	if !confirm(d) {
		return false, nil
	}
	if err := prepare(d); err != nil {
		return false, err
	}
	return true, launch()
}
