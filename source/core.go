package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	version     = "3.28.0"
	brandName   = "Audiscient"
	toolName    = "Revive AI"
	tagline     = "Detect. Repair. Recover."
	productName = brandName + " " + toolName
)
const maxFile = 128 * 1024 * 1024
const (
	healthy      = "OK"
	readable     = "READABLE"
	partial      = "RECOVERABLE"
	backupNeeded = "BACKUP NEEDED"
	review       = "REVIEW"
)

type Finding struct {
	// Only a fresh parser can set reviewable. An index or report is never
	// allowed to grant an approval. Keep the parser verdict independent.
	reviewable                                       bool
	approvedAt                                       time.Time
	RepairBlock                                      string               `json:",omitempty"`
	FormatOnly                                       bool                 `json:",omitempty"`
	Compatibility                                    string               `json:",omitempty"`
	Assessment                                       string               `json:",omitempty"`
	Database                                         *databaseObservation `json:",omitempty"`
	IndexMark                                        *indexMark           `json:",omitempty"`
	Reused                                           bool                 `json:"-"`
	Relative, Kind, Status, Encoding, Detail, SHA256 string
	Size                                             int64
	Diagnostics                                      Diagnostics
	Pattern                                          string
	Modified                                         time.Time
	ZeroBytes, Valid, Invalid, Blank, NonObjects     int
	DestroyedRecords, DamagedRecords                 int
	Rejected                                         []int `json:",omitempty"`
	CanBackup, CanInstall, CanIsolate                bool
	VerifiedIssue, Compressed                        bool
	Verification, Decision, BackupComparison         string
	PriorBackupSHA256                                string `json:",omitempty"`
	PriorBackupSize                                  int64  `json:",omitempty"`
	PriorBackupRecords                               int    `json:",omitempty"`
	DecodedBytes, RejectedBytes                      int64
	UnusualSeparators, OutsideSeparators             int
	Characters                                       []CharacterFinding `json:",omitempty"`
	Damage                                           []RecordDamage     `json:",omitempty"`
	JSON                                             *jsonAudit         `json:",omitempty"`
}
type ScanResult struct {
	Version, Root string
	At            time.Time
	Findings      []Finding
	Warnings      []string
}
type Generated struct {
	Relative, SourceHash, Output, OutputHash string
	Valid, Invalid                           int
	OutputBytes                              int64
}
type Entry struct {
	Relative, Backup, Quarantine, Recovered, SHA256, Error, Note, BackupSHA256 string
	Rejected                                                                   []int `json:",omitempty"`
}
type Preservation struct {
	Folder    string
	Entries   []Entry
	Generated []Generated
	Errors    int
}

var yearRE = regexp.MustCompile(`^[0-9]{4}$`)
var dayRE = regexp.MustCompile(`^[0-9]{2}$`)

func rolloutName(s string) bool {
	s = strings.ToLower(s)
	if strings.HasSuffix(s, ".jsonl.zst") {
		s = strings.TrimSuffix(s, ".zst")
	}
	return strings.HasPrefix(s, "rollout-") && strings.HasSuffix(s, ".jsonl") && len(s) > len("rollout-.jsonl")
}

func classify(rel string) string {
	if filepath.IsAbs(rel) || filepath.Clean(rel) != rel || rel == "." {
		return ""
	}
	p := strings.Split(filepath.ToSlash(rel), "/")
	if len(p) == 1 {
		switch strings.ToLower(p[0]) {
		case "config.toml":
			return "TOML"
		case "history.jsonl", "session_index.jsonl":
			return "JSONL"
		}
	}
	if len(p) == 2 && strings.EqualFold(p[0], "archived_sessions") && rolloutName(p[1]) {
		return "ROLLOUT"
	}
	if len(p) == 5 && strings.EqualFold(p[0], "sessions") && yearRE.MatchString(p[1]) && dayRE.MatchString(p[2]) && dayRE.MatchString(p[3]) && rolloutName(p[4]) {
		return "ROLLOUT"
	}
	return ""
}
func canonical(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("Choose a folder first")
	}
	return filepath.Abs(filepath.Clean(p))
}
func within(p, root string) bool {
	r, e := filepath.Rel(root, p)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}
func safeExisting(p string, wantDir bool) (os.FileInfo, error) {
	p, e := canonical(p)
	if e != nil {
		return nil, e
	}
	first := true
	var original os.FileInfo
	for {
		st, e := os.Lstat(p)
		if e != nil {
			return nil, e
		}
		if isLink(p, st) {
			return nil, fmt.Errorf("Linked/reparse path refused: %s", p)
		}
		if first {
			original = st
			if wantDir && !st.IsDir() || !wantDir && !st.Mode().IsRegular() {
				return nil, fmt.Errorf("Unexpected file type: %s", p)
			}
			first = false
		} else if !st.IsDir() {
			return nil, fmt.Errorf("Not a directory: %s", p)
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return original, nil
}
func safeRoot(p string) (string, error) {
	r, e := canonical(p)
	if e != nil {
		return "", e
	}
	if filepath.Dir(r) == r {
		return "", errors.New("Choose the Codex data directory, not an entire drive")
	}
	_, e = safeExisting(r, true)
	return r, e
}
func safeOutput(out, root string) (string, error) {
	p, e := safeRoot(out)
	if e != nil {
		return "", e
	}
	if copyRoot := protectedCopy.Load(); copyRoot != nil {
		if err := checkSeparation(root, p, *copyRoot); err != nil {
			return "", err
		}
	}
	return guardedDestination(p, root)
}
func guardedDestination(p, root string) (string, error) {
	if within(p, root) {
		return "", errors.New("Output must be outside the scanned Codex folder")
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if strings.EqualFold(part, ".codex") {
			return "", errors.New("Output cannot be inside a .codex directory")
		}
	}
	if home := os.Getenv("CODEX_HOME"); home != "" && filepath.IsAbs(home) {
		if h, err := canonical(home); err == nil && within(p, h) {
			return "", errors.New("Output cannot be inside CODEX_HOME")
		}
	}
	return p, nil
}
func statePath(root, rel string) (string, os.FileInfo, error) {
	if classify(rel) == "" {
		return "", nil, errors.New("Not an allowlisted Codex state path")
	}
	p := filepath.Join(root, rel)
	if !within(p, root) {
		return "", nil, errors.New("Outside Codex root")
	}
	st, e := safeExisting(p, false)
	return p, st, e
}
func enumerate(root string) ([]string, []string) {
	return enumerateContext(context.Background(), root)
}
func enumerateContext(ctx context.Context, root string) ([]string, []string) {
	return discoverState(ctx, root, nil)
}
func discoverState(ctx context.Context, root string, found func(string)) ([]string, []string) {
	var out, warn []string
	add := func(rel string) {
		if ctx.Err() != nil {
			return
		}
		_, _, e := statePath(root, rel)
		if e == nil {
			out = append(out, rel)
			if found != nil {
				found(rel)
			}
		} else if !os.IsNotExist(e) {
			warn = append(warn, rel+": "+e.Error())
		}
	}
	for _, n := range []string{"config.toml", "history.jsonl", "session_index.jsonl"} {
		add(n)
	}
	dirs := func(rel string) []os.DirEntry {
		if ctx.Err() != nil {
			return nil
		}
		p := filepath.Join(root, rel)
		if _, e := safeExisting(p, true); e != nil {
			if !os.IsNotExist(e) {
				warn = append(warn, rel+": "+e.Error())
			}
			return nil
		}
		d, e := os.ReadDir(p)
		if e != nil {
			warn = append(warn, rel+": "+e.Error())
			return nil
		}
		return d
	}
	rolls := func(rel string) {
		for _, d := range dirs(rel) {
			if ctx.Err() != nil {
				return
			}
			if !d.IsDir() && rolloutName(d.Name()) {
				add(filepath.Join(rel, d.Name()))
			}
		}
	}
	for _, y := range dirs("sessions") {
		if ctx.Err() != nil {
			break
		}
		if !y.IsDir() || !yearRE.MatchString(y.Name()) {
			continue
		}
		yp := filepath.Join("sessions", y.Name())
		for _, m := range dirs(yp) {
			if ctx.Err() != nil {
				break
			}
			if !m.IsDir() || !dayRE.MatchString(m.Name()) {
				continue
			}
			mp := filepath.Join(yp, m.Name())
			for _, d := range dirs(mp) {
				if ctx.Err() != nil {
					break
				}
				if d.IsDir() && dayRE.MatchString(d.Name()) {
					rolls(filepath.Join(mp, d.Name()))
				}
			}
		}
	}
	rolls("archived_sessions")
	return out, warn
}
func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func mediaHeader(b []byte) bool {
	for _, sig := range [][]byte{[]byte("%PDF-"), {0x89, 'P', 'N', 'G', 13, 10, 26, 10}, {0xff, 0xd8, 0xff}, []byte("GIF87a"), []byte("GIF89a"), []byte("RIFF"), []byte("ID3"), []byte("fLaC"), []byte("OggS"), []byte("PK\x03\x04"), []byte("\x1a\x45\xdf\xa3"), []byte("SQLite format 3\x00"), []byte("8BPS"), []byte("MZ")} {
		if bytes.HasPrefix(b, sig) {
			return true
		}
	}
	return len(b) >= 8 && string(b[4:8]) == "ftyp"
}

var errBinary = errors.New("Recognized non-state/binary signature at an allowlisted name; contents not processed or backed up")

// Read only recognized state paths. A prefix check stops on obvious mislabeled binary files.
func readState(root, rel string) ([]byte, error) {
	p, st, e := statePath(root, rel)
	if e != nil {
		return nil, e
	}
	if st.Size() > maxFile {
		return nil, fmt.Errorf("File exceeds %d MiB; no content read. Copy manually if needed", maxFile>>20)
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !identityMatches(p, a) || st.Size() != a.Size() || !st.ModTime().Equal(a.ModTime()) {
		return nil, errors.New("File identity changed")
	}
	prefix := make([]byte, 32)
	n, e := io.ReadFull(f, prefix)
	if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
		return nil, e
	}
	prefix = prefix[:n]
	if mediaHeader(prefix) {
		return nil, errBinary
	}
	rest, e := io.ReadAll(io.LimitReader(f, maxFile+1-int64(n)))
	if e != nil {
		return nil, e
	}
	b := append(prefix, rest...)
	z, e := f.Stat()
	if e != nil {
		return nil, e
	}
	_, final, e := statePath(root, rel)
	if e != nil {
		return nil, e
	}
	if len(b) > maxFile || int64(len(b)) != a.Size() || z.Size() != a.Size() || !a.ModTime().Equal(z.ModTime()) || !identityMatches(p, a) || !z.ModTime().Equal(final.ModTime()) || z.Size() != final.Size() {
		return nil, errors.New("File changed while reading; close Codex and rescan")
	}
	return b, nil
}
func decode16(b []byte, order binary.ByteOrder) ([]byte, error) {
	if len(b)%2 != 0 {
		return nil, errors.New("Incomplete UTF-16 code unit")
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[i*2:])
	}
	for i := 0; i < len(u); i++ {
		if u[i] >= 0xd800 && u[i] <= 0xdbff {
			if i+1 >= len(u) || u[i+1] < 0xdc00 || u[i+1] > 0xdfff {
				return nil, errors.New("Invalid UTF-16 surrogate")
			}
			i++
		} else if u[i] >= 0xdc00 && u[i] <= 0xdfff {
			return nil, errors.New("Invalid UTF-16 surrogate")
		}
	}
	return []byte(string(utf16.Decode(u))), nil
}
func decode32(b []byte, order binary.ByteOrder) ([]byte, error) {
	if len(b)%4 != 0 {
		return nil, errors.New("Incomplete UTF-32 code unit")
	}
	out := make([]byte, 0, len(b)/4)
	for i := 0; i < len(b); i += 4 {
		c := order.Uint32(b[i : i+4])
		if c > utf8.MaxRune || (c >= 0xd800 && c <= 0xdfff) {
			return nil, errors.New("Invalid UTF-32 code point")
		}
		out = utf8.AppendRune(out, rune(c))
	}
	return out, nil
}
func decode(b []byte) ([]byte, string, error) {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xfe, 0, 0}):
		v, e := decode32(b[4:], binary.LittleEndian)
		return v, "UTF-32 LE (BOM; may be UTF-16 with leading NUL)", e
	case bytes.HasPrefix(b, []byte{0, 0, 0xfe, 0xff}):
		v, e := decode32(b[4:], binary.BigEndian)
		return v, "UTF-32 BE", e
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		return b[3:], "UTF-8 BOM", nil
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		v, e := decode16(b[2:], binary.LittleEndian)
		return v, "UTF-16 LE", e
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		v, e := decode16(b[2:], binary.BigEndian)
		return v, "UTF-16 BE", e
	}
	// Strong alternating-zero pattern without BOM is ambiguous. Never offer live changes on this basis.
	if len(b) >= 8 && len(b)%2 == 0 {
		even, odd := 0, 0
		for i, v := range b {
			if v == 0 {
				if i%2 == 0 {
					even++
				} else {
					odd++
				}
			}
		}
		pairs := len(b) / 2
		if odd*5 >= pairs*3 && even*10 <= pairs {
			v, e := decode16(b, binary.LittleEndian)
			if e == nil && bytes.IndexByte(v, 0) < 0 {
				return v, "Possible UTF-16 LE (no BOM)", nil
			}
		}
		if even*5 >= pairs*3 && odd*10 <= pairs {
			v, e := decode16(b, binary.BigEndian)
			if e == nil && bytes.IndexByte(v, 0) < 0 {
				return v, "Possible UTF-16 BE (no BOM)", nil
			}
		}
	}
	return b, "UTF-8", nil
}

type records struct {
	audit                             *jsonAudit
	valid, invalid, blank, nonObjects int
	rejected                          []int
	recovered                         []byte
}

func parseRecords(b []byte, collect bool) records {
	r := records{audit: &jsonAudit{Lines: true}}
	total := len(b)
	line := 0
	for len(b) > 0 {
		line++
		offset := total - len(b)
		i := bytes.IndexByte(b, '\n')
		var raw []byte
		if i < 0 {
			raw = b
			b = nil
		} else {
			raw = b[:i]
			b = b[i+1:]
		}
		raw = bytes.TrimSuffix(raw, []byte{'\r'})
		valid := r.audit.add(raw, int64(line), int64(offset), false)
		t := bytes.Trim(raw, " \t\r")
		if len(t) == 0 {
			r.blank++
			continue
		}
		if !valid {
			r.invalid++
			if len(r.rejected) < 10000 {
				r.rejected = append(r.rejected, line)
			}
			continue
		}
		r.valid++
		if t[0] != '{' {
			r.nonObjects++
		}
		if collect {
			r.recovered = append(r.recovered, raw...)
			r.recovered = append(r.recovered, '\n')
		}
	}
	return r
}

func inspectBytes(rel string, b []byte) Finding {
	f := inspectBytesCore(rel, b)
	if f.Kind == "TOML" {
		if why := foreignText(b, f.Kind); why != "" && f.Encoding == "UTF-8" {
			f.hold(why)
		} else {
			validateConfig(&f, b)
		}
	} else if f.Status == healthy {
		if why := checkLogBytes(rel, b); why != "" {
			f.hold("JSON parsed. " + why + " Compare a compatible backup.")
		}
	}
	f.guardEvidence()
	f.Assessment = fileLabel(f)
	return f
}
func inspectBytesCore(rel string, b []byte) Finding {
	f := Finding{Relative: rel, Kind: classify(rel), Status: healthy, Size: int64(len(b)), Encoding: "UTF-8", SHA256: hash(b), CanBackup: true}
	f.Diagnostics = rawDiagnostics(b)
	f.ZeroBytes = bytes.Count(b, []byte{0})
	f.Pattern = "content present"
	if len(b) == 0 {
		f.Diagnostics.analyzeText(b)
		f.Pattern = "zero-byte file"
		if f.Kind == "ROLLOUT" {
			f.Status = backupNeeded
			f.Detail = "Empty rollout: no records to recover; check earlier backup"
		} else {
			f.Status = review
			f.Detail = "Empty state file can be intentional. No repair recommended; check whether content is missing"
		}
		return f
	}
	if f.ZeroBytes == len(b) {
		f.Diagnostics.analyzeText(b)
		f.Pattern = "all raw bytes zero"
		f.Status = backupNeeded
		f.Detail = "All bytes read as zero. Compare an earlier backup. The cause and original contents cannot be determined."
		f.CanIsolate = f.Kind == "TOML" || f.Kind == "ROLLOUT"
		return f
	}
	body, enc, e := decode(b)
	f.Encoding = enc
	if e != nil {
		f.Status = review
		f.Pattern = "encoding review"
		f.Detail = e.Error() + "; no automatic recovery"
		return f
	}
	ambiguous := strings.HasPrefix(enc, "Possible") || strings.Contains(enc, "may be UTF-16")
	f.Diagnostics.analyzeText(body)
	f.Pattern = f.Diagnostics.category()
	d := f.Diagnostics
	// For padding-only files, there is no original record to salvage. A blank
	// config/history/index can be legitimate; never isolate based on whitespace.
	if ambiguous && (d.NullOnly || d.NullAndWhitespaceOnly || d.WhitespaceOnly || d.TextCharacters == 0 || d.InvisibleOnly) {
		f.Status = review
		f.Detail = "Encoding is ambiguous; cannot establish whether padding or encoding zeros are intentional. Inspect earlier backup. No automatic recovery or live changes"
		return f
	}
	if d.NullOnly || d.NullAndWhitespaceOnly {
		f.Status = backupNeeded
		f.Detail = "Decoded text contains only NUL and/or whitespace padding. No original records or settings remain in these bytes; use an earlier backup."
		f.CanIsolate = enc == "UTF-8" && (f.Kind == "TOML" || f.Kind == "ROLLOUT")
		if f.Kind != "TOML" {
			r := parseRecords(body, false)
			f.Invalid = r.invalid
			f.Blank = r.blank
			f.Rejected = r.rejected
		}
		return f
	}
	if d.WhitespaceOnly || d.TextCharacters == 0 || d.InvisibleOnly {
		if f.Kind != "TOML" {
			r := parseRecords(body, false)
			f.Blank = r.blank
			f.Invalid = r.invalid
			f.Rejected = r.rejected
		}
		f.Status = review
		f.Detail = "No substantive content (" + f.Pattern + "). Blank state/configuration may be intentional; compare with a known-good backup. No automatic repair or isolation."
		if f.Kind == "ROLLOUT" && !d.InvisibleOnly {
			f.Status = backupNeeded
			f.Detail = "Rollout contains no substantive records (" + f.Pattern + "). Nothing to salvage; check an earlier backup. No live isolation based solely on whitespace."
		}
		return f
	}
	if f.Kind == "TOML" {
		f.Status = review
		if !ambiguous && (bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body)) {
			f.Status = backupNeeded
			f.Detail = "Raw NUL or invalid text encoding in config; do not strip bytes. Restore a known-good backup"
			f.CanIsolate = enc == "UTF-8"
			return f
		}
		if ambiguous || enc != "UTF-8" {
			f.Detail = "Nonstandard or ambiguous configuration encoding. No automatic repair or rolling backup."
			return f
		}
		result := parseTOML(body)
		f.Detail = result.detail()
		if result.State == "valid" && len(result.Shape) > 0 {
			f.Status = healthy
		}
		// Syntax errors alone may be ordinary edits. Never isolate or rewrite a config based on parser errors.
		return f
	}
	r := parseRecords(body, false)
	f.JSON = r.audit
	f.Valid = r.valid
	f.Invalid = r.invalid
	f.Blank = r.blank
	f.NonObjects = r.nonObjects
	f.Rejected = r.rejected
	switch {
	case ambiguous:
		f.Status = review
		f.Detail = "Possible BOM-less UTF-16; encoding is ambiguous. No automatic recovery or live changes"
	case r.invalid > 0 && r.valid > 0:
		f.Status = partial
		f.Detail = fmt.Sprintf("%d intact JSON records; %d invalid records require an earlier backup. No damaged bytes reconstructed", r.valid, r.invalid)
		f.CanInstall = f.Kind == "ROLLOUT" && enc == "UTF-8" && r.nonObjects == 0
		f.CanIsolate = f.Kind == "ROLLOUT" && enc == "UTF-8"
	case r.invalid > 0:
		f.Status = backupNeeded
		f.Detail = "No intact JSON records. Earlier backup required"
		f.CanIsolate = f.Kind == "ROLLOUT" && enc == "UTF-8"
	case r.valid == 0:
		f.Status = review
		f.Detail = "No nonblank records; may be intentional. No repair recommended"
	case r.blank > 0:
		f.Status = review
		f.Detail = "Valid JSON records with blank lines; may be intentional, but not eligible to replace a validated backup automatically"
	case r.nonObjects > 0:
		f.Status = review
		f.Detail = "Valid JSON values (including literal null) but not all are objects. Codex record schema not verified; no live repair"
	default:
		f.Detail = "All nonblank records are valid JSON. No repair recommended"
		if enc != "UTF-8" {
			f.Status = review
			f.Detail += ". Nonstandard encoding for JSONL; do not rewrite automatically"
		}
	}
	f.guardJSON()
	if (strings.Contains(enc, "UTF-16") || strings.Contains(enc, "UTF-32")) && f.ZeroBytes > 0 {
		f.Detail += ". Raw encoding zero bytes alone do not indicate corruption"
	}
	return f
}
func scan(root string, progress func(string, int, int)) (ScanResult, error) {
	return scanContext(context.Background(), root, progress)
}
func scanContext(ctx context.Context, root string, progress func(string, int, int)) (ScanResult, error) {
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}
	r, e := safeRoot(root)
	if e != nil {
		return ScanResult{}, e
	}
	res := ScanResult{Version: version, Root: r, At: time.Now(), Findings: []Finding{}}
	files, warnings := enumerateContext(ctx, r)
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}
	res.Warnings = warnings
	for i, rel := range files {
		if err := ctx.Err(); err != nil {
			return ScanResult{}, err
		}
		if progress != nil {
			progress(rel, i+1, len(files))
		}
		if err := ctx.Err(); err != nil {
			return ScanResult{}, err
		}
		f := inspectState(ctx, r, rel, func(done, total int64) {
			if progress != nil {
				progress(fmt.Sprintf("%s | %.1f / %.1f MiB", rel, float64(done)/1048576, float64(total)/1048576), i+1, len(files))
			}
		})
		if ctx.Err() != nil {
			return ScanResult{}, ctx.Err()
		}
		res.Findings = append(res.Findings, f)
	}
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}
	return res, nil
}

// Create directories only after checking all existing ancestors for links.
func safeMkdir(p string) error {
	if _, e := safeExisting(p, true); e == nil {
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	parent := filepath.Dir(p)
	if parent == p {
		return errors.New("Invalid output directory")
	}
	if e := safeMkdir(parent); e != nil {
		return e
	}
	if e := os.Mkdir(p, 0700); e != nil && !os.IsExist(e) {
		return e
	}
	_, e := safeExisting(p, true)
	return e
}
func writeNew(p string, b []byte) error {
	if e := safeMkdir(filepath.Dir(p)); e != nil {
		return e
	}
	if _, e := safeExisting(filepath.Dir(p), true); e != nil {
		return e
	}
	f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return nil
}
func verifiedWrite(p string, b []byte) error {
	if e := writeNew(p, b); e != nil {
		return e
	}
	if _, e := safeExisting(p, false); e != nil {
		return e
	}
	v, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	if hash(v) != hash(b) {
		return errors.New("Backup verification failed")
	}
	return nil
}
func jsonNew(p string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return writeNew(p, append(b, '\n'))
}
func newWork(out, root, kind string) (string, error) {
	if kind == "Repairs" {
		return createRun(out, root, kind)
	}
	p, e := safeOutput(out, root)
	if e != nil {
		return "", e
	}
	return os.MkdirTemp(p, "CodexRecovery-"+kind+"-"+time.Now().Format("20060102-150405")+"-")
}
func preserve(s ScanResult, out string, all bool, progress func(string, int, int)) (Preservation, error) {
	return preserveRolling(s, out, all, progress)
}
func writeLatestManifest(p string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	old, e := existingBytes(p)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	return atomicStore(p, append(b, '\n'), old, e == nil)
}
func saveReport(s ScanResult, out string) (string, error) {
	d, e := storeRoot(out, s.Root)
	if e != nil {
		return "", e
	}
	unlock, e := storeLock(d)
	if e != nil {
		return "", e
	}
	defer unlock()
	p := filepath.Join(d, "scan-report.json")
	return p, writeLatestManifest(p, s)
}
func prepareLive(s ScanResult, f Finding, g *Generated, out, action, typed string, closed bool) (string, []byte, []byte, error) {
	if !closed || typed != action || (action != "REPLACE" && action != "ISOLATE" && action != "RESTORE") || !f.VerifiedIssue || reviewBlocks(f) {
		return "", nil, nil, errors.New("Explicit confirmation and verified issue required")
	}
	store, e := storeRoot(out, s.Root)
	if e != nil {
		return "", nil, nil, e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return "", nil, nil, e
	}
	defer unlock()
	return prepareLiveLocked(s, f, g, store, action, typed, closed)
}

// Caller holds the external store lock through preparation and the actual mutation.
func prepareLiveLocked(s ScanResult, f Finding, g *Generated, store, action, typed string, closed bool) (string, []byte, []byte, error) {
	if !f.VerifiedIssue || f.Decision == "PASSED" || f.Decision == "DEFERRED" {
		return "", nil, nil, errors.New("Issue not verified or manually deferred/passed; re-verify before live operations")
	}
	if !closed || typed != action || (action != "REPLACE" && action != "ISOLATE" && action != "RESTORE") {
		return "", nil, nil, errors.New("Explicit confirmation and closed-Codex acknowledgement required")
	}
	if action == "RESTORE" && (f.Size > maxFile || compressed(f.Relative) || f.Encoding != "UTF-8" || (f.Kind != "ROLLOUT" && f.Kind != "TOML")) {
		return "", nil, nil, errors.New("Live restore is restricted to small, verified UTF-8 config or rollout files")
	}
	if action == "REPLACE" && (!f.CanInstall || g == nil || g.Relative != f.Relative || g.SourceHash != f.SHA256) {
		return "", nil, nil, errors.New("Select an eligible rollout recovered in this scan")
	}
	if action == "ISOLATE" && !f.CanIsolate {
		return "", nil, nil, errors.New("Only confidently damaged config or rollout can be isolated")
	}
	b, e := readState(s.Root, f.Relative)
	if e != nil {
		return "", nil, nil, e
	}
	if hash(b) != f.SHA256 {
		return "", nil, nil, errors.New("Source changed since scan; rescan")
	}
	current := inspectState(context.Background(), s.Root, f.Relative, nil)
	if !current.VerifiedIssue || !sameVerdict(f, current) {
		return "", nil, nil, errors.New("Independent verification failed; no live change")
	}
	if action == "REPLACE" && !current.CanInstall || action == "ISOLATE" && !current.CanIsolate {
		return "", nil, nil, errors.New("Source no longer qualifies for live operation")
	}
	var replacement []byte
	if action == "RESTORE" {
		if f.PriorBackupSHA256 == "" {
			return "", nil, nil, errors.New("No previewed validated backup; rescan to preview the exact copy")
		}
		priorRoot := filepath.Join(store, "backup")
		prior := inspectState(context.Background(), priorRoot, f.Relative, nil)
		if !streamTrusted(prior) || prior.Size > maxFile || prior.SHA256 != f.PriorBackupSHA256 || prior.Size != f.PriorBackupSize || prior.Valid != f.PriorBackupRecords {
			return "", nil, nil, errors.New("Backup changed or is not an eligible validated copy; rescan to review it again")
		}
		replacement, e = readState(priorRoot, f.Relative)
		if e != nil || hash(replacement) != prior.SHA256 || !trustedBackup(f.Relative, replacement) {
			return "", nil, nil, errors.New("Backup changed or validation failed")
		}
	}
	if action == "REPLACE" {
		if within(g.Output, s.Root) {
			return "", nil, nil, errors.New("Recovered file must be outside Codex")
		}
		st, e := safeExisting(g.Output, false)
		if e != nil {
			return "", nil, nil, e
		}
		if st.Size() > maxFile {
			return "", nil, nil, errors.New("Recovered file exceeds limit")
		}

		replacement, e = os.ReadFile(g.Output)
		if e != nil {
			return "", nil, nil, e
		}
		if hash(replacement) != g.OutputHash || !bytes.Equal(replacement, parseRecords(b, true).recovered) {
			return "", nil, nil, errors.New("Recovered output changed; regenerate")
		}
		r := parseRecords(replacement, false)
		if r.invalid != 0 || r.nonObjects != 0 || r.valid != g.Valid || r.valid == 0 {
			return "", nil, nil, errors.New("Recovered file no longer qualifies")
		}
	}
	decisions, e := readDecisions(store)
	if e != nil {
		return "", nil, nil, e
	}
	if v, ok := decisions[f.Relative]; ok && v.SHA256 == f.SHA256 && (v.Decision == "PASSED" || v.Decision == "DEFERRED") {
		return "", nil, nil, errors.New("Stored manual review blocks live action")
	}
	dir := filepath.Join(store, "pre-live", f.Relative, f.SHA256)
	if e = safeMkdir(dir); e != nil {
		return "", nil, nil, e
	}
	dst := filepath.Join(dir, "original", f.Relative)
	if e := dedupCopy(dst, b); e != nil {
		return dir, nil, nil, e
	}
	e = writeLatestManifest(filepath.Join(dir, "manifest.json"), struct{ Action, Target, Backup, SHA256, State string }{action, filepath.Join(s.Root, f.Relative), dst, f.SHA256, "Verified original preserved; live operation not yet recorded"})
	if e != nil {
		return dir, nil, nil, e
	}
	return dir, b, replacement, nil
}
func applyLive(s ScanResult, f Finding, g *Generated, out, action, typed string, closed bool) (string, error) {
	if e := checkCodexClosed(); e != nil {
		return "", e
	}
	if !closed || typed != action || (action != "REPLACE" && action != "ISOLATE" && action != "RESTORE") || !f.VerifiedIssue || reviewBlocks(f) {
		return "", errors.New("Explicit confirmation and verified issue required")
	}
	store, e := storeRoot(out, s.Root)
	if e != nil {
		return "", e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return "", e
	}
	defer unlock()
	dir, original, replacement, e := prepareLiveLocked(s, f, g, store, action, typed, closed)
	if e != nil {
		return dir, e
	}
	p, _, e := statePath(s.Root, f.Relative)
	if e != nil {
		return dir, e
	}
	if e := checkCodexClosed(); e != nil {
		return dir, e
	}
	local, e := checkedLiveChange(p, s.Root, out, f.Relative, action, original, replacement)
	if e != nil {
		return dir, fmt.Errorf("Live operation failed; verified external backup at %s. %w", dir, e)
	}
	msg := fmt.Sprintf("%s complete. Original retained at %s and %s", action, local, dir)
	if e := writeLatestManifest(filepath.Join(dir, "completed.json"), map[string]string{"action": action, "localOriginal": local, "externalBackup": dir}); e != nil {
		msg += ". Completion log could not be written: " + e.Error()
	}
	return msg, nil
}
