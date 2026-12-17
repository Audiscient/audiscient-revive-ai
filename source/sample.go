package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Keep only a fixed alphabet of syntax bytes and numeric offsets. No unmasked
// chat line, key, value, parser message or path is retained in the sample.
type diagnosticSample struct {
	line, column, offset, run int
	lineZeros, lineSize       int
	zerosOnly, eof            bool
	before, after             string
}

func syntaxSample(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		switch c {
		case '{', '}', '[', ']', '"', ':', ',', '=', '\\', '\'', ' ', '#':
			s.WriteByte(c)
		case 0:
			s.WriteString("[00]")
		case '\t':
			s.WriteString("[TAB]")
		case '\r':
			s.WriteString("[CR]")
		default:
			s.WriteByte('*')
		}
	}
	return s.String()
}

func makeDiagnosticSample(f Finding, c chainFinding, b []byte) diagnosticSample {
	var d diagnosticSample
	if !c.Copied || !c.Decoded || len(b) == 0 || c.DecodedBytes != len(b) || c.Compressed && !c.RoundTrip || c.Hash == "" || c.Hash != f.SHA256 {
		return d
	}
	switch f.Kind {
	case "JSON", "JSONL", "ROLLOUT", "TOML":
	default:
		return d
	}
	pos := bytes.IndexByte(b, 0)
	if pos < 0 {
		if c.JSON != nil && len(c.JSON.Examples) > 0 {
			offset := c.JSON.Examples[0].Byte
			if offset < 1 || offset > int64(len(b))+1 {
				return d
			}
			pos = int(offset) - 1
		} else if f.Kind == "TOML" && c.Verdict == chainSyntax {
			a := parseTOML(b)
			if a.State != "invalid" || a.Line < 1 {
				return d
			}
			pos = 0
			for i := 1; i < a.Line; i++ {
				j := bytes.IndexByte(b[pos:], '\n')
				if j < 0 {
					return d
				}
				pos += j + 1
			}
			// A TOML column can count characters. Never guess a byte offset.
			if a.Column > 1 {
				j := bytes.IndexByte(b[pos:], '\n')
				if j < 0 {
					j = len(b) - pos
				}
				if a.Column > j+1 {
					return d
				}
				for _, v := range b[pos : pos+a.Column-1] {
					if v > 127 {
						return d
					}
				}
				pos += a.Column - 1
			}
		} else {
			return d
		}
	}
	start := bytes.LastIndexByte(b[:pos], '\n') + 1
	end := len(b)
	if n := bytes.IndexByte(b[pos:], '\n'); n >= 0 {
		end = pos + n
	}
	d.offset = pos + 1
	d.line = 1 + bytes.Count(b[:start], []byte{'\n'})
	d.column = pos - start + 1
	d.lineSize = end - start
	d.eof = pos == end
	d.lineZeros = bytes.Count(b[start:end], []byte{0})
	d.zerosOnly = d.lineZeros > 0 && len(bytes.Trim(b[start:end], " \t\r\x00")) == 0
	next := pos
	for next < end && b[next] == 0 {
		next++
	}
	d.run = next - pos
	d.before = syntaxSample(b[max(start, pos-20):pos])
	d.after = syntaxSample(b[next:min(end, next+20)])
	return d
}
func (d diagnosticSample) evidence() string {
	if d.line <= 0 {
		return ""
	}
	var s strings.Builder
	fmt.Fprintf(&s, "Decoded UTF-8 sample, line %d, byte column %d, byte offset %d (all 1-based).\n", d.line, d.column, d.offset)
	fmt.Fprintf(&s, "Line length %d bytes excluding LF. Raw NULs on this line %d.\n", d.lineSize, d.lineZeros)
	marker := "[HERE]"
	if d.run > 0 {
		marker = fmt.Sprintf("[00 x %d]", d.run)
		fmt.Fprintf(&s, "Exact run of %d consecutive 0x00 bytes. ", d.run)
		if d.zerosOnly {
			s.WriteString("The line contains only NULs and possible whitespace.\n")
		} else {
			s.WriteString("Other data is present on this line.\n")
		}
	} else if d.eof {
		marker = "[END]"
	}
	if d.before != "" || d.after != "" {
		s.WriteString("Syntax around the finding, up to 20 bytes on each side. * masks one data byte. Brackets mark the location or controls.\n")
	}
	s.WriteString(d.before + marker + d.after)
	return s.String()
}

type reviewDraft struct {
	text, filename string
}

func prepareDraft(r fileReview, includeSample bool) reviewDraft {
	text := analysisPrompt(r)
	if includeSample {
		if sample := r.sample.evidence(); sample != "" {
			_, numbers, _ := strings.Cut(text, "\n\n")
			text = "Check whether this file shows a format error, normal padding or an uncertain result. Explain the evidence and suggest a safe next step. Do not assume missing data or recommend deleting originals. The excerpt is masked and cannot prove the whole file is intact. Use only this diagnostic. Do not use tools, inspect files or change anything.\n\n" + sample + "\n\n" + numbers
			return reviewDraft{strings.ReplaceAll(text, "\n", "\r\n"), fmt.Sprintf("Check-damage-line-%d.txt", r.sample.line)}
		}
	}
	return reviewDraft{text: strings.ReplaceAll(text, "\n", "\r\n")}
}

func (d reviewDraft) preview() string {
	if d.filename == "" {
		return "Diagnostic counts only\r\n\r\n" + d.text
	}
	return "Masked diagnostic    /    " + d.filename + "\r\n\r\n" + d.text
}

// Use a separate, content-addressed directory for each approved version.
// Never overwrite an existing file, or offer an unverified path for upload.
func (d reviewDraft) save(out, live, source string) (string, error) {
	if d.filename == "" {
		return "", nil
	}
	if filepath.Base(d.filename) != d.filename || !filepath.IsLocal(d.filename) || !strings.HasSuffix(d.filename, ".txt") || len(d.text) > 8192 || len(d.text) == 0 {
		return "", fmt.Errorf("Invalid sample")
	}
	dir, err := safeOutput(out, live)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(dir, "CodexRecovery-Samples", hash([]byte(d.text))[:24], d.filename)
	if (source != "" && within(dest, source)) || within(dest, live) {
		return "", fmt.Errorf("Keep samples outside the checked folder")
	}
	if _, e := safeExisting(dest, false); os.IsNotExist(e) {
		if err = verifiedWrite(dest, []byte(d.text)); err != nil {
			return "", err
		}
	} else if e != nil {
		return "", e
	}
	if !d.matches(dest) {
		return "", fmt.Errorf("The saved sample differs from the preview")
	}
	return dest, nil
}
func (d reviewDraft) matches(path string) bool {
	if d.filename == "" {
		return path == ""
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != d.filename {
		return false
	}
	st, e := safeExisting(path, false)
	if e != nil || st.Size() != int64(len(d.text)) {
		return false
	}
	b, e := readBoundedPath(path)
	return e == nil && string(b) == d.text
}
