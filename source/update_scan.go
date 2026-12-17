package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The two trees are scanned separately. Only a verified, app-created Current
// tree for this exact source and output can be updated in place.
func updateStore(out, root string) string {
	return filepath.Join(out, "CodexRecovery-store", hash([]byte(rootKey(root)))[:24])
}
func recognizedBackup(out, root, dir string) bool {
	if previousFolder(out, root, dir) {
		return true
	}
	store := updateStore(out, root)
	parent := filepath.Dir(dir)
	if rootKey(parent) == rootKey(filepath.Join(store, "snapshots")) && !strings.HasPrefix(filepath.Base(dir), ".") {
		return true
	}
	if rootKey(dir) == rootKey(filepath.Join(store, "backup")) {
		return true
	}
	return rootKey(filepath.Dir(parent)) == rootKey(filepath.Join(store, "updates")) && filepath.Base(dir) == "Current"
}
func managedBackup(out, root, dir string) bool {
	if dir == "" || filepath.Base(dir) != "Current" || rootKey(filepath.Dir(filepath.Dir(dir))) != rootKey(filepath.Join(updateStore(out, root), "updates")) {
		return false
	}
	if _, e := safeRoot(dir); e != nil {
		return false
	}
	id, e := readBoundedPath(filepath.Join(filepath.Dir(dir), "Source-id.txt"))
	return e == nil && string(id) == hash([]byte(rootKey(root)))
}
func latestBackup(out, root string) string {
	if out == "" || root == "" {
		return ""
	}
	store := updateStore(out, root)
	base := filepath.Join(store, "updates")
	if _, e := safeExisting(base, true); e == nil {
		files, _ := os.ReadDir(base)
		for i := len(files) - 1; i >= 0; i-- {
			if !files[i].IsDir() || strings.HasPrefix(files[i].Name(), ".") {
				continue
			}
			path := filepath.Join(base, files[i].Name(), "Current")
			if managedBackup(out, root, path) {
				return path
			}
		}
	}
	// Older releases also made snapshots, including raw chat archives.
	// Treat every file as untrusted input and inspect it again.
	for _, path := range snapshotRoots(store) {
		if _, err := safeExisting(path, true); err == nil {
			return path
		}
	}
	return ""
}

const (
	addLive    = "New file"
	updateLive = "Update"
	replaceBad = "Replace damaged copy"
	noChange   = "Unchanged"
	retainGood = "Keep backup"
	skipCheck  = "Needs review"
	skipBad    = "Damaged"
)

type updateEntry struct {
	Conflict               bool
	Name                   string
	Live, Backup           Finding
	Decision, Why, Outcome string
}

func (e updateEntry) writesLive() bool {
	return e.Decision == addLive || e.Decision == updateLive || e.Decision == replaceBad
}

type updatePlan struct {
	IndexFile, IndexWarning         string
	Reused                          int
	Managed                         bool
	Export                          []exportCheck
	Live, Backup                    ScanResult
	Entries                         []updateEntry
	Index                           map[string]int
	Changes, Retained, Review, Same int
	Blocked                         string
}

func (p *updatePlan) entry(rel string) (updateEntry, bool) {
	if p == nil {
		return updateEntry{}, false
	}
	i, ok := p.Index[rootKey(rel)]
	if !ok {
		return updateEntry{}, false
	}
	return p.Entries[i], true
}
func (p *updatePlan) summary() string {
	if p == nil {
		return ""
	}
	if p.Blocked != "" {
		return p.Blocked
	}
	return fmt.Sprintf("%d new or changed    ·    %d unchanged    ·    %d kept from backup    ·    %d skipped", p.Changes, p.Same, p.Retained, p.Review)
}

func scanBoth(ctx context.Context, s ScanResult, out, cp string, auto bool, progress func(string, int, int), caches ...*scanIndex) (earlierResults, error) {
	ix := firstIndex(caches)
	if auto && cp == "" {
		cp = latestBackup(out, s.Root)
	}
	reviews := loadApprovals(out)
	reviews.apply(s)
	p := &updatePlan{Live: s, Index: make(map[string]int)}
	res := earlierResults{Plan: p}
	if cp != "" {
		if e := checkSeparation(s.Root, out, cp); e != nil {
			p.Blocked = e.Error()
			res.Warning = p.Blocked
			return res, nil
		}
		old, e := checkFilesLive(ctx, cp, func(path string, i, n int) {
			if progress != nil {
				progress("Backup   "+path, i, n)
			}
		}, nil, ix)
		if ctx.Err() != nil {
			return earlierResults{}, ctx.Err()
		}
		if e != nil {
			p.Blocked = "Backup unavailable. Reconnect it, change the folder or clear it to start fresh."
			res.Warning = p.Blocked
			return res, nil
		}
		reviews.apply(old)
		p.Backup = old
		p.Managed = managedBackup(out, s.Root, old.Root)
		res, e = bestBackups(ctx, s.Root, out, old.Root, s, repairBatch{}, progress, &old)
		if e != nil {
			return earlierResults{}, e
		}
		res.Plan = p
		if len(old.Findings) == 0 && len(old.Warnings) > 0 {
			p.Blocked = "Backup could not be checked. Choose a readable backup or clear the source."
			res.Warning = p.Blocked
			return res, nil
		}
	}
	if err := p.compare(ctx, progress, ix, nil); err != nil {
		return earlierResults{}, err
	}
	return res, nil
}
func (p *updatePlan) compare(ctx context.Context, progress func(string, int, int), ix *scanIndex, keep map[string]updateEntry) error {
	byName := map[string]*updateEntry{}
	// Pair system files by exact relative path. Never infer a rename from
	// two similar filenames, or create a second encoding of the same log.
	seen := map[string]map[string]bool{}
	for i, s := range []ScanResult{p.Live, p.Backup} {
		for _, f := range s.Findings {
			k := rootKey(f.Relative)
			if byName[k] == nil {
				byName[k] = &updateEntry{Name: f.Relative}
			}
			if i == 0 {
				byName[k].Live = f
			} else {
				byName[k].Backup = f
			}
			if f.Kind == "ROLLOUT" {
				session := earlierKey(f.Relative)
				if seen[session] == nil {
					seen[session] = map[string]bool{}
				}
				seen[session][k] = true
			}
		}
	}
	names := make([]string, 0, len(byName))
	for k := range byName {
		names = append(names, k)
	}
	sort.Strings(names)
	for i, k := range names {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r := byName[k]
		if progress != nil {
			progress("Comparing   "+r.Name, i+1, len(names))
		}
		r.Conflict = len(seen[earlierKey(r.Name)]) > 1
		if r.Live.Reused {
			p.Reused++
		}
		if r.Backup.Reused {
			p.Reused++
		}
		if prior, ok := keep[k]; ok && prior.Conflict == r.Conflict {
			r.Decision, r.Why = prior.Decision, prior.Why
		} else if !ix.useComparison(p, r) {
			r.Decision, r.Why = decideUpdate(ctx, p.Live.Root, p.Backup.Root, *r, r.Conflict)
		}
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
		p.Index[k] = len(p.Entries)
		p.Entries = append(p.Entries, *r)
	}
	return ctx.Err()
}
func healthIssue(f Finding) string {
	switch {
	case f.Relative == "":
		return "Missing"
	case f.approvedBackup():
		return ""
	case f.RepairBlock != "":
		return "Format error, incompatible records. No replacement"
	case f.Status == readable:
		return "Readable, unrecognized layout. Left alone"
	case f.Compatibility != "":
		return "Compatibility needs review"
	case f.VerifiedIssue:
		return "Damaged"
	case f.Status != healthy || !f.CanBackup || f.SHA256 == "" || f.Size == 0:
		return "Needs review"
	case f.Kind != checkKind(f.Relative) || f.Kind == "" || !filepath.IsLocal(f.Relative) || reviewBlocks(f):
		return "Unsupported or withheld"
	case f.Size > maxFile || f.DecodedBytes > maxFile:
		return "Over 128 MiB update limit"
	case classify(f.Relative) != "" && !streamTrusted(f):
		return "Format needs review"
	}
	return ""
}

func validatedUpdateBytes(ctx context.Context, root string, f Finding) ([]byte, error) {
	if problem := healthIssue(f); problem != "" {
		return nil, errors.New(problem)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := guidedSibling(root, f.Relative); err != nil {
		return nil, err
	}
	path := filepath.Join(root, f.Relative)
	if !within(path, root) {
		return nil, errors.New("File is outside the scan")
	}
	data, e := readSystemBytes(path, f.Kind == "SQLite")
	if e != nil || hash(data) != f.SHA256 || int64(len(data)) != f.Size {
		return nil, errors.New("File unavailable or changed. Check again")
	}
	// Only this backup path understands a manual clearance. The underlying
	// check remains unchanged for repairs, restoration and fallback sources.
	// At commit verifiedInput independently repeats the full parser checks.
	if f.approvedBackup() {
		return data, nil
	}
	switch f.Kind {
	case "JSON":
		body := bytes.TrimSpace(data)
		if len(body) == 0 || body[0] != '{' && body[0] != '[' || !strictJSON(data) {
			return nil, errors.New("Unexpected JSON structure")
		}
	case "TOML":
		if v := parseTOML(data); v.State != "valid" || len(v.Shape) == 0 || (strings.EqualFold(f.Relative, configName) && configMismatch(data) != "") {
			return nil, errors.New("Settings could not be verified")
		}
	case "ROLLOUT", "JSONL":
		plain, err := decodedLive(f.Relative, data)
		if err != nil {
			return nil, errors.New("Could not verify decoded log")
		}
		if why := checkLogBytes(f.Relative, plain); why != "" {
			return nil, errors.New(why)
		}
		if _, _, why := compareRecords(ctx, f.Relative, nil, plain); why != "" {
			return nil, errors.New(why)
		}
	case "SQLite":
		if err := dbIdle(path); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("Unsupported format")
	}
	return data, nil
}

func decideUpdate(ctx context.Context, live, cp string, r updateEntry, otherName bool) (string, string) {
	return decideWithBytes(ctx, live, cp, r, otherName, nil, nil)
}
func decideWithBytes(ctx context.Context, live, cp string, r updateEntry, otherName bool, fresh, old []byte) (string, string) {
	a, b := r.Live, r.Backup
	issue, prior := healthIssue(a), healthIssue(b)
	if otherName {
		if b.Relative != "" && prior == "" {
			return retainGood, "Another name or encoding shares this chat ID. Keep the verified backup for review."
		}
		return skipCheck, "Another path or format has the same session identity. Review both before updating."
	}
	if issue != "" {
		if prior == "" {
			return retainGood, "Current file: " + issue + ". Keep the healthy backup."
		}
		if a.VerifiedIssue {
			return skipBad, "Current file is damaged. Backup: " + prior + "."
		}
		return skipCheck, "Current file: " + issue + ". Backup: " + prior + "."
	}
	if prior == "" && a.SHA256 == b.SHA256 && a.Size == b.Size {
		return noChange, "Identical SHA-256 and size. No update needed."
	}
	if b.Relative != "" && (fileLabel(a) == "Format valid" || extraJSON(a.Relative)) && a.SHA256 != b.SHA256 {
		if prior == "" {
			return retainGood, "Only the file format was verified. Compare the contents before updating."
		}
		return skipCheck, "Only the file format was verified. Keep the existing backup and compare the contents."
	}
	if b.Relative == "" && a.Kind != "ROLLOUT" {
		// The main check just validated this file. Reopen it only at commit.
		if a.approvedBackup() {
			return addLive, "Cleared by you. A new copy will be verified after writing."
		}
		return addLive, "Verified file is absent from the backup."
	}
	var err error
	if fresh == nil {
		fresh, err = validatedUpdateBytes(ctx, live, a)
	}
	if err != nil {
		if prior == "" {
			return retainGood, "Review current file. " + err.Error()
		}
		return skipCheck, err.Error()
	}
	if b.Relative == "" {
		if a.approvedBackup() {
			return addLive, "Cleared by you. A new copy will be verified after writing."
		}
		return addLive, "Verified file is absent from the backup."
	}
	if prior != "" {
		if !a.approvedBackup() && b.VerifiedIssue && b.RepairBlock == "" && b.SHA256 != "" && b.Size <= maxFile {
			if c, _ := verifyCopy(ctx, cp, b); !c.Confirmed {
				return skipCheck, "The offline check could not confirm damage in the backup."
			}
			if a.Kind == "ROLLOUT" || a.Kind == "JSONL" {
				old, e := readSystemBytes(filepath.Join(cp, b.Relative), false)
				if e != nil || hash(old) != b.SHA256 {
					return skipCheck, "Damaged backup changed. Check again."
				}
				if !zeroPaddingRecord(old) && len(old) > 0 {
					decoded, e := decodedLive(b.Relative, old)
					if e != nil {
						return skipCheck, "Cannot compare surviving backup records."
					}
					next, _ := decodedLive(a.Relative, fresh)
					if _, _, why := compareRecords(ctx, a.Relative, decoded, next); why != "" {
						return skipCheck, why
					}
				}
			}
			return replaceBad, "Current file passed. Preserve the damaged version before replacement."
		}
		return skipCheck, "Backup needs review. Leave it untouched."
	}
	var e error
	if old == nil {
		old, e = validatedUpdateBytes(ctx, cp, b)
	}
	if e != nil {
		return skipCheck, "Backup needs review. " + e.Error()
	}
	if a.approvedBackup() && !b.approvedBackup() && a.Kind != "ROLLOUT" && a.Kind != "JSONL" {
		return retainGood, "Cleared for backup. The existing verified file stays protected."
	}
	switch a.Kind {
	case "ROLLOUT", "JSONL":
		prev, _ := decodedLive(b.Relative, old)
		next, _ := decodedLive(a.Relative, fresh)
		if bytes.Equal(prev, next) {
			return noChange, "Decoded bytes match. Compression alone differs."
		}
		count, intact, why := compareRecords(ctx, a.Relative, prev, next)
		if why != "" {
			return retainGood, "Review current log. " + why
		}
		if count <= intact {
			return retainGood, "Readable records are unchanged. Keep the backup."
		}
		return updateLive, fmt.Sprintf("%d additional records. All %d previous records match.", count-intact, intact)
	case "TOML":
		if !configKeepsKeys(old, fresh) {
			return retainGood, "Settings lost keys or tables. Review before changing the backup."
		}
	case "JSON":
		if !retainsJSONShape(old, fresh) {
			return retainGood, "JSON structure lost keys or elements. Review before changing the backup."
		}
	}
	if a.Modified.IsZero() || b.Modified.IsZero() || !a.Modified.After(b.Modified) {
		return retainGood, "Bytes differ but the current file is not demonstrably newer. Review both versions."
	}
	if a.Kind == "SQLite" && a.Size < b.Size {
		return retainGood, "Database shrank. Review both files before replacing the backup."
	}
	if a.approvedBackup() {
		return updateLive, "Newer version cleared. Keep the previous copy."
	}
	return updateLive, "Newer file with different bytes passed format checks."
}

func retainsJSONShape(before, after []byte) bool {
	var x, y any
	parse := func(raw []byte, value *any) bool {
		if !strictJSON(raw) {
			return false
		}
		d := json.NewDecoder(bytes.NewBuffer(raw))
		d.UseNumber()
		return d.Decode(value) == nil
	}
	if !parse(before, &x) || !parse(after, &y) {
		return false
	}
	var keeps func(any, any, int) bool
	keeps = func(a, b any, depth int) bool {
		if depth > 128 {
			return false
		}
		switch left := a.(type) {
		case map[string]any:
			right, ok := b.(map[string]any)
			if !ok {
				return false
			}
			for k, v := range left {
				n, found := right[k]
				if !found || !keeps(v, n, depth+1) {
					return false
				}
			}
		case []any:
			right, ok := b.([]any)
			if !ok || len(right) < len(left) {
				return false
			}
			for i, v := range left {
				if !keeps(v, right[i], depth+1) {
					return false
				}
			}
		default:
			return fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
		}
		return true
	}
	return keeps(x, y, 0)
}
