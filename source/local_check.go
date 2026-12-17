package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type fileReview struct {
	sample  diagnosticSample
	source  string
	Chain   chainFinding
	Backup  earlierMatch
	Checked int

	File              Finding
	Summary, Folder   string
	Complete, Decoded bool
}

// Re-open the file and compare two complete reads. A reader failure never
// establishes damage. The diagnostic for sharing contains no paths or raw text.
func checkOneLocally(ctx context.Context, root, rel, out, live string, prepare bool) (fileReview, error) {
	var result fileReview
	root, err := safeRoot(root)
	if err != nil {
		return result, err
	}
	if checkKind(rel) == "" || !filepath.IsLocal(rel) || !within(filepath.Join(root, rel), root) {
		return result, errors.New("Choose a supported local Codex file")
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	f := checkedFile(ctx, root, rel)
	result.source = root
	result.File = f
	c, body := verifyCopy(ctx, root, f)
	result.Chain = c
	result.sample = makeDiagnosticSample(f, c, body)
	result.Decoded = c.Decoded
	result.Complete = c.Copied && c.Hash != "" && (c.Confirmed || c.Verdict == chainPass || c.Decoded)
	var reading []byte
	if prepare && c.Decoded && !zeroPaddingRecord(body) && f.Kind == "ROLLOUT" && len(body) > 0 && len(body) <= 32<<20 && c.TextZeros <= 1<<20 {
		reading = bytes.ReplaceAll(body, []byte{0}, []byte("[NUL]"))
	}
	var report strings.Builder
	fmt.Fprintf(&report, "%s\r\nFile type    %s\r\nBytes on disk    %d\r\n", c.description(), f.Kind, f.Size)
	if c.JSON != nil && c.JSON.Lines {
		fmt.Fprintf(&report, "Compressed    %t\r\nDecoded bytes    %d\r\n", c.Compressed, c.DecodedBytes)
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	result.Summary = report.String() + "\r\n" + f.Detail
	if !prepare {
		return result, nil
	}
	parent, e := safeOutput(out, live)
	if e == nil && within(parent, root) {
		return result, errors.New("Choose a save location outside the folder being checked")
	}
	if e != nil {
		return result, e
	}
	dir, e := os.MkdirTemp(parent, "CodexRecovery-Review-")
	if e != nil {
		return result, e
	}
	result.Folder = dir
	if e = verifiedWrite(filepath.Join(dir, "File-check.txt"), []byte(report.String())); e != nil {
		return result, e
	}
	if len(reading) > 0 {
		if e = verifiedWrite(filepath.Join(dir, "Private-chat-reading.txt"), reading); e != nil {
			return result, e
		}
		result.Summary += "\r\n\r\nPrivate chat reading saved. It may contain sensitive text, commands or secrets. Review and redact it before sharing. [NUL] marks raw zero bytes."
	} else {
		result.Summary += "\r\n\r\nSaved a diagnostic only. A reading requires a fully decoded UTF-8 session up to 32 MiB with at most 1 MiB of NULs."
	}
	return result, nil
}
