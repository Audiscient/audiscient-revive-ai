package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A standalone diagnostic may inspect a download such as .jsonl(1).zst.
// It never creates a Finding or adds that name to the live repair allowlist.
var jsonSuffix = regexp.MustCompile(`(?i)\.(jsonl|ndjson|json)(?: *\([0-9]+\))?(\.zst)?$`)

func checkJSONFile(ctx context.Context, path string) (chainFinding, error) {
	return inspectJSONDownload(ctx, path, nil)
}
func checkDownloadReview(ctx context.Context, path string) (fileReview, error) {
	var r fileReview
	c, e := inspectJSONDownload(ctx, path, &r.sample)
	r.Chain = c
	r.source = filepath.Dir(path)
	r.File.SHA256 = c.Hash
	r.File.Kind = "JSON"
	if parts := jsonSuffix.FindStringSubmatch(filepath.Base(path)); parts != nil && !strings.EqualFold(parts[1], "json") {
		r.File.Kind = "JSONL"
	}
	return r, e
}
func inspectJSONDownload(ctx context.Context, path string, sample *diagnosticSample) (chainFinding, error) {
	c := chainFinding{Verdict: chainReview}
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	parts := jsonSuffix.FindStringSubmatch(filepath.Base(path))
	if checkKind(filepath.Base(path)+".json") == "" {
		return c, errors.New("Sensitive filenames are excluded from file checks")
	}
	lines := parts != nil && !strings.EqualFold(parts[1], "json")
	data, e := readBoundedPath(path)
	if e != nil {
		return c, e
	}
	c.Compressed = zstdMagic(data)
	mismatch := parts == nil || (parts[2] != "") != c.Compressed
	if sig := signature(data); sig != "" && sig != "Zstandard" {
		c.Note = mismatchNote(sig)
		return c, nil
	}
	c.RawZeros = bytes.Count(data, []byte{0})
	c.Hash = hash(data)
	c.Copied = true
	name := "selected.jsonl"
	if c.Compressed {
		name += ".zst"
	}
	body, e := decodedLive(name, data)
	if e != nil || len(body) == 0 {
		c.Note = "No complete stream was available to check. Check the file type, size or compression before inferring damage."
		return c, nil
	}
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	// Don't let zeros in UTF-16 turn a text file into a false diagnosis.
	if _, enc, err := decode(body[:min(len(body), 65536)]); err != nil || enc != "UTF-8" || !utf8.Valid(body) {
		c.Note = "Encoding needs review. Check a plain UTF-8 copy. No damage inferred."
		return c, nil
	}
	c.Decoded, c.DecodedBytes = true, len(body)
	c.TextZeros = bytes.Count(body, []byte{0})
	if i := bytes.IndexByte(body, 0); i >= 0 {
		c.FirstLine = 1 + bytes.Count(body[:i], []byte{'\n'})
		c.Offset = i + 1
	}
	if what := foreignText(body, "JSON"); what != "" {
		c.Note = what
		return c, nil
	}
	if !lines && !strictJSON(body) && bytes.Contains(body, []byte{'\n'}) {
		probe, e := auditJSON(ctx, body, true, true)
		if e == nil && probe != nil && probe.invalid() == 0 && probe.Objects > 1 && probe.uncertain() == 0 {
			lines = true
			mismatch = true
		}
	} else if lines && strictJSON(body) && bytes.Contains(bytes.TrimSpace(body), []byte{'\n'}) {
		lines = false
		mismatch = true
	}
	a, err := auditJSON(ctx, body, lines, true)
	if err != nil {
		return c, err
	}
	c.JSON = a
	c.Good, c.Bad = a.Objects, a.invalid()
	if c.Compressed {
		if _, e := encodeCheckedLog(name, body); e != nil {
			c.Note = "Recompression could not be verified. Keep the original."
			return c, nil
		}
		c.RoundTrip = true
	}
	digest, size, e := digestPath(path)
	if ctx.Err() != nil {
		return chainFinding{}, ctx.Err()
	}
	if e != nil || size != int64(len(data)) || digest != c.Hash {
		return chainFinding{Verdict: chainReview, Note: "The source changed during the check. Close the writing app and check again."}, nil
	}
	switch {
	case a.uncertain() > 0:
		c.Note = "The parser found ambiguous data or reached a limit. Check the reported location."
	case a.invalid() > 0:
		c.Verdict, c.Note = a.failure()
		if lines && body[len(body)-1] != '\n' && a.Syntax > 0 && !strictJSON(body[bytes.LastIndexByte(body, '\n')+1:]) {
			c.Verdict, c.Note = chainReview, "A final record may still be writing. Close the writing app and check again."
		}
	case a.Blank > 0 || a.valid() == 0:
		c.Note = "Blank input needs review. No missing content can be inferred."
	case lines && a.Arrays+a.Scalars > 0:
		c.Note = "The JSON values are valid. Codex expects object records. Check the file type."
	default:
		c.Verdict, c.Note = chainPass, "JSON syntax passed. File completeness and application settings cannot be verified here."
	}
	if mismatch {
		label := "JSON"
		if lines {
			label = "JSON Lines"
		}
		if c.Compressed {
			label += " in Zstandard"
		}
		if a.invalid() != 0 || a.uncertain() != 0 || a.valid() == 0 {
			label = "an uncertain format"
		}
		c.Verdict = chainReview
		c.Note = "Detected " + label + ". The filename does not establish a matching type. Review the file without changing it."
	}
	if sample != nil && !mismatch {
		kind := "JSON"
		if lines {
			kind = "JSONL"
		}
		*sample = makeDiagnosticSample(Finding{Kind: kind, SHA256: c.Hash}, c, body)
	}
	return c, nil
}
