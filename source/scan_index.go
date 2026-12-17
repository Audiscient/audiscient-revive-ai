package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fileStamp struct {
	ID                        string
	Bytes                     int64
	Created, Changed, Written int64
	Attributes                uint32
}
type indexMark struct {
	CheckedUTC time.Time
	Stamp      fileStamp
}
type indexHeader struct {
	Version, CurrentFolder, BackupFolder, SaveFolder, SHA256 string
	Count, ExportCount                                       int
}

// Bind the counts and all folder names to the exact serialized records.
// This is an accidental-corruption check, not write authorization.
func (h indexHeader) checksum(body []byte) string {
	h.SHA256 = hash(body)
	b, _ := json.Marshal(h)
	return hash(b)
}

type indexRow struct {
	Path, Decision, Reason      string
	CurrentHealth, BackupHealth string
	Current, Backup             *Finding `json:",omitempty"`
	Conflict                    bool     `json:",omitempty"`
}
type scanIndex struct {
	path, root, out, backup string
	rows                    map[string]indexRow
	exports                 map[string]exportCheck
	loadedSum               string
	force                   bool
}

func firstIndex(caches []*scanIndex) *scanIndex {
	if len(caches) > 0 {
		return caches[0]
	}
	return nil
}

// A demo or safe-start window keeps the same metadata only in memory.
func (ix *scanIndex) remember(prev *updatePlan) {
	if ix == nil || ix.path != "" || ix.force || prev == nil || prev.Blocked != "" || ix.root != prev.Live.Root {
		return
	}
	ix.rows = make(map[string]indexRow, len(prev.Entries))
	ix.backup = prev.Backup.Root
	ix.exports = prev.exportIndex().exports
	for i := range prev.Entries {
		e := &prev.Entries[i]
		ix.rows[rootKey(e.Name)] = makeIndexRow(e)
	}
}

// Reuse a comparison only when both names and both verified fingerprints
// still match. A subsequent write always recomputes the decision from bytes.
func (ix *scanIndex) useComparison(p *updatePlan, r *updateEntry) bool {
	if ix == nil || ix.force || ix.root != p.Live.Root || ix.backup != p.Backup.Root || !r.Live.Reused || r.Conflict {
		return false
	}
	old, ok := ix.rows[rootKey(r.Name)]
	if !ok || old.Path != r.Name || old.Conflict || old.Current == nil || old.Current.SHA256 != r.Live.SHA256 {
		return false
	}
	if r.Backup.Relative == "" {
		if old.Backup != nil || old.Decision != addLive {
			return false
		}
	} else {
		if !r.Backup.Reused || old.Backup == nil || old.Backup.SHA256 != r.Backup.SHA256 {
			return false
		}
		if old.Decision != noChange && old.Decision != retainGood && old.Decision != updateLive {
			return false
		}
	}
	r.Decision, r.Why = old.Decision, old.Reason
	return true
}
func (p *updatePlan) recount() {
	p.Same, p.Review, p.Changes, p.Retained = 0, 0, 0, 0
	for _, r := range p.Entries {
		switch r.Decision {
		case noChange:
			p.Same++
		case retainGood:
			p.Retained++
		case skipCheck, skipBad:
			p.Review++
		default:
			p.Changes++
		}
	}
}
func countMatches(items map[string]earlierMatch) int {
	n := 0
	for _, v := range items {
		if v.Usable {
			n++
		}
	}
	return n
}
func (p *updatePlan) noWrites() bool {
	return p != nil && p.Managed && p.Changes == 0 && p.Blocked == ""
}

// The first backup can seed Current from a manual copy, but an all-skipped
// scan has nothing to copy. Do not offer to start an empty backup.
func (p *updatePlan) nothingToCopy() bool {
	return p != nil && p.Changes == 0 && (p.Managed || p.Same+p.Retained == 0)
}

const maxIndexBytes = 96 << 20

func indexDirectory(settings, root, out string) string {
	if settings == "" || !filepath.IsAbs(settings) || !filepath.IsAbs(root) || !filepath.IsAbs(out) {
		return ""
	}
	id := hash([]byte(rootKey(filepath.Clean(root)) + "\n" + rootKey(filepath.Clean(out))))[:24]
	return filepath.Join(filepath.Dir(settings), "ScanIndex", id)
}
func permittedIndex(dir, root, backup string) bool {
	if dir == "" || root == "" {
		return false
	}
	for _, r := range []string{root, backup, os.Getenv("CODEX_HOME")} {
		if r != "" && (within(dir, r) || within(r, dir)) {
			return false
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if strings.EqualFold(part, ".codex") {
			return false
		}
	}
	return true
}
func loadScanIndex(settings, root, out, backup string, force bool) *scanIndex {
	if filepath.IsAbs(root) {
		root = filepath.Clean(root)
	}
	if filepath.IsAbs(out) {
		out = filepath.Clean(out)
	}
	ix := &scanIndex{root: root, out: out, force: force}
	dir := indexDirectory(settings, root, out)
	if !permittedIndex(dir, root, backup) {
		return ix
	}
	ix.path = filepath.Join(dir, "Scan-index.jsonl")
	if force {
		return ix
	}
	st, err := safeExisting(ix.path, false)
	if err != nil || st.Size() > maxIndexBytes {
		return ix
	}
	data, err := readBoundedPath(ix.path)
	if err != nil {
		return ix
	}
	head, rest, ok := bytes.Cut(data, []byte{'\n'})
	var header indexHeader
	if !ok || !strictJSON(head) || json.Unmarshal(head, &header) != nil || header.Version != version || header.CurrentFolder != root || header.SaveFolder != out || header.Count < 0 || header.Count > 200000 || header.ExportCount < 0 || header.ExportCount > 200000 || header.SHA256 != header.checksum(rest) {
		return ix
	}
	rows := make(map[string]indexRow)
	exports := make(map[string]exportCheck)
	for len(rest) > 0 {
		row, next, _ := bytes.Cut(rest, []byte{'\n'})
		if len(row) > 2<<20 || !strictJSON(row) {
			return ix
		}
		if len(rows) == header.Count {
			var g exportCheck
			if json.Unmarshal(row, &g) != nil || len(g.PathKey) != 64 || len(exports) >= header.ExportCount {
				return ix
			}
			exports[g.PathKey] = g
			rest = next
			continue
		}
		var r indexRow
		if json.Unmarshal(row, &r) != nil || checkKind(r.Path) == "" {
			return ix
		}
		k := rootKey(r.Path)
		if _, dup := rows[k]; dup {
			return ix
		}
		rows[k] = r
		rest = next
	}
	if len(rows) == header.Count && len(exports) == header.ExportCount {
		ix.loadedSum = header.SHA256
		ix.rows = rows
		ix.exports = exports
		ix.backup = header.BackupFolder
	}
	return ix
}
func healthyIndexHit(f *Finding, rel string, stamp fileStamp, st os.FileInfo) bool {
	if f == nil || f.Compatibility != "" || f.Assessment != fileLabel(*f) || f.IndexMark == nil || f.IndexMark.Stamp != stamp || f.Relative != rel || f.Kind != checkKind(rel) || f.VerifiedIssue || f.Status != healthy || !f.CanBackup || f.Valid < 0 || f.Invalid != 0 || f.Blank != 0 || f.NonObjects != 0 || f.ZeroBytes < 0 || f.Size <= 0 || f.Size != stamp.Bytes || f.Size != st.Size() || !f.Modified.Equal(st.ModTime()) || f.Decision != "" || f.CanInstall || f.CanIsolate || f.JSON.reviewOnly() {
		return false
	}
	h, e := hex.DecodeString(f.SHA256)
	return e == nil && len(h) == 32 && !f.IndexMark.CheckedUTC.IsZero() && !f.IndexMark.CheckedUTC.After(time.Now().UTC().Add(time.Minute))
}
func probeIndex(root, rel string) (fileStamp, os.FileInfo, bool) {
	if checkKind(rel) == "" {
		return fileStamp{}, nil, false
	}
	path := filepath.Join(root, rel)
	st, e := safeExisting(path, false)
	if e != nil || guidedSibling(root, rel) != nil || checkKind(rel) == "SQLite" && dbIdle(path) != nil {
		return fileStamp{}, st, false
	}
	stamp, ok := indexIdentity(path)
	return stamp, st, ok && stamp.Bytes == st.Size()
}

// Only local, freshly discovered paths are probed. Cached statuses are for
// display and comparison. They are never permissions for a write or repair.
func (ix *scanIndex) check(ctx context.Context, root, rel string, force bool) Finding {
	if ix == nil {
		return checkedFile(ctx, root, rel)
	}
	before, st, ok := probeIndex(root, rel)
	if ok && !force && !ix.force {
		r := ix.rows[rootKey(rel)]
		var old *Finding
		if root == ix.root {
			old = r.Current
		} else if root == ix.backup {
			old = r.Backup
		}
		if healthyIndexHit(old, rel, before, st) {
			f := *old
			f.Reused = true
			return f
		}
	}
	f := checkedFile(ctx, root, rel)
	f.IndexMark = &indexMark{CheckedUTC: time.Now().UTC()}
	if ok {
		after, _, stable := probeIndex(root, rel)
		if stable && before == after && f.Size == before.Bytes && f.Modified.Equal(st.ModTime()) {
			f.IndexMark.Stamp = before
		} else if f.Status == healthy || f.Status == readable || f.VerifiedIssue || f.reviewable {
			f.reviewable = false
			f.FormatOnly = false
			f.Status = notValidated
			f.Assessment = "Needs review"
			f.Verification = "A file that changes during validation cannot be cleared."
			f.CanBackup, f.CanInstall, f.CanIsolate, f.VerifiedIssue = false, false, false, false
			f.Detail = "File metadata changed during the check. Right-click and choose Rescan file."
		}
	}
	if f.Status != healthy && st != nil && f.Modified.IsZero() {
		f.Size, f.Modified = st.Size(), st.ModTime()
	}
	return f
}

func (ix *scanIndex) save(ctx context.Context, p *updatePlan) {
	if ix == nil || p == nil || p.Blocked != "" || ctx.Err() != nil {
		return
	}
	p.IndexFile = ""
	if ix.path == "" {
		return
	}
	if err := ix.write(ctx, p); err != nil {
		p.IndexWarning = "Index unavailable. A future scan may need to reread files."
	} else {
		p.IndexFile = ix.path
		p.IndexWarning = ""
	}
}
func makeIndexRow(e *updateEntry) indexRow {
	r := indexRow{Path: e.Name, Decision: e.Decision, Reason: e.Why, CurrentHealth: "Missing", BackupHealth: "Missing", Conflict: e.Conflict}
	if e.Live.Relative != "" {
		r.Current = &e.Live
		r.CurrentHealth = fileLabel(e.Live)
	}
	if e.Backup.Relative != "" {
		r.Backup = &e.Backup
		r.BackupHealth = fileLabel(e.Backup)
	}
	return r
}
func (ix *scanIndex) write(ctx context.Context, p *updatePlan) error {
	dir := filepath.Dir(ix.path)
	if !permittedIndex(dir, p.Live.Root, p.Backup.Root) || ix.root != p.Live.Root {
		return errors.New("Index location unavailable")
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	for i := range p.Entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e := &p.Entries[i]
		row := makeIndexRow(e)
		if er := enc.Encode(&row); er != nil {
			return er
		}
		if body.Len() > maxIndexBytes {
			return errors.New("Index too large")
		}
	}
	for i := range p.Export {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if er := enc.Encode(&p.Export[i]); er != nil {
			return er
		}
		if body.Len() > maxIndexBytes {
			return errors.New("Index too large")
		}
	}
	header := indexHeader{Version: version, CurrentFolder: p.Live.Root, BackupFolder: p.Backup.Root, SaveFolder: ix.out, Count: len(p.Entries), ExportCount: len(p.Export)}
	header.SHA256 = header.checksum(body.Bytes())
	if header.SHA256 == ix.loadedSum {
		if _, er := safeExisting(ix.path, false); er == nil {
			return nil
		}
	}
	b, e := json.Marshal(header)
	if e != nil {
		return e
	}
	b = append(append(b, '\n'), body.Bytes()...)
	if len(b) > maxIndexBytes {
		return errors.New("Index too large")
	}
	var prior []byte
	st, err := safeExisting(ix.path, false)
	exists := err == nil
	if exists {
		if st.Size() > maxIndexBytes {
			return errors.New("Index too large")
		}
		if prior, e = readBoundedPath(ix.path); e != nil {
			return e
		}
		if bytes.Equal(prior, b) {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return atomicStore(ix.path, b, prior, exists)
}

func (f Finding) indexInfo() string {
	if f.IndexMark == nil {
		return ""
	}
	how := "Checked"
	if f.Reused {
		how = "Indexed result  ·  Last checked"
	}
	return how + "  " + f.IndexMark.CheckedUTC.Local().Format("2006-01-02 15:04:05")
}
func (p *updatePlan) indexSummary() string {
	if p == nil {
		return ""
	}
	if p.IndexWarning != "" {
		return p.IndexWarning
	}
	if p.IndexFile == "" && p.Reused == 0 {
		return ""
	}
	return fmt.Sprintf("%d reused from index, %d checked. Right-click to rescan a file.", p.Reused, len(p.Live.Findings)+len(p.Backup.Findings)-p.Reused)
}
