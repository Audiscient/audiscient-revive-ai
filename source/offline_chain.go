package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	chainPass    = "Passed local checks"
	chainReview  = "Needs review"
	chainPadding = "NUL padding"
	chainNULLine = "NUL-only line"
	chainSyntax  = "Invalid syntax"
	chainDamage  = "Structural issue"
)

type chainFinding struct {
	JSON                                              *jsonAudit
	Verdict, Note, Hash                               string
	RawZeros, TextZeros, FirstLine, Offset, Good, Bad int
	DecodedBytes                                      int
	Copied, Decoded, RoundTrip, Confirmed, Compressed bool
}

func (c chainFinding) description() string {
	s := c.Verdict + "    /    " + c.Note
	if !c.Copied {
		return s
	}
	if !c.Decoded {
		return s + fmt.Sprintf("\r\nZero bytes on disk    %d", c.RawZeros)
	}
	s += fmt.Sprintf("\r\nOn disk    %d zero bytes    /    Decoded text    %d NULs", c.RawZeros, c.TextZeros)
	if c.FirstLine > 0 {
		s += fmt.Sprintf("    /    First NUL at line %d, byte %d", c.FirstLine, c.Offset)
	}
	if c.RoundTrip {
		s += "\r\nTest recompression passed. Decoded bytes match exactly."
	}
	if c.JSON != nil {
		s += "\r\n" + c.JSON.summary()
	}
	return s
}

// A fresh, bounded in-memory copy is compared with both scan reads. The copy
// is the only input to decoding and test recompression. No temp chat or
// configuration file is needed, even if the app is killed mid-check.
func verifyCopy(ctx context.Context, root string, f Finding) (chainFinding, []byte) {
	c := chainFinding{Verdict: chainReview, Note: "Could not independently verify the file. No damage inferred.", Hash: f.SHA256, Compressed: compressed(f.Relative)}
	if ctx.Err() != nil || !filepath.IsLocal(f.Relative) || checkKind(f.Relative) == "" || checkKind(f.Relative) != f.Kind {
		return c, nil
	}
	if extraJSON(f.Relative) {
		fresh, e := checkJSONFile(ctx, filepath.Join(root, f.Relative))
		if e != nil || fresh.Hash == "" || fresh.Hash != f.SHA256 {
			c.Note = "File changed or could not be checked. Rescan first."
			return c, nil
		}
		fresh.Confirmed = false
		return fresh, nil
	}
	if f.Kind == "SQLite" && f.Database != nil {
		c.Note = f.Detail
		c.Copied = f.Database.Copied
		c.RawZeros = f.ZeroBytes
		return c, nil
	}
	if f.Size > maxFile || f.DecodedBytes > maxFile || f.Kind == "TOML" && f.Size > maxTOML {
		c.Note = "Over the offline verification limit. Leave the original intact."
		return c, nil
	}
	snapshot, e := readSystemBytes(filepath.Join(root, f.Relative), f.Kind == "SQLite")
	if e != nil || int64(len(snapshot)) != f.Size {
		return c, nil
	}
	c.RawZeros = bytes.Count(snapshot, []byte{0})
	c.Copied = true
	if f.SHA256 == "" || hash(snapshot) != f.SHA256 {
		if c.Compressed {
			c.Note = "The stream could not be fully verified. A decoder error alone cannot establish corruption."
		}
		return c, nil
	}
	second := checkedFile(ctx, root, f.Relative)
	if ctx.Err() != nil || !sameVerdict(f, second) || f.VerifiedIssue != second.VerifiedIssue {
		c.Note = "The readings differ. Recheck after closing the writing app."
		return c, nil
	}
	if len(snapshot) == 0 {
		c.Note = "Empty file. There are no bytes to repair. Compare a backup if you expected content."
		return c, nil
	}
	if f.Compatibility != "" && f.JSON == nil {
		c.Note = f.Detail
		return c, nil
	}
	if f.Kind == "SQLite" {
		if f.Status == healthy && f.CanBackup {
			c.Verdict, c.Note = chainPass, "SQLite integrity and foreign key checks passed on a private copy. Binary zero bytes are normal."
		} else if f.VerifiedIssue {
			c.Verdict, c.Note, c.Confirmed = chainDamage, "Two private database checks reported a structural error. This cannot establish what was lost.", true
		} else {
			c.Note = f.Detail
		}
		return c, nil
	}
	if !c.Compressed && f.Encoding != "UTF-8" && f.Encoding != "UTF-8 BOM" {
		c.Note = "Encoding is uncertain. Zero bytes can belong to a multibyte character."
		return c, nil
	}
	body, e := decodedLive(f.Relative, snapshot)
	if e != nil || len(body) == 0 || !utf8.Valid(body) {
		c.Note = "Full UTF-8 decoding could not be verified. Try File > Extract readable text on a separate copy."
		return c, nil
	}
	c.Decoded, c.DecodedBytes = true, len(body)
	c.TextZeros = bytes.Count(body, []byte{0})
	if i := bytes.IndexByte(body, 0); i >= 0 {
		c.FirstLine = 1 + bytes.Count(body[:i], []byte{'\n'})
		c.Offset = i + 1
	}
	if c.Compressed {
		if _, e = encodeCheckedLog(f.Relative, body); e != nil {
			c.Note = "The temporary recompression could not be verified. No repair is authorized."
			return c, nil
		}
		c.RoundTrip = true
	}
	if ctx.Err() != nil {
		return c, nil
	}
	if strings.Contains(f.Encoding, "BOM") || strings.Contains(f.Detail, "UTF-16") {
		c.Note = "Encoding needs review. No automatic repair."
		return c, nil
	}
	if zeroPaddingRecord(body) {
		if f.VerifiedIssue && c.TextZeros > 0 {
			c.Verdict, c.Note, c.Confirmed = chainDamage, "Only NULs and whitespace remain. Recover from a backup.", true
		}
		return c, body
	}
	switch f.Kind {
	case "TOML":
		parsed := parseTOML(body)
		if parsed.State == "invalid" && f.CanBackup {
			c.Verdict, c.Note = chainSyntax, "The TOML parser rejected the copy. A syntax error can be an unfinished edit."
			c.Confirmed = f.VerifiedIssue
			if parsed.Line > 0 {
				c.Note += fmt.Sprintf(" Line %d, column %d.", parsed.Line, parsed.Column)
			}
			if f.VerifiedIssue && c.TextZeros > 0 && parseTOML(bytes.TrimRight(body, "\x00")).State == "valid" {
				c.Verdict, c.Note = chainPadding, "NULs follow otherwise valid TOML. Check the backup before deciding."
			}
		} else if parsed.State == "valid" && len(parsed.Shape) > 0 && f.Status == healthy {
			c.Verdict, c.Note = chainPass, f.Detail
		}
	case "JSON", "JSONL", "ROLLOUT":
		a, err := auditJSON(ctx, body, f.Kind != "JSON", true)
		if err != nil {
			c.Note = "JSON verification stopped before the file could be fully checked."
			return c, nil
		}
		c.JSON = a
		c.Good, c.Bad = a.Objects, a.invalid()
		if f.JSON == nil || f.JSON.jsonCounts != a.jsonCounts {
			c.Note = "The parser results could not be matched. Check again when idle."
			return c, body
		}
		if f.Compatibility != "" {
			if f.Status == readable && c.Bad == 0 {
				c.Verdict = "Readable"
			}
			c.Note = f.Detail
			return c, body
		}
		if a.reviewOnly() {
			c.Note = "Review the flagged values before using this file as a backup."
			return c, body
		}
		if c.Bad > 0 && f.VerifiedIssue && (!a.Lines || f.Invalid == c.Bad && c.Good == f.Valid) {
			c.Confirmed = true
			c.Verdict, c.Note = a.failure()
		} else if c.Bad == 0 && a.valid() > 0 && a.Blank == 0 && f.Status == healthy {
			if a.Lines {
				if _, _, why := compareRecords(ctx, f.Relative, nil, body); why != "" {
					c.Note = why
					return c, body
				}
			}
			c.Verdict, c.Note = chainPass, "JSON syntax passed. Escaped NULs and JSON null are valid."
			if c.Compressed && c.RawZeros > 0 && c.TextZeros == 0 {
				c.Note = "Zeros occur only in compressed bytes. Every decoded record passed."
			}
		} else {
			c.Note = "Check for a pending write, blank line or unexpected document type."
		}
	}
	return c, body
}

// Protect the actionable scan if the second checker cannot reproduce an
// issue. A failed optional check cannot promote a finding to damaged.
func verifySuspects(ctx context.Context, s ScanResult, result *earlierResults, progress func(string, int, int)) error {
	result.Checks = make(map[string]chainFinding)
	for i := range s.Findings {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f := &s.Findings[i]
		if f.Status == healthy || f.Status == readable {
			continue
		}
		if progress != nil {
			progress("Checking a private copy   "+f.Relative, i+1, len(s.Findings))
		}
		c, _ := verifyCopy(ctx, s.Root, *f)
		result.Checks[f.Relative] = c
		if f.VerifiedIssue && !c.Confirmed {
			f.VerifiedIssue, f.CanBackup, f.CanIsolate, f.CanInstall = false, false, false, false
			f.Status = notValidated
			f.Assessment = fileLabel(*f)
			f.Detail = c.Note + " " + f.Detail
		}
	}
	return ctx.Err()
}
