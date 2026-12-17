package main

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

// Raw byte statistics describe storage, not corruption. Text statistics operate
// on decoded Unicode, so UTF-16/32 encoding zeros do not count as raw text NUL.
// Offsets are zero-based byte positions in the original source.
type Diagnostics struct {
	RawZeroRuns, LongestRawZeroRun                                                                      int
	FirstRawZero, LastRawZero                                                                           int
	TextNUL, TextNULRuns, LongestTextNULRun                                                             int
	Whitespace, LongestWhitespaceRun, OtherControls, FormatCharacters, InvalidUTF8Bytes, TextCharacters int
	WhitespaceOnly, NullOnly, NullAndWhitespaceOnly, InvisibleOnly, TextAnalyzed                        bool
}

func rawDiagnostics(b []byte) Diagnostics {
	d := Diagnostics{FirstRawZero: -1, LastRawZero: -1}
	run := 0
	for i, v := range b {
		if v != 0 {
			run = 0
			continue
		}
		if run == 0 {
			d.RawZeroRuns++
		}
		run++
		if run > d.LongestRawZeroRun {
			d.LongestRawZeroRun = run
		}
		if d.FirstRawZero < 0 {
			d.FirstRawZero = i
		}
		d.LastRawZero = i
	}
	return d
}
func (d *Diagnostics) analyzeText(b []byte) {
	d.TextAnalyzed = true
	nulRun, whiteRun := 0, 0
	for len(b) > 0 {
		c, n := utf8.DecodeRune(b)
		b = b[n:]
		d.TextCharacters++
		if c == utf8.RuneError && n == 1 {
			d.InvalidUTF8Bytes++
		}
		if c == 0 {
			d.TextNUL++
			if nulRun == 0 {
				d.TextNULRuns++
			}
			nulRun++
			if nulRun > d.LongestTextNULRun {
				d.LongestTextNULRun = nulRun
			}
		} else {
			nulRun = 0
		}
		if unicode.IsSpace(c) {
			d.Whitespace++
			whiteRun++
			if whiteRun > d.LongestWhitespaceRun {
				d.LongestWhitespaceRun = whiteRun
			}
		} else {
			whiteRun = 0
		}
		if c != 0 && !unicode.IsSpace(c) && unicode.IsControl(c) {
			d.OtherControls++
		}
		if unicode.Is(unicode.Cf, c) {
			d.FormatCharacters++
		}
	}
	n := d.TextCharacters
	if n > 0 && d.InvalidUTF8Bytes == 0 {
		d.WhitespaceOnly = d.Whitespace == n
		d.NullOnly = d.TextNUL == n
		d.NullAndWhitespaceOnly = d.TextNUL > 0 && d.Whitespace > 0 && d.TextNUL+d.Whitespace == n
		d.InvisibleOnly = d.FormatCharacters > 0 && d.FormatCharacters+d.Whitespace == n
	}
}
func (d Diagnostics) summary() string {
	raw := fmt.Sprintf("Raw zero runs: %d; longest: %d bytes", d.RawZeroRuns, d.LongestRawZeroRun)
	if d.FirstRawZero >= 0 {
		raw += fmt.Sprintf("; first offset: %d (0x%X); last: %d (0x%X)", d.FirstRawZero, d.FirstRawZero, d.LastRawZero, d.LastRawZero)
	}
	if !d.TextAnalyzed {
		return raw + "\r\nDecoded text statistics unavailable."
	}
	return raw + fmt.Sprintf("\r\nDecoded NUL: %d (runs: %d, longest: %d); whitespace: %d of %d characters (longest run: %d); other controls: %d; format chars: %d; invalid UTF-8 bytes: %d", d.TextNUL, d.TextNULRuns, d.LongestTextNULRun, d.Whitespace, d.TextCharacters, d.LongestWhitespaceRun, d.OtherControls, d.FormatCharacters, d.InvalidUTF8Bytes)
}
func (d Diagnostics) category() string {
	switch {
	case d.NullOnly:
		return "NUL-filled text"
	case d.NullAndWhitespaceOnly:
		return "NUL/whitespace padding only"
	case d.WhitespaceOnly:
		return "whitespace-only"
	case d.InvisibleOnly:
		return "invisible-format-only"
	case d.TextAnalyzed && d.TextCharacters == 0:
		return "empty decoded text"
	case d.TextNUL > 0:
		return "embedded NUL"
	case d.InvalidUTF8Bytes > 0:
		return "invalid UTF-8"
	case !d.TextAnalyzed:
		return "text not decoded"
	default:
		return "content present"
	}
}
