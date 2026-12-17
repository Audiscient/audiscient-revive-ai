package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// All offsets refer to the decoded UTF-8 file. Never keep parser error text,
// JSON pointers, keys, snippets, values or floating-point conversions.
type jsonLocation struct {
	Line, ByteColumn, Byte int64
	Reason                 string
}
type jsonCounts struct {
	LastZeroOnly                                  bool
	BadUTF8                                       int
	Objects, Arrays, Scalars, Blank               int
	Padded, ZeroLines, Interior, Syntax, Trailing int
	Duplicate, Unicode, Limit, PaddedOther        int
}
type jsonAudit struct {
	jsonCounts
	Lines    bool
	Examples []jsonLocation `json:",omitempty"`
}

func (a jsonCounts) valid() int { return a.Objects + a.Arrays + a.Scalars }
func (a jsonCounts) invalid() int {
	return a.Padded + a.ZeroLines + a.Interior + a.Syntax + a.Trailing + a.BadUTF8
}
func (a jsonCounts) uncertain() int { return a.Duplicate + a.Unicode + a.Limit }
func (a *jsonAudit) reviewOnly() bool {
	return a != nil && (a.uncertain() > 0 || a.BadUTF8 > 0 && a.invalid() == a.BadUTF8 || a.Lines && a.Arrays+a.Scalars+a.PaddedOther > 0)
}
func (a *jsonAudit) location(b []byte, line, start int64, pos int, reason string) {
	if len(a.Examples) >= 4 {
		return
	}
	pos = max(0, min(len(b), pos))
	before := b[:pos]
	col := pos - bytes.LastIndexByte(before, '\n')
	a.Examples = append(a.Examples, jsonLocation{line + int64(bytes.Count(before, []byte{'\n'})), int64(col), start + int64(pos) + 1, reason})
}
func (a *jsonAudit) first() string {
	if a == nil || len(a.Examples) == 0 {
		return ""
	}
	e := a.Examples[0]
	return fmt.Sprintf("Line %d, byte column %d. %s", e.Line, e.ByteColumn, e.Reason)
}
func (a *jsonAudit) summary() string {
	if a == nil {
		return ""
	}
	var s strings.Builder
	if a.Lines {
		fmt.Fprintf(&s, "JSON Lines    %d objects    /    %d other valid values    /    %d blank lines", a.Objects, a.Scalars+a.Arrays, a.Blank)
	} else {
		typ := "document"
		switch {
		case a.Objects == 1:
			typ = "object"
		case a.Arrays == 1:
			typ = "array"
		case a.Scalars == 1:
			typ = "scalar"
		}
		fmt.Fprintf(&s, "JSON    %s", typ)
	}
	if a.invalid()+a.uncertain() > 0 {
		fmt.Fprintf(&s, "\r\nExterior NULs on complete values    %d    /    NUL-only lines    %d    /    Other NUL errors    %d", a.Padded, a.ZeroLines, a.Interior)
		fmt.Fprintf(&s, "\r\nSyntax errors    %d    /    Extra data    %d    /    Duplicate keys    %d    /    Unicode or limits    %d", a.Syntax, a.Trailing, a.Duplicate, a.Unicode+a.Limit+a.BadUTF8)
	}
	for _, e := range a.Examples {
		fmt.Fprintf(&s, "\r\nLine %d, byte column %d (byte %d)    %s", e.Line, e.ByteColumn, e.Byte, e.Reason)
	}
	return s.String()
}

// Deep Salvage alone can retain duplicate members for manual review.
func salvageDuplicate(b []byte) bool {
	return jsontext.Value(b).IsValid(jsontext.AllowDuplicateNames(true)) && !strictJSON(b)
}

// Parse exactly one value, consuming the entire input. jsontext checks
// names after unescaping, validates UTF-8 and rejects isolated surrogates.
// The secondary path additionally requires the legacy decoder to reach EOF.
func strictJSON(b []byte) bool {
	return jsontext.Value(b).IsValid()
}
func (a *jsonAudit) add(raw []byte, line, start int64, second bool) bool {
	a.LastZeroOnly = false
	trimmed := bytes.Trim(raw, " \r\n\t")
	if len(trimmed) == 0 {
		a.Blank++
		a.location(raw, line, start, 0, "Blank input. There is no value to check.")
		return false
	}
	if strictJSON(raw) {
		if second && !legacyValue(raw) {
			a.Limit++
			a.location(raw, line, start, 0, "Parser results differ. Review this value.")
			return false
		}
		switch trimmed[0] {
		case '{':
			a.Objects++
		case '[':
			a.Arrays++
		default:
			a.Scalars++
		}
		if a.Lines && trimmed[0] != '{' {
			a.location(raw, line, start, len(raw)-len(bytes.TrimLeft(raw, " \t\r\n")), "Valid JSON. A Codex record normally contains an object.")
		}
		return true
	}
	// A second decoder accepting bytes that the strict reader rejected is
	// evidence of a compatibility question, never authority to repair.
	if second && bytes.IndexByte(raw, 0) >= 0 && legacyValue(raw) {
		a.Limit++
		a.location(raw, line, start, 0, "JSON readers disagree. Check the original format.")
		return false
	}
	// Diagnose only the rejected inputs. Never remove NULs inside a value.
	if !utf8.Valid(raw) {
		a.BadUTF8++
		pos := 0
		for pos < len(raw) {
			r, n := utf8.DecodeRune(raw[pos:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			pos += n
		}
		a.location(raw, line, start, pos, "Invalid UTF-8. Check the source encoding.")
		return false
	}
	x := bytes.TrimLeft(raw, " \t\r\n\x00")
	shift := len(raw) - len(x)
	x = bytes.TrimRight(x, " \t\r\n\x00")
	firstNUL := bytes.IndexByte(raw, 0)
	if len(x) == 0 {
		a.ZeroLines++
		a.LastZeroOnly = true
		a.location(raw, line, start, firstNUL, "Only NULs and whitespace. No JSON value is visible here.")
		return false
	}
	if firstNUL >= 0 && strictJSON(x) && (!a.Lines || x[0] == '{') {
		a.Padded++
		a.location(raw, line, start, firstNUL, "NULs outside a complete JSON value.")
		return false
	}
	// An otherwise valid non-object with padding is still ineligible for
	// record replacement. Do not lose it from a proposed chat recovery.
	if firstNUL >= 0 && a.Lines && x[0] != '{' && strictJSON(x) {
		a.PaddedOther++
		a.Padded++
		a.location(raw, line, start, firstNUL, "NULs outside a non-object value. Review the record type.")
		return false
	}
	dec := jsontext.NewDecoder(bytes.NewBuffer(x))
	_, err := dec.ReadValue()
	if err == nil {
		// ReadValue accepts a stream. Reject any non-whitespace suffix.
		pos := int(dec.InputOffset())
		pos = len(x) - len(bytes.TrimLeft(x[pos:], " \t\r\n"))
		if pos < len(x) && bytes.IndexByte(x, 0) < 0 {
			a.Trailing++
			a.location(raw, line, start, shift+pos, "Extra data follows the first JSON value.")
			return false
		}
	}
	var syntax *jsontext.SyntacticError
	pos := 0
	if errors.As(err, &syntax) {
		pos = int(syntax.ByteOffset)
	}
	switch {
	case errors.Is(err, jsontext.ErrDuplicateName):
		a.Duplicate++
		a.location(raw, line, start, shift+pos, "Duplicate key in one object. Neither value was chosen.")
	case syntax != nil && strings.Contains(syntax.Err.Error(), "exceeded max depth"):
		a.Limit++
		a.location(raw, line, start, shift+pos, "Parser nesting limit reached. Review the file separately.")
	case err != nil && json.Valid(x):
		a.Unicode++
		a.location(raw, line, start, shift+pos, "Ambiguous Unicode escape. No substitution was made.")
	case firstNUL >= 0:
		a.Interior++
		if inside := bytes.IndexByte(x, 0); inside >= 0 {
			a.location(raw, line, start, shift+inside, "NUL inside or between JSON tokens. Do not join the surrounding bytes.")
		} else {
			a.location(raw, line, start, shift+pos, "JSON is still invalid after excluding exterior NULs.")
		}
	default:
		a.Syntax++
		why := "Invalid JSON syntax."
		if errors.Is(err, io.ErrUnexpectedEOF) {
			why = "Value ends before it is complete. Check for an unfinished write."
			pos = len(x)
		}
		a.location(raw, line, start, shift+pos, why)
	}
	return false
}

func auditJSON(ctx context.Context, body []byte, lines bool, second bool) (*jsonAudit, error) {
	a := &jsonAudit{Lines: lines}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !lines {
		a.add(body, 1, 0, second)
		return a, ctx.Err()
	}
	rest := body
	for n := int64(1); len(rest) > 0; n++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		start := len(body) - len(rest)
		v, next, _ := bytes.Cut(rest, []byte{'\n'})
		if len(v) > maxRecord {
			return nil, errLongRecord
		}
		a.add(v, n, int64(start), second)
		rest = next
	}
	return a, ctx.Err()
}
func (f *Finding) guardJSON() {
	if f.JSON == nil {
		return
	}
	if f.JSON.reviewOnly() {
		f.Status = review
		f.VerifiedIssue, f.CanInstall, f.CanIsolate = false, false, false
		f.Detail = "Review before using this file for repair or backup."
	}
	if first := f.JSON.first(); first != "" {
		f.Detail = first + " " + f.Detail
	}
}

func (a *jsonAudit) failure() (string, string) {
	switch {
	case a.Interior > 0:
		return chainDamage, "A NUL occurs in an invalid value. Do not strip internal bytes."
	case a.Syntax+a.Trailing > 0:
		return chainSyntax, "The decoded JSON failed parsing. This cannot establish what was there before."
	case a.ZeroLines == 1 && !a.LastZeroOnly && a.Padded == 0:
		return chainNULLine, "One line contains only NULs or whitespace. Compare an earlier copy before omitting it."
	case a.ZeroLines > 0:
		return chainPadding, "A NUL-only region contains no readable value. Check an earlier copy before omitting it."
	default:
		return chainPadding, "NULs occur outside complete JSON values. The original contents are unknown."
	}
}
