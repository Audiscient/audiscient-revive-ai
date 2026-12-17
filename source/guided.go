package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"codexrecovery.local/app/internal/zstd"
)

// Guided mode uses the existing scan/backup engine. It adds a bounded, previewed
// installation transaction, including Zstandard containers, and never invokes a shell.
type EarlierCopy struct {
	Path, SHA256, Note string
	Records            int
	Size               int64
	Eligible           bool
}
type CopySearch struct {
	Copies           []EarlierCopy
	Checked, Skipped int
	Incomplete       bool
}
type GuidedPlan struct {
	Root, Relative, SourceHash, OutputRoot, Store, Original, Export, Prepared, PreparedHash, Mode, Note string
	Candidate                                                                                           EarlierCopy
	Valid, Missing, Restored, Records                                                                   int
	RejectedBytes, Size                                                                                 int64
	Installable                                                                                         bool
}

var sessionIDRE = regexp.MustCompile(`(?i)-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl(?:\.zst)?$`)

func sessionID(name string) string {
	if !rolloutName(name) {
		return ""
	}
	m := sessionIDRE.FindStringSubmatch(name)
	if len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}
func matchCopyName(rel, name string) bool {
	a, b := filepath.Base(rel), filepath.Base(name)
	if id := sessionID(a); id != "" {
		return sessionID(b) == id
	}
	return rolloutName(b) && strings.EqualFold(strings.TrimSuffix(strings.ToLower(a), ".zst"), strings.TrimSuffix(strings.ToLower(b), ".zst"))
}
func eligibleGuided(f Finding) bool {
	return f.VerifiedIssue && f.SHA256 != "" && !reviewBlocks(f) && f.Decision != "DEFERRED THIS SCAN" && (f.Status == partial || f.Status == backupNeeded) && f.CanBackup
}
func readBoundedPath(path string) ([]byte, error) {
	st, e := safeExisting(path, false)
	if e != nil {
		return nil, e
	}
	if st.Size() > maxFile {
		return nil, errors.New("File exceeds 128 MiB live planning budget")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !identityMatches(path, a) || a.Size() != st.Size() || !a.ModTime().Equal(st.ModTime()) {
		return nil, errors.New("File changed before read")
	}
	prefix, e := prefixOf(f)
	if e != nil {
		return nil, e
	}
	if mediaHeader(prefix) {
		return nil, fmt.Errorf("%s %w", mismatchNote(signature(prefix)), errBinary)
	}
	b, e := io.ReadAll(io.LimitReader(f, maxFile+1))
	if e != nil {
		return nil, e
	}
	if len(b) > maxFile || int64(len(b)) != a.Size() || !unchanged(f, a) || !identityMatches(path, a) {
		return nil, errors.New("File changed during read")
	}
	return b, nil
}
func decodedLive(rel string, b []byte) ([]byte, error) {
	if mediaHeader(b) {
		return nil, errBinary
	}
	if compressed(rel) != zstdMagic(b) {
		return nil, errors.New("File extension/header mismatch")
	}
	if compressed(rel) {
		d, e := io.ReadAll(io.LimitReader(zstd.NewReader(bytes.NewReader(b)), maxFile+1))
		if e != nil {
			return nil, e
		}
		if len(d) > maxFile {
			return nil, errors.New("Decoded file exceeds 128 MiB live planning budget")
		}
		return d, nil
	}
	return b, nil
}

// A write is allowed only if every decoded byte agrees with the intended log.
func encodeCheckedLog(rel string, plain []byte) ([]byte, error) {
	if !compressed(rel) || len(plain) == 0 || len(plain) > maxFile {
		return nil, errors.New("Invalid compressed log or size")
	}
	frame := zstd.EncodeLog(plain)
	if len(frame) == 0 || len(frame) > maxFile {
		return nil, errors.New("Encoded log exceeds the repair limit")
	}
	if err := checkEncodedLog(rel, frame, plain); err != nil {
		return nil, err
	}
	return frame, nil
}
func checkEncodedLog(rel string, frame, plain []byte) error {
	decoded, err := decodedLive(rel, frame)
	if err != nil || !bytes.Equal(decoded, plain) {
		return errors.New("Zstandard round trip did not match the repaired text. Restore blocked")
	}
	return nil
}

// A standards-compliant Zstandard frame using raw blocks. This is a valid
// .zst container, not a renamed JSONL. No external executable is required.
// It deliberately prioritizes transparent recovery over compression ratio.
func rawFrame(b []byte) ([]byte, error) {
	if len(b) == 0 || len(b) > maxFile {
		return nil, errors.New("Empty or oversized replacement")
	}
	blocks := (len(b) + 131071) / 131072
	if len(b)+9+3*blocks > maxFile {
		return nil, errors.New("Encoded replacement exceeds 128 MiB live budget")
	}
	out := make([]byte, 9, 9+len(b)+3*blocks)
	copy(out, []byte{0x28, 0xb5, 0x2f, 0xfd, 0xa0})
	binary.LittleEndian.PutUint32(out[5:], uint32(len(b)))
	for len(b) > 0 {
		n := min(len(b), 131072)
		h := n << 3
		if n == len(b) {
			h |= 1
		}
		out = append(out, byte(h), byte(h>>8), byte(h>>16))
		out = append(out, b[:n]...)
		b = b[n:]
	}
	return out, nil
}
func lineFrom(b *[]byte) []byte {
	line, rest, _ := bytes.Cut(*b, []byte{'\n'})
	*b = rest
	return bytes.TrimSuffix(line, []byte{'\r'})
}
func zeroPaddingRecord(b []byte) bool {
	hasZero := false
	for _, c := range b {
		switch c {
		case 0:
			hasZero = true
		case ' ', '\t', '\r', '\n':
		default:
			return false
		}
	}
	return hasZero
}
func objectRecord(b []byte) bool {
	t := bytes.Trim(b, " \t\r")
	return len(t) > 0 && t[0] == '{' && recordValid(b, false) && recordValid(b, true)
}
func validatedReplacement(rel string, b []byte) (int, error) {
	d, e := decodedLive(rel, b)
	if e != nil {
		return 0, e
	}
	if classify(rel) == "TOML" {
		if !trustedBackup(rel, d) {
			return 0, errors.New("TOML did not pass validation")
		}
		return 0, nil
	}
	if why := checkLogBytes(rel, d); why != "" {
		return 0, errors.New(why)
	}
	n := 0
	if len(d) == 0 || bytes.HasPrefix(d, []byte{0xef, 0xbb, 0xbf}) {
		return 0, errors.New("Replacement is empty or noncanonical UTF-8")
	}
	for len(d) > 0 {
		line := lineFrom(&d)
		if len(line) > maxRecord || !objectRecord(line) {
			return 0, errors.New("Replacement contains invalid or non-object record")
		}
		n++
	}
	if n == 0 {
		return 0, errors.New("No intact records")
	}
	return n, nil
}

// Compare entire logical sequence; all readable records must be identical and
// in their original positions. Never splice based only on matching line number.
func alignedCopy(original, candidate []byte) bool {
	a, b := bytes.TrimPrefix(original, []byte{0xef, 0xbb, 0xbf}), candidate
	intact := 0
	for len(a) > 0 && len(b) > 0 {
		x, y := lineFrom(&a), lineFrom(&b)
		if recordValid(x, false) && recordValid(x, true) {
			intact++
			if !bytes.Equal(x, y) {
				return false
			}
		}
	}
	return intact > 0 && len(a) == 0 && len(b) == 0
}
func copyPayload(f Finding, path string) ([]byte, int, string, error) {
	if f.Kind == "TOML" {
		if !strings.EqualFold(filepath.Base(path), "config.toml") {
			return nil, 0, "", errors.New("Not a configuration copy")
		}
	} else if f.Kind != "ROLLOUT" || !matchCopyName(f.Relative, path) {
		return nil, 0, "", errors.New("Not an exact session identifier match")
	}
	b, e := readBoundedPath(path)
	if e != nil {
		return nil, 0, "", e
	}
	g, e := readBoundedPath(path)
	if e != nil || !bytes.Equal(b, g) {
		return nil, 0, "", errors.New("Copy changed during verification")
	}
	g = nil
	d, e := decodedLive(path, b)
	if e != nil {
		return nil, 0, "", e
	}
	name := f.Relative
	// Validate decoded payload using the target format's uncompressed name.
	if compressed(name) {
		name = name[:len(name)-4]
	}
	n, e := validatedReplacement(name, d)
	if e != nil {
		return nil, 0, "", e
	}
	return d, n, hash(b), nil
}
func candidateFor(f Finding, original []byte, path string) EarlierCopy {
	c := EarlierCopy{Path: path}
	if st, e := safeExisting(path, false); e == nil {
		c.Size = st.Size()
	}
	d, n, h, e := copyPayload(f, path)
	if e != nil {
		c.Note = "Not usable: " + e.Error()
		return c
	}
	c.SHA256 = h
	c.Records = n
	if h == f.SHA256 {
		c.Note = "Identical damaged copy"
		return c
	}
	if f.Kind == "TOML" {
		c.Eligible = true
		c.Note = "Validated prior configuration snapshot; settings may differ"
		return c
	}
	if f.Valid == 0 {
		c.Eligible = true
		c.Note = "Validated same-name session snapshot; no surviving records to compare"
		return c
	}
	if original != nil && alignedCopy(original, d) && n == f.Valid+f.Invalid+f.Blank {
		c.Eligible = true
		c.Note = "All intact records match in position; alternate copy supplies missing/invalid lines"
		return c
	}
	c.Note = "Valid earlier/divergent snapshot; cannot prove all surviving records are retained. Not eligible for guided replacement."
	return c
}
func skipCopyFolder(path string) bool {
	n := strings.ToLower(filepath.Base(path))
	switch n {
	case "uploads", "upload", "attachments", "attachment", "media", "images", "audio", "video", "generated", "outputs", "output_files", "node_modules", ".git", ".cache", "guided", "recovered", "quarantine", "pre-live", "$recycle.bin", "system volume information", "windows", "program files", "program files (x86)":
		return true
	}
	return false
}

// Only filename/dir metadata is enumerated. Contents are opened only for exact
// session-ID matches with recognized rollout extensions; never media or uploads.
func findEarlier(ctx context.Context, s ScanResult, f Finding, out string, extra []string, deep bool, progress func(string, int, int)) CopySearch {
	result := CopySearch{}
	var original []byte
	if f.Size <= maxFile && (f.DecodedBytes <= maxFile || f.DecodedBytes == 0) {
		if b, e := readState(s.Root, f.Relative); e == nil && hash(b) == f.SHA256 {
			original, _ = decodedLive(f.Relative, b)
		}
	}
	source := filepath.Join(s.Root, f.Relative)
	seen := map[string]bool{rootKey(source): true}
	add := func(p string) {
		if ctx.Err() != nil || len(result.Copies) >= 100 {
			result.Incomplete = true
			return
		}
		p, e := canonical(p)
		if e != nil {
			return
		}
		key := rootKey(p)
		if seen[key] {
			return
		}
		seen[key] = true
		st, e := safeExisting(p, false)
		if os.IsNotExist(e) {
			return
		}
		if e != nil {
			result.Skipped++
			return
		}
		_ = st
		if f.Kind == "ROLLOUT" && !matchCopyName(f.Relative, p) {
			return
		}
		result.Copies = append(result.Copies, candidateFor(f, original, p))
	}
	// The managed rolling backup has priority, even for config.toml.
	if d, e := existingStore(out, s.Root); e == nil {
		add(filepath.Join(d, "backup", f.Relative))
		if f.Kind == "ROLLOUT" {
			other := f.Relative + ".zst"
			if compressed(f.Relative) {
				other = f.Relative[:len(f.Relative)-4]
			}
			add(filepath.Join(d, "backup", other))
		}
	}
	if f.Kind != "ROLLOUT" {
		return result
	}
	home, _ := os.UserHomeDir()
	roots := []string{s.Root, out}
	if home != "" {
		roots = append(roots, filepath.Join(home, "Documents"), filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads"))
	}
	roots = append(roots, extra...)
	if deep {
		roots = append(roots, discoveryVolumes()...)
	}
	visited := map[string]bool{}
	for _, base := range roots {
		if ctx.Err() != nil || result.Checked >= 200000 || len(result.Copies) >= 100 {
			result.Incomplete = true
			break
		}
		p, e := canonical(base)
		if e != nil {
			continue
		}
		if _, e = safeExisting(p, true); e != nil {
			if !os.IsNotExist(e) {
				result.Skipped++
			}
			continue
		}
		// Explicitly selected search folders must not be under media/upload trees.
		denied := false
		for q := p; filepath.Dir(q) != q; q = filepath.Dir(q) {
			if skipCopyFolder(q) {
				denied = true
				break
			}
		}
		if denied {
			result.Skipped++
			continue
		}
		_ = filepath.WalkDir(p, func(path string, de fs.DirEntry, e error) error {
			if ctx.Err() != nil || result.Checked >= 200000 || len(result.Copies) >= 100 {
				result.Incomplete = true
				return fs.SkipAll
			}
			if e != nil {
				result.Skipped++
				return nil
			}
			if de.IsDir() {
				key := rootKey(path)
				if visited[key] {
					return fs.SkipDir
				}
				visited[key] = true
				if path != p && skipCopyFolder(path) {
					return fs.SkipDir
				}
				st, e := de.Info()
				if e != nil || isLink(path, st) {
					result.Skipped++
					return fs.SkipDir
				}
				result.Checked++
				if progress != nil && result.Checked%250 == 0 {
					progress(path, result.Checked, 0)
				}
				return nil
			}
			if matchCopyName(f.Relative, de.Name()) {
				add(path)
			}
			return nil
		})
	}
	if ctx.Err() != nil {
		result.Incomplete = true
	}
	return result
}
func guidedSibling(root, rel string) error {
	if classify(rel) != "ROLLOUT" {
		return nil
	}
	other := rel + ".zst"
	if compressed(rel) {
		other = rel[:len(rel)-4]
	}
	// Codex can prefer the plain sibling. Refuse to decide which copy is active.
	if _, e := os.Lstat(filepath.Join(root, other)); !os.IsNotExist(e) {
		return errors.New("A plain/compressed sibling exists or cannot be checked. Live replacement blocked; review both copies first")
	}
	return nil
}
func checkGuidedSource(s ScanResult, f Finding) (Finding, error) {
	if !eligibleGuided(f) {
		return Finding{}, errors.New("Select an independently verified issue; pass/defer blocks recovery")
	}
	g := inspectState(context.Background(), s.Root, f.Relative, nil)
	if !eligibleGuided(g) || !sameVerdict(f, g) {
		return g, errors.New("Source changed or verification disagreed; rescan")
	}
	return g, nil
}
func prepareGuided(s ScanResult, f Finding, out string, c *EarlierCopy, progress func(string, int, int)) (GuidedPlan, error) {
	p := GuidedPlan{Root: s.Root, Relative: f.Relative, SourceHash: f.SHA256, OutputRoot: out, Valid: f.Valid, Missing: f.Invalid, RejectedBytes: f.RejectedBytes}
	fresh, e := checkGuidedSource(s, f)
	if e != nil {
		return p, e
	}
	s.Findings = []Finding{f}
	mode := "quarantine"
	if fresh.Status == partial && fresh.Kind != "TOML" && fresh.NonObjects == 0 && streamUTF8(fresh.Encoding) {
		mode = "recover"
	}
	copies, e := preserveMode(s, out, mode, progress)
	p.Store = copies.Folder
	if e != nil {
		return p, e
	}
	if copies.Errors != 0 || len(copies.Entries) != 1 {
		return p, fmt.Errorf("Preservation failed: %+v", copies.Entries)
	}
	p.Original = copies.Entries[0].Quarantine
	if len(copies.Generated) == 1 {
		p.Export = copies.Generated[0].Output
	}
	p.Note = "Original preserved externally. No live files changed."
	if f.Kind != "ROLLOUT" && f.Kind != "TOML" {
		p.Note += " Index/history recovery is export-only."
		return p, nil
	}
	if f.NonObjects > 0 {
		p.Note += " Non-object JSON values require manual investigation; no live replacement."
		return p, nil
	}
	if f.Size > maxFile || f.DecodedBytes > maxFile {
		p.Note += " Large files are supported for scan and external export only; live replacement exceeds safety budget."
		return p, nil
	}
	if e := guidedSibling(s.Root, f.Relative); e != nil {
		p.Note += " " + e.Error()
		return p, nil
	}
	b, e := readState(s.Root, f.Relative)
	if e != nil || hash(b) != f.SHA256 {
		return p, errors.New("Source changed after preservation")
	}
	var replacement []byte
	if c != nil {
		if !c.Eligible || c.SHA256 == "" {
			return p, errors.New("Earlier copy was not approved as eligible")
		}
		if rootKey(c.Path) == rootKey(filepath.Join(s.Root, f.Relative)) {
			return p, errors.New("Earlier copy is the live file")
		}
		if f.Kind == "TOML" {
			if rootKey(c.Path) != rootKey(filepath.Join(p.Store, "backup", f.Relative)) {
				return p, errors.New("Configuration restoration requires the managed backup")
			}
		}
		d, n, h, e := copyPayload(f, c.Path)
		if e != nil || h != c.SHA256 || n != c.Records {
			return p, errors.New("Earlier copy changed or failed validation")
		}
		if f.Kind == "ROLLOUT" && f.Valid > 0 {
			orig, e := decodedLive(f.Relative, b)
			if e != nil || !alignedCopy(orig, d) || n != f.Valid+f.Invalid+f.Blank {
				return p, errors.New("Earlier copy does not retain all intact records in place")
			}
			p.Restored = f.Invalid
		}
		replacement = d
		p.Mode = "Earlier validated copy"
		p.Candidate = *c
		p.Note += " Earlier snapshot selected; exact historical completeness cannot be guaranteed."
	} else if p.Export != "" {
		if f.Kind != "ROLLOUT" || !streamUTF8(f.Encoding) {
			return p, nil
		}
		g := copies.Generated[0]
		replacement, e = readBoundedPath(g.Output)
		if e != nil || hash(replacement) != g.OutputHash {
			return p, errors.New("Recovered output changed")
		}
		orig, e := decodedLive(f.Relative, b)
		if e != nil {
			return p, e
		}
		orig = bytes.TrimPrefix(orig, []byte{0xef, 0xbb, 0xbf})
		if !bytes.Equal(replacement, parseRecords(orig, true).recovered) {
			return p, errors.New("Intact-record comparison failed")
		}
		p.Mode = "Salvage intact records only"
		p.Note += " Missing records are not reconstructed."
	} else {
		p.Note += " No validated earlier copy or intact records to install. A backup is required."
		return p, nil
	}
	if compressed(f.Relative) {
		p.Note += " Recompressed with a checksum and compared byte for byte after decoding."
		replacement, e = encodeCheckedLog(f.Relative, replacement)
		if e != nil {
			return p, e
		}
	}
	n, e := validatedReplacement(f.Relative, replacement)
	if e != nil {
		return p, e
	}
	if c == nil && n != f.Valid || c != nil && n != c.Records {
		return p, errors.New("Replacement count mismatch")
	}
	p.Records = n
	p.Size = int64(len(replacement))
	p.PreparedHash = hash(replacement)
	dir, e := storeRoot(out, s.Root)
	if e != nil {
		return p, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return p, e
	}
	defer unlock()
	p.Prepared = filepath.Join(dir, "guided", f.Relative, f.SHA256, p.PreparedHash, filepath.Base(f.Relative))
	if e = dedupCopy(p.Prepared, replacement); e != nil {
		return p, e
	}
	p.Installable = true
	if e = writeLatestManifest(filepath.Join(filepath.Dir(p.Prepared), "plan.json"), p); e != nil {
		p.Installable = false
		return p, e
	}
	return p, nil
}
func verifyGuidedPlan(s ScanResult, f Finding, p GuidedPlan, out string) ([]byte, []byte, error) {
	if !p.Installable || p.Root != s.Root || p.Relative != f.Relative || p.SourceHash != f.SHA256 || p.OutputRoot != out {
		return nil, nil, errors.New("Prepared plan does not match selection")
	}
	dir, e := existingStore(out, s.Root)
	if e != nil || dir != p.Store {
		return nil, nil, errors.New("Output store changed")
	}
	want := filepath.Join(dir, "guided", f.Relative, f.SHA256, p.PreparedHash, filepath.Base(f.Relative))
	if p.Prepared != want {
		return nil, nil, errors.New("Invalid prepared path")
	}
	if _, e = checkGuidedSource(s, f); e != nil {
		return nil, nil, e
	}
	if e = guidedSibling(s.Root, f.Relative); e != nil {
		return nil, nil, e
	}
	m, e := readDecisions(dir)
	if e != nil {
		return nil, nil, e
	}
	if d, ok := m[f.Relative]; ok && d.SHA256 == f.SHA256 && (d.Decision == "PASSED" || d.Decision == "DEFERRED") {
		return nil, nil, errors.New("Saved manual review blocks installation")
	}
	b, e := readState(s.Root, f.Relative)
	if e != nil || hash(b) != p.SourceHash {
		return nil, nil, errors.New("Live source changed")
	}
	orig := filepath.Join(dir, "quarantine", f.Relative, f.SHA256)
	h, _, e := digestPath(orig)
	if e != nil || h != p.SourceHash || orig != p.Original {
		return nil, nil, errors.New("Original preservation missing or changed")
	}
	replacement, e := readBoundedPath(p.Prepared)
	if e != nil || hash(replacement) != p.PreparedHash {
		return nil, nil, errors.New("Prepared bytes changed")
	}
	n, e := validatedReplacement(f.Relative, replacement)
	if e != nil || n != p.Records || int64(len(replacement)) != p.Size {
		return nil, nil, errors.New("Prepared file failed validation")
	}
	if p.Mode == "Salvage intact records only" {
		d, e := decodedLive(f.Relative, b)
		if e != nil {
			return nil, nil, e
		}
		d = bytes.TrimPrefix(d, []byte{0xef, 0xbb, 0xbf})
		want := parseRecords(d, true).recovered
		got, e := decodedLive(f.Relative, replacement)
		if e != nil || !bytes.Equal(want, got) || n != f.Valid {
			return nil, nil, errors.New("Salvage no longer matches intact source records")
		}
	} else if p.Mode == "Earlier validated copy" {
		d, n, h, e := copyPayload(f, p.Candidate.Path)
		if e != nil || h != p.Candidate.SHA256 || n != p.Records {
			return nil, nil, errors.New("Earlier copy changed")
		}
		got, e := decodedLive(f.Relative, replacement)
		if e != nil || !bytes.Equal(d, got) {
			return nil, nil, errors.New("Prepared output differs from earlier copy")
		}
		if f.Kind == "ROLLOUT" && f.Valid > 0 {
			old, e := decodedLive(f.Relative, b)
			if e != nil || !alignedCopy(old, got) || n != f.Valid+f.Invalid+f.Blank {
				return nil, nil, errors.New("Earlier copy no longer matches all surviving records")
			}
		}
	} else {
		return nil, nil, errors.New("Unknown plan mode")
	}
	return b, replacement, nil
}
func applyGuided(s ScanResult, f Finding, p GuidedPlan, out string, approved bool) (string, Finding, error) {
	if !approved {
		return "", Finding{}, errors.New("Explicit live confirmation required")
	}
	if e := checkCodexClosed(); e != nil {
		return "", Finding{}, e
	}
	dir, e := existingStore(out, s.Root)
	if e != nil {
		return "", Finding{}, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return "", Finding{}, e
	}
	defer unlock()
	b, replacement, e := verifyGuidedPlan(s, f, p, out)
	if e != nil {
		return "", Finding{}, e
	}
	if e = checkCodexClosed(); e != nil {
		return "", Finding{}, e
	}
	path, _, e := statePath(s.Root, f.Relative)
	if e != nil {
		return "", Finding{}, e
	}
	local, e := checkedLiveChange(path, s.Root, out, f.Relative, "REPLACE", b, replacement)
	if e != nil {
		return p.Original, Finding{}, fmt.Errorf("Live change failed; original preserved at %s: %w", p.Original, e)
	}
	g := inspectState(context.Background(), s.Root, f.Relative, nil)
	msg := fmt.Sprintf("Original preserved at %s and %s", local, p.Original)
	if !streamTrusted(g) || g.SHA256 != p.PreparedHash {
		return msg, g, errors.New("Replacement committed but post-install validation did not match; keep Codex closed and inspect originals")
	}
	if e = writeLatestManifest(filepath.Join(filepath.Dir(p.Prepared), "completed.json"), map[string]string{"original": p.Original, "localOriginal": local, "installedSHA256": p.PreparedHash}); e != nil {
		msg += "; completion log failed: " + e.Error()
	}
	return msg, g, nil
}

// Revert only the exact installed bytes from the last transaction. This is
// intentionally not an ordinary restore: the preserved original may be damaged.
func verifyUndoGuided(p GuidedPlan) ([]byte, []byte, error) {
	dir, e := existingStore(p.OutputRoot, p.Root)
	if e != nil || dir != p.Store {
		return nil, nil, errors.New("Recovery store changed")
	}
	if !p.Installable || classify(p.Relative) == "" || p.PreparedHash == "" || p.SourceHash == "" {
		return nil, nil, errors.New("No completed guided transaction")
	}
	if e = guidedSibling(p.Root, p.Relative); e != nil {
		return nil, nil, e
	}
	if p.Original != filepath.Join(dir, "quarantine", p.Relative, p.SourceHash) {
		return nil, nil, errors.New("Original path mismatch")
	}
	current, e := readState(p.Root, p.Relative)
	if e != nil || hash(current) != p.PreparedHash {
		return nil, nil, errors.New("Live file changed since installation; undo would discard newer data. Blocked")
	}
	original, e := readBoundedPath(p.Original)
	if e != nil || hash(original) != p.SourceHash {
		return nil, nil, errors.New("Preserved original missing or changed")
	}
	return current, original, nil
}
func undoGuided(p GuidedPlan, approved bool) (string, Finding, error) {
	if !approved {
		return "", Finding{}, errors.New("Explicit undo confirmation required")
	}
	if e := checkCodexClosed(); e != nil {
		return "", Finding{}, e
	}
	dir, e := existingStore(p.OutputRoot, p.Root)
	if e != nil {
		return "", Finding{}, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return "", Finding{}, e
	}
	defer unlock()
	current, original, e := verifyUndoGuided(p)
	if e != nil {
		return "", Finding{}, e
	}
	if e = checkCodexClosed(); e != nil {
		return "", Finding{}, e
	}
	path, _, e := statePath(p.Root, p.Relative)
	if e != nil {
		return "", Finding{}, e
	}
	local, e := checkedLiveChange(path, p.Root, p.OutputRoot, p.Relative, "REPLACE", current, original)
	if e != nil {
		return p.Original, Finding{}, e
	}
	f := inspectState(context.Background(), p.Root, p.Relative, nil)
	if f.SHA256 != p.SourceHash {
		return local, f, errors.New("Undo committed but exact original could not be re-verified; keep Codex closed")
	}
	msg := "Exact previous bytes restored. The old corruption may be present again. Installed copy preserved at " + local
	if e := writeLatestManifest(filepath.Join(filepath.Dir(p.Prepared), "undone.json"), map[string]string{"restoredSHA256": p.SourceHash, "previousInstalledCopy": local}); e != nil {
		msg += "; undo log failed: " + e.Error()
	}
	return msg, f, nil
}
