package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"codexrecovery.local/app/internal/zstd"
)

const maxRecord = 64 * 1024 * 1024
const maxDecoded = int64(64) * 1024 * 1024 * 1024
const notValidated = "NOT VALIDATED"

var errLongRecord = errors.New("Individual record exceeds 64 MiB verification budget")

const inaccessible = "INACCESSIBLE"
const changed = "CHANGING"

type RecordDamage struct {
	Line, Offset, Bytes int64
	NULBytes            int
	PaddingOnly         bool
}
type CharacterFinding struct {
	Line, Offset  int64
	Code, Context string
}

func compressed(rel string) bool { return strings.HasSuffix(strings.ToLower(rel), ".jsonl.zst") }
func zstdMagic(b []byte) bool {
	return len(b) >= 4 && (bytes.Equal(b[:4], []byte{0x28, 0xb5, 0x2f, 0xfd}) || (b[0] >= 0x50 && b[0] <= 0x5f && bytes.Equal(b[1:4], []byte{0x2a, 0x4d, 0x18})))
}
func openChecked(root, rel string) (*os.File, os.FileInfo, error) {
	p, st, e := statePath(root, rel)
	if e != nil {
		return nil, nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, nil, e
	}
	a, e := f.Stat()
	if e != nil || !identityMatches(p, a) || a.Size() != st.Size() || !a.ModTime().Equal(st.ModTime()) {
		f.Close()
		return nil, nil, errors.New("File identity changed")
	}
	return f, a, nil
}
func unchanged(f *os.File, a os.FileInfo) bool {
	b, e := f.Stat()
	if e != nil {
		return false
	}
	p, e := safeExisting(f.Name(), false)
	return e == nil && identityMatches(f.Name(), a) && a.Size() == b.Size() && a.Size() == p.Size() && a.ModTime().Equal(b.ModTime()) && a.ModTime().Equal(p.ModTime())
}
func prefixOf(f *os.File) ([]byte, error) {
	b := make([]byte, 4096)
	n, e := f.ReadAt(b, 0)
	if e != nil && e != io.EOF {
		return nil, e
	}
	return b[:n], nil
}

type countedReader struct {
	ctx    context.Context
	r      io.Reader
	n      int64
	report func(int64)
}

func (c *countedReader) Read(b []byte) (int, error) {
	if e := c.ctx.Err(); e != nil {
		return 0, e
	}
	n, e := c.r.Read(b)
	c.n += int64(n)
	if c.report != nil {
		c.report(c.n)
	}
	return n, e
}

// Read a bounded record at a time, not the entire file. A record beyond the
// resource budget is unknown, not corrupt. Only ASCII LF defines record boundaries.
func nextLine(r *bufio.Reader) ([]byte, error) {
	b, e := r.ReadSlice('\n')
	if e != bufio.ErrBufferFull {
		return b, e
	}
	out := append([]byte(nil), b...)
	for e == bufio.ErrBufferFull {
		b, e = r.ReadSlice('\n')
		if len(out)+len(b) > maxRecord {
			return nil, errLongRecord
		}
		out = append(out, b...)
	}
	return out, e
}
func recordValid(raw []byte, second bool) bool {
	return strictJSON(raw) && (!second || legacyValue(raw))
}
func legacyValue(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	var value json.RawMessage
	if d.Decode(&value) != nil {
		return false
	}
	return d.Decode(&value) == io.EOF
}
func noteSeparators(f *Finding, raw []byte, line, offset int64, valid bool) {
	// Cheap search first; no additional traversal for ordinary records.
	if !bytes.Contains(raw, []byte{0xe2, 0x80, 0xa8}) && !bytes.Contains(raw, []byte{0xe2, 0x80, 0xa9}) && !bytes.Contains(raw, []byte{0xc2, 0x85}) {
		return
	}
	in, escape := false, false
	for i := 0; i < len(raw); {
		c, n := utf8.DecodeRune(raw[i:])
		if c == 0x2028 || c == 0x2029 || c == 0x85 {
			f.UnusualSeparators++
			where := "outside string"
			if in {
				where = "inside string"
			} else {
				f.OutsideSeparators++
			}
			if !valid {
				where += " (lexical estimate; invalid record)"
			}
			if len(f.Characters) < 100 {
				f.Characters = append(f.Characters, CharacterFinding{line, offset + int64(i), fmt.Sprintf("U+%04X", c), where})
			}
		}
		if in {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				in = false
			}
		} else if c == '"' {
			in = true
		}
		i += n
	}
}

// Accumulate diagnostics across line boundaries. Encoding-related zeros are
// handled by the legacy decoded-text path for smaller non-UTF8 files.
func addLineStats(f *Finding, b []byte, offset int64, zr, nr, wr *int) {
	d := &f.Diagnostics
	for i, c := range b {
		if c == 0 {
			f.ZeroBytes++
			if *zr == 0 {
				d.RawZeroRuns++
			}
			*zr++
			if *zr > d.LongestRawZeroRun {
				d.LongestRawZeroRun = *zr
			}
			if d.FirstRawZero < 0 {
				d.FirstRawZero = int(offset) + i
			}
			d.LastRawZero = int(offset) + i
		} else {
			*zr = 0
		}
	}
	for len(b) > 0 {
		c, n := utf8.DecodeRune(b)
		b = b[n:]
		d.TextCharacters++
		if c == utf8.RuneError && n == 1 {
			d.InvalidUTF8Bytes++
		}
		if c == 0 {
			d.TextNUL++
			if *nr == 0 {
				d.TextNULRuns++
			}
			*nr++
			if *nr > d.LongestTextNULRun {
				d.LongestTextNULRun = *nr
			}
		} else {
			*nr = 0
		}
		if unicode.IsSpace(c) {
			d.Whitespace++
			*wr++
			if *wr > d.LongestWhitespaceRun {
				d.LongestWhitespaceRun = *wr
			}
		} else {
			*wr = 0
		}
		if c != 0 && !unicode.IsSpace(c) && unicode.IsControl(c) {
			d.OtherControls++
		}
		if unicode.Is(unicode.Cf, c) {
			d.FormatCharacters++
		}
	}
}
func finishStats(d *Diagnostics) {
	d.TextAnalyzed = true
	n := d.TextCharacters
	if n > 0 && d.InvalidUTF8Bytes == 0 {
		d.WhitespaceOnly = d.Whitespace == n
		d.NullOnly = d.TextNUL == n
		d.NullAndWhitespaceOnly = d.TextNUL > 0 && d.Whitespace > 0 && d.TextNUL+d.Whitespace == n
		d.InvisibleOnly = d.FormatCharacters > 0 && d.FormatCharacters+d.Whitespace == n
	}
}
func failedFinding(rel, status, detail string, st os.FileInfo) Finding {
	f := Finding{Relative: rel, Kind: classify(rel), Status: status, Detail: detail, Pattern: "not verified", Diagnostics: Diagnostics{FirstRawZero: -1, LastRawZero: -1}}
	if st != nil {
		f.Size = st.Size()
		f.Modified = st.ModTime()
	}
	return f
}

// Stream scan from an already-open state file. Optional output receives only
// intact JSON objects; never edits or strips bytes from a damaged record.
func streamPass(ctx context.Context, root, rel string, second bool, output io.Writer, report func(int64, int64)) Finding {
	p, st, _ := statePath(root, rel)
	_ = p
	file, a, e := openChecked(root, rel)
	if e != nil {
		return failedFinding(rel, inaccessible, e.Error(), st)
	}
	defer file.Close()
	fail := func(status, detail string) Finding { return failedFinding(rel, status, detail, a) }
	prefix, e := prefixOf(file)
	if e != nil {
		return fail(inaccessible, e.Error())
	}
	if sig := signature(prefix); sig != "" && sig != "Zstandard" {
		return fail(notValidated, mismatchNote(sig))
	}
	z := compressed(rel)
	if z != zstdMagic(prefix) && (z || zstdMagic(prefix)) {
		return fail(notValidated, "Extension/header mismatch. Zstandard signature and filename disagree. No corruption inferred.")
	}
	f := Finding{Relative: rel, Kind: classify(rel), Status: healthy, Size: a.Size(), Modified: a.ModTime(), Encoding: "UTF-8", Pattern: "content present", Diagnostics: Diagnostics{FirstRawZero: -1, LastRawZero: -1}}
	// TOML and non-UTF8 are separate bounded validation paths. Large ambiguous
	// encodings are not diagnosed from raw zeros alone.
	_, enc, _ := decode(prefix)
	if f.Kind == "TOML" || (!z && enc != "UTF-8" && enc != "UTF-8 BOM") {
		limit := int64(maxFile)
		if f.Kind == "TOML" {
			limit = maxTOML
		}
		if a.Size() > limit {
			return fail(notValidated, "Non-UTF8 or configuration exceeds bounded parser budget; no repair inferred")
		}
		b, e := readState(root, rel)
		if e != nil {
			return fail(inaccessible, e.Error())
		}
		f = inspectBytes(rel, b)
		f.Modified = a.ModTime()
		if !unchanged(file, a) {
			return fail(changed, "File changed while reading; rescan when Codex is idle")
		}
		if strings.Contains(f.Detail, "not validated:") {
			f.Status = notValidated
			f.CanBackup = false
		}
		return f
	}
	f.JSON = &jsonAudit{Lines: true}
	h := sha256.New()
	count := &countedReader{ctx: ctx, r: io.TeeReader(file, h)}
	count.report = func(n int64) {
		if report != nil {
			report(n, a.Size())
		}
	}
	var reader io.Reader = count
	if z {
		reader = zstd.NewReader(reader)
		f.Encoding = "Zstandard / UTF-8"
		f.Compressed = true
	}
	r := bufio.NewReaderSize(reader, 256*1024)
	if z {
		b, _ := r.Peek(4)
		if bytes.HasPrefix(b, []byte{0xff, 0xfe}) || bytes.HasPrefix(b, []byte{0xfe, 0xff}) || bytes.HasPrefix(b, []byte{0, 0, 0xfe, 0xff}) {
			return fail(notValidated, "Compressed stream has non-UTF8 encoding; no repair inferred")
		}
	}
	var offset, line int64
	var zr, nr, wr int
	shape := newLogShape(rel)
	var tailInvalid bool
	var evenZero, oddZero int64
	for {
		if ctx.Err() != nil {
			return fail(notValidated, "Canceled")
		}
		raw, err := nextLine(r)
		if err != nil && err != io.EOF {
			if errors.Is(err, errLongRecord) && !z && output == nil {
				if pad, ok := paddingPass(ctx, root, rel, report); ok {
					return pad
				}
			}
			if !unchanged(file, a) {
				return fail(changed, "File changed during scan")
			}
			return fail(notValidated, "Stream not fully validated: "+err.Error())
		}
		if len(raw) == 0 && err == io.EOF {
			break
		}
		line++
		if offset+int64(len(raw)) > maxDecoded {
			return fail(notValidated, "Decoded stream exceeds 64 GiB safety budget")
		}
		origLen := len(raw)
		rawOffset := offset
		offset += int64(origLen)
		if line == 1 && bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
			raw = raw[3:]
			rawOffset += 3
			if !z {
				f.Encoding = "UTF-8 BOM"
			} else {
				f.Encoding = "Zstandard / UTF-8 BOM"
			}
		}
		addLineStats(&f, raw, rawOffset, &zr, &nr, &wr)
		if f.ZeroBytes > 0 {
			for i, c := range raw {
				if c == 0 {
					if (rawOffset+int64(i))%2 == 0 {
						evenZero++
					} else {
						oddZero++
					}
				}
			}
		}
		terminated := len(raw) > 0 && raw[len(raw)-1] == '\n'
		body := bytes.TrimSuffix(raw, []byte{'\n'})
		body = bytes.TrimSuffix(body, []byte{'\r'})
		t := bytes.Trim(body, " \t\r")
		valid := f.JSON.add(body, line, rawOffset, second)
		if len(t) == 0 {
			f.Blank++
			noteSeparators(&f, body, line, rawOffset, false)
		} else {
			noteSeparators(&f, body, line, rawOffset, valid)
			if !valid && f.Kind == "ROLLOUT" && bytes.IndexByte(t, 0) >= 0 {
				// Validate the shape of intact objects with outer padding too.
				trimmed := bytes.Trim(t, " \t\r\x00")
				if len(trimmed) < len(t) && objectRecord(trimmed) {
					shape.read(trimmed, line)
				}
			}
			if valid {
				f.Valid++
				if t[0] == '{' {
					shape.read(body, line)
				}
				if t[0] != '{' {
					f.NonObjects++
				}
				if output != nil && t[0] == '{' {
					if _, e := output.Write(body); e != nil {
						return fail(notValidated, "Recovery export failed: "+e.Error())
					}
					if _, e := output.Write([]byte{'\n'}); e != nil {
						return fail(notValidated, "Recovery export failed: "+e.Error())
					}
				}
			} else {
				f.Invalid++
				if zeroPaddingRecord(body) {
					f.DestroyedRecords++
				} else {
					f.DamagedRecords++
				}
				f.RejectedBytes += int64(origLen)
				if len(f.Damage) < 100 {
					f.Damage = append(f.Damage, RecordDamage{line, rawOffset, int64(origLen), bytes.Count(body, []byte{0}), zeroPaddingRecord(body)})
				}
				if len(f.Rejected) < 10000 {
					f.Rejected = append(f.Rejected, int(line))
				}
				if !terminated {
					tailInvalid = true
				}
			}
		}
		if err == io.EOF {
			break
		}
	}
	if count.n != a.Size() || !unchanged(file, a) {
		return fail(changed, "File changed or incomplete read; rescan when Codex is idle")
	}
	f.SHA256 = hex.EncodeToString(h.Sum(nil))
	f.DecodedBytes = offset
	f.CanBackup = true
	finishStats(&f.Diagnostics)
	f.Pattern = f.Diagnostics.category()
	if z && offset == 0 {
		f.Status = review
		f.Detail = "Empty decompressed stream; no recovery inferred"
		return f
	}
	if !z && offset == 0 {
		f.Pattern = "zero-byte file"
		f.Status = review
		f.Detail = "Empty state file; may be intentional or newly created. Check earlier backup"
		if f.Kind == "ROLLOUT" {
			f.Detail += "; a new empty rollout is not proof of corruption"
		}
		return f
	}
	// A compressed stream could itself contain non-UTF8; do not mistake regular
	// alternating encoding zeros for damage. Ambiguous files are non-actionable.
	pairs := offset / 2
	if pairs >= 4 && ((evenZero*5 >= pairs*3 && oddZero*10 <= pairs) || (oddZero*5 >= pairs*3 && evenZero*10 <= pairs)) {
		f.Status = review
		f.Detail = "Possible nonstandard UTF-16 encoding; no automatic recovery"
		return f
	}
	switch {
	case f.Diagnostics.NullOnly || f.Diagnostics.NullAndWhitespaceOnly:
		f.Status = backupNeeded
		f.Detail = "Decoded NUL/whitespace padding only; earlier backup required"
		if f.Diagnostics.NullOnly && !z {
			f.Pattern = "all raw bytes zero"
		}
		f.CanIsolate = !z && a.Size() <= maxFile && f.Kind == "ROLLOUT" && f.Encoding == "UTF-8"
	case f.Diagnostics.WhitespaceOnly || f.Diagnostics.InvisibleOnly || f.Diagnostics.TextCharacters == 0:
		f.Status = review
		f.Detail = "No substantive content; compare earlier backup. No automatic repair"

	case tailInvalid && f.Invalid == 1:
		f.Status = review
		f.Detail = "Only final unterminated record is invalid; may be an unfinished write. Recheck after closing Codex. No recovery authorized."
	case f.Invalid > 0 && f.Valid > 0:
		f.Status = partial
		f.Detail = fmt.Sprintf("%d valid records, %d rejected (%d bytes including line endings). Compare a backup to check for gaps.", f.Valid, f.Invalid, f.RejectedBytes)
		f.CanInstall = !z && a.Size() <= maxFile && f.Kind == "ROLLOUT" && f.Encoding == "UTF-8" && f.NonObjects == 0
		f.CanIsolate = f.CanInstall
	case f.Invalid > 0:
		f.Status = backupNeeded
		f.Detail = "No valid records; earlier backup required"
		f.CanIsolate = !z && a.Size() <= maxFile && f.Kind == "ROLLOUT" && f.Encoding == "UTF-8"
	case f.Valid == 0 || f.NonObjects > 0 || f.Blank > 0 || strings.Contains(f.Encoding, "BOM"):
		f.Status = review
		f.Detail = "No invalid JSON records, but blank lines, non-object values, empty content or BOM need review; no destructive action."
	default:
		f.Detail = "All records valid JSON objects; no repair recommended."
	}
	f.guardJSON()
	shape.apply(&f)
	f.guardEvidence()
	if f.UnusualSeparators > 0 {
		f.Detail += fmt.Sprintf(" Unicode separators: %d; outside strings (lexical): %d. Legal separators inside strings are informational.", f.UnusualSeparators, f.OutsideSeparators)
	}
	// Never permit live changes to uncertain encodings or compressed/large files.
	if z || a.Size() > maxFile {
		f.CanInstall = false
		f.CanIsolate = false
	}
	return f
}
func sameVerdict(a, b Finding) bool {
	if a.RepairBlock != b.RepairBlock || a.Compatibility != b.Compatibility || (a.JSON == nil) != (b.JSON == nil) || a.JSON != nil && a.JSON.jsonCounts != b.JSON.jsonCounts {
		return false
	}
	return a.SHA256 != "" && a.SHA256 == b.SHA256 && a.Status == b.Status && a.Valid == b.Valid && a.Invalid == b.Invalid && a.DestroyedRecords == b.DestroyedRecords && a.DamagedRecords == b.DamagedRecords && a.Blank == b.Blank && a.NonObjects == b.NonObjects && a.Encoding == b.Encoding && a.RejectedBytes == b.RejectedBytes && a.Size == b.Size && a.Modified.Equal(b.Modified) && a.Diagnostics == b.Diagnostics && a.ZeroBytes == b.ZeroBytes && a.DecodedBytes == b.DecodedBytes && a.UnusualSeparators == b.UnusualSeparators && a.OutsideSeparators == b.OutsideSeparators && a.CanBackup == b.CanBackup && a.CanInstall == b.CanInstall && a.CanIsolate == b.CanIsolate
}
func inspectState(ctx context.Context, root, rel string, report func(int64, int64)) (res Finding) {
	defer func() { res.guardEvidence(); res.Assessment = fileLabel(res) }()
	f := streamPass(ctx, root, rel, false, nil, report)
	if f.Status != partial && f.Status != backupNeeded {
		return f
	}
	if f.Diagnostics.TextNUL == 0 && f.Invalid == 0 {
		f.Status = review
		f.CanIsolate = false
		f.CanInstall = false
		f.Detail += ". Missing content alone is not proof of corruption."
		return f
	}
	// Verify with a new file handle, different JSON validation API, and identical
	// full-content hash. Any disagreement is explicitly non-actionable.
	g := streamPass(ctx, root, rel, true, nil, report)
	if !sameVerdict(f, g) {
		f.Status = notValidated
		f.CanBackup = false
		f.CanInstall = false
		f.CanIsolate = false
		f.Verification = "Verification disagreed or source changed"
		f.Detail += ". Second pass did not agree; no recovery authorized."
		return f
	}
	f.VerifiedIssue = true
	f.Verification = "Two stable reads, matching SHA-256 and parser verdict"
	return f
}
func streamTrusted(f Finding) bool {
	return f.Status == healthy && f.SHA256 != "" && f.CanBackup && (f.Kind == "TOML" && f.Encoding == "UTF-8" || f.Kind != "TOML" && f.Valid > 0 && f.Invalid == 0 && f.Blank == 0 && f.NonObjects == 0 && (f.Encoding == "UTF-8" || f.Encoding == "Zstandard / UTF-8"))
}

// Inspect a stored copy as the same state name, using a temporary virtual root
// only when the stored path already has the original relative suffix.
func storedRoot(path, rel string) (string, error) {
	p := path
	for range strings.Split(filepath.ToSlash(rel), "/") {
		p = filepath.Dir(p)
	}
	if filepath.Join(p, rel) != path {
		return "", errors.New("Stored path mismatch")
	}
	return p, nil
}

func validateRecovered(path string) (int, error) {
	if _, e := safeExisting(path, false); e != nil {
		return 0, e
	}
	f, e := os.Open(path)
	if e != nil {
		return 0, e
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256*1024)
	n := 0
	for {
		b, e := nextLine(r)
		if e != nil && e != io.EOF {
			return n, e
		}
		if len(b) > 0 {
			t := bytes.TrimSpace(b)
			if len(t) == 0 || t[0] != '{' || !recordValid(b, true) {
				return n, errors.New("Invalid exported record")
			}
			n++
		}
		if e == io.EOF {
			return n, nil
		}
	}
}

// Oversized line fallback: verify all-zero/ASCII-whitespace padding across the
// full file without allocating that line. If any substantive byte appears,
// return unknown; never call a giant valid record damaged just for its size.
func paddingPass(ctx context.Context, root, rel string, report func(int64, int64)) (Finding, bool) {
	file, a, e := openChecked(root, rel)
	if e != nil {
		return Finding{}, false
	}
	defer file.Close()
	h := sha256.New()
	buf := make([]byte, 256*1024)
	f := Finding{Relative: rel, Kind: classify(rel), Size: a.Size(), Modified: a.ModTime(), Encoding: "UTF-8", Status: review, Diagnostics: Diagnostics{FirstRawZero: -1, LastRawZero: -1}}
	var offset int64
	var zr, nr, wr int
	for {
		if ctx.Err() != nil {
			return Finding{}, false
		}
		n, e := file.Read(buf)
		if n > 0 {
			b := buf[:n]
			for _, c := range b {
				if c != 0 && c != ' ' && c != '\t' && c != '\r' && c != '\n' {
					return Finding{}, false
				}
			}
			h.Write(b)
			addLineStats(&f, b, offset, &zr, &nr, &wr)
			offset += int64(n)
			if report != nil {
				report(offset, a.Size())
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return Finding{}, false
		}
	}
	if offset != a.Size() || !unchanged(file, a) {
		return Finding{}, false
	}
	finishStats(&f.Diagnostics)
	f.DecodedBytes = offset
	f.SHA256 = hex.EncodeToString(h.Sum(nil))
	f.CanBackup = true
	f.Pattern = f.Diagnostics.category()
	f.Detail = "Entire file contains only whitespace; no records to recover. May be intentional, compare a prior backup."
	if f.ZeroBytes > 0 {
		f.Status = backupNeeded
		f.Detail = "Verified full-file NUL/whitespace padding; original records unavailable in these bytes. Earlier backup required."
		if f.Diagnostics.NullOnly {
			f.Pattern = "all raw bytes zero"
		}
	}
	return f, true
}
