package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Repair plans exist only in memory. A protected receipt can reconstruct
// the last undo after confirmation and fresh checks. Disk reports are
// informational. In particular, no path from a report authorizes removal.
type repairItem struct {
	reviewedDir                      string
	sourceCheck                      *earlierMatch
	DecodedSHA256                    string
	Name, Kind, State, Note          string
	OldHash, NewHash                 string
	OldSize, NewSize                 int64
	Lost                             int
	FromBackup                       string
	OriginalSaved, Selected, Cleaned bool
	LocalCopy                        string
	Held                             bool
	Earlier                          *earlierMatch `json:",omitempty"`
	previous                         *repairItem
}
type repairBatch struct {
	undoToken         string // binds an explicit restart-undo preview to one saved receipt
	Startup           bool   `json:",omitempty"`
	Root, Out, Folder string
	Safety            string
	Items             []repairItem
}

const (
	readyState     = "Ready"
	installedState = "Restored"
)

func (b repairBatch) original(r repairItem) string {
	return filepath.Join(b.Folder, "Originals", r.Name)
}
func (b repairBatch) readyRoot(r repairItem) string {
	if r.Earlier != nil {
		// The source folder never supplies the staging path or a cleanup target.
		return filepath.Join(b.Folder, "Earlier", hash([]byte(r.NewHash))[:24])
	}
	if r.reviewedDir != "" {
		return r.reviewedDir
	}
	return filepath.Join(b.Folder, "Ready")
}
func (b repairBatch) ready(r repairItem) string { return filepath.Join(b.readyRoot(r), r.Name) }
func (b repairBatch) count(state string) int {
	n := 0
	for _, r := range b.Items {
		if r.State == state {
			n++
		}
	}
	return n
}
func (b repairBatch) selected() int {
	n := 0
	for _, r := range b.Items {
		if r.State == readyState && r.Selected {
			n++
		}
	}
	return n
}
func (b repairBatch) reclaimable() int64 {
	var n int64
	for _, r := range b.Items {
		if r.State == installedState && !r.Cleaned {
			n += r.NewSize

		}
	}
	return n
}

func needsRepair(f Finding) bool {
	return f.SHA256 != "" && f.CanBackup && !reviewBlocks(f) &&
		f.VerifiedIssue && f.Compatibility == "" && f.RepairBlock == "" && !f.FormatOnly && (f.Status == partial || f.Status == backupNeeded)
}
func repairAllowed(rel string) bool {
	if extraJSON(rel) {
		return false
	}
	if checkKind(rel) == "" {
		return false
	}
	if classify(rel) != "" {
		return true
	}
	switch strings.ToLower(rel) {
	case "config.json", "state.json", ".codex-global-state.json", "settings.json", "preferences.json", "session_index.json", "history.json", "version.json", "models_cache.json", "sessions.json":
		return true
	}
	if checkKind(rel) == "SQLite" {
		name := strings.ToLower(filepath.Base(rel))
		for _, prefix := range []string{"state", "logs", "codex", "threads", "history", "sessions", "memories", "automation"} {
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			if stem == prefix || strings.HasPrefix(stem, prefix+"_") || strings.HasPrefix(stem, prefix+"-") {
				return true
			}
		}
	}
	return false
}
func canRestoreHere(dir string, r repairItem) error {
	if !repairAllowed(r.Name) || r.Kind != checkKind(r.Name) {
		return errors.New("Use a separate copy for this file type")
	}
	if r.Kind == "SQLite" {
		return dbIdle(filepath.Join(dir, r.Name))
	}
	return guidedSibling(dir, r.Name)
}

// Only application backups for this source root, newest first. Do not look
// through unrelated drives or accept destination paths supplied by manifests.
func snapshotRoots(store string) []string {
	var out []string
	base := filepath.Join(store, "snapshots")
	if _, e := safeExisting(base, true); e == nil {
		files, _ := os.ReadDir(base)
		for i := len(files) - 1; i >= 0 && len(out) < 30; i-- {
			f := files[i]
			if f.IsDir() && !strings.HasPrefix(f.Name(), ".") {
				p := filepath.Join(base, f.Name())
				if _, e := safeExisting(p, true); e == nil {
					out = append(out, p)
				}
			}
		}
	}
	return append(out, filepath.Join(store, "backup"))
}
func backupFor(ctx context.Context, roots []string, r repairItem, old []byte) ([]byte, string) {
	for _, dir := range roots {
		if ctx.Err() != nil {
			break
		}
		name := filepath.Join(dir, r.Name)
		st, e := safeExisting(name, false)
		if e != nil || st.Size() == 0 || st.Size() > maxFile {
			continue
		}
		if e = canRestoreHere(dir, r); e != nil {
			continue
		}
		f := checkedFile(ctx, dir, r.Name)
		if f.Status != healthy || f.SHA256 == r.OldHash || !f.CanBackup {
			continue
		}
		b, e := readSystemBytes(name, r.Kind == "SQLite")
		if e != nil || hash(b) != f.SHA256 {
			continue
		}
		if r.Kind == "ROLLOUT" || r.Kind == "JSONL" {
			orig, e1 := decodedLive(r.Name, old)
			candidate, e2 := decodedLive(r.Name, b)
			if e1 != nil || e2 != nil {
				continue
			}
			// Protect every intact record, including valid objects padded with NULs.
			// Never use an older truncated backup to silently drop surviving messages.
			if !compatibleLog(orig, candidate) {
				continue
			}
		}
		return b, name
	}
	return nil, ""
}
func compatibleLog(orig, candidate []byte) bool {
	if len(candidate) == 0 {
		return false
	}
	left := candidate
	intact, lines := 0, 0
	for len(orig) > 0 {
		x := bytes.Trim(lineFrom(&orig), " \t\r\x00")
		var y []byte
		if len(left) > 0 {
			y = bytes.Trim(lineFrom(&left), " \t\r")
		}
		lines++
		if objectRecord(x) {
			intact++
			if !bytes.Equal(x, y) {
				return false
			}
		}
	}
	c := parseRecords(candidate, false)
	return c.valid > 0 && c.invalid == 0 && c.blank == 0 && c.nonObjects == 0 && (intact == 0 || lines == c.valid)
}

// Never join the two sides of a missing span for an installable repair.
// Padding may be removed only outside an already complete JSON object or
// after a completed line in a settings document.
func repairText(r repairItem, old []byte) (b []byte, missing int, note string) {
	if r.Kind == "SQLite" || len(old) == 0 {
		return
	}
	d, e := decodedLive(r.Name, old)
	if e != nil {
		return
	}
	switch r.Kind {
	case "JSON":
		t := bytes.Trim(d, " \t\r\n\x00")
		if len(t) > 0 && (t[0] == '{' || t[0] == '[') && len(t) != len(d) && recordValid(t, false) && recordValid(t, true) {
			return append(bytes.Clone(t), '\n'), 0, "Removed padding outside a complete JSON document."
		}
	case "TOML":
		t := bytes.TrimRight(d, "\x00")
		if len(t) > 0 && len(t) < len(d) && t[len(t)-1] == '\n' {
			v := parseTOML(t)
			if v.State == "valid" && len(v.Shape) > 0 {
				return t, 0, "Removed trailing zero bytes after a complete line of settings."
			}
		}
	case "ROLLOUT", "JSONL":
		// Keep good lines byte for byte, including CRLF, spacing and
		// the presence or absence of a final line feed.
		in := d
		var good bytes.Buffer
		kept, fixed := 0, 0
		for len(in) > 0 {
			line, rest, lf := bytes.Cut(in, []byte{'\n'})
			in = rest
			if len(bytes.Trim(line, " \t\r")) == 0 {
				continue
			}
			t := bytes.Trim(line, " \t\r\x00")
			if !objectRecord(t) {
				if recordValid(t, false) {
					return nil, 0, "Valid non-object values require review."
				}
				missing++
				continue
			}
			if bytes.IndexByte(line, 0) >= 0 {
				// Only zeros outside the already verified object are padding.
				first, last := bytes.IndexByte(line, '{'), bytes.LastIndexByte(line, '}')
				if first < 0 || last <= first || bytes.IndexByte(line[first:last+1], 0) >= 0 {
					return nil, 0, "Internal NULs require review."
				}
				good.Write(bytes.ReplaceAll(line[:first], []byte{0}, nil))
				good.Write(line[first : last+1])
				good.Write(bytes.ReplaceAll(line[last+1:], []byte{0}, nil))
				fixed++
			} else {
				good.Write(line)
			}
			if lf {
				good.WriteByte('\n')
			}
			kept++
		}
		if kept == 0 {
			return nil, missing, "No intact records remain."
		}
		b = good.Bytes()
		if n := len(d) - len(bytes.TrimRight(d, "\x00")); n > 0 && len(d)-n == len(b) && bytes.Equal(d[:len(b)], b) {
			return b, missing, fmt.Sprintf("Removed %d trailing NUL bytes. All %d readable records kept. Missing content is unknown.", n, kept)
		}
		note = fmt.Sprintf("Kept %d records.", kept)
		if fixed != 0 {
			note += fmt.Sprintf(" Removed padding from %d.", fixed)
		}
		if missing == 1 {
			note += " Omitted one unreadable record."
		} else if missing > 0 {
			note += fmt.Sprintf(" Omitted %d unreadable records.", missing)
		}
		return b, missing, note
	}
	return
}

func prepareBatch(ctx context.Context, s ScanResult, out string, progress func(string, int, int)) (repairBatch, error) {
	return buildPlan(ctx, s, out, progress, false, nil)
}
func buildPlan(ctx context.Context, s ScanResult, out string, progress func(string, int, int), isolate bool, picks repairSelection, planned ...string) (repairBatch, error) {
	return planWithMatches(ctx, s, out, progress, isolate, picks, earlierResults{}, planned...)
}

// The normal desktop operation always leaves the live folder in place.
// A matching backup can fill a gap only after another independent comparison.
func prepareCopies(ctx context.Context, s ScanResult, out string, progress func(string, int, int), picks repairSelection, matches earlierResults, planned ...string) (repairBatch, error) {
	if len(picks) == 0 {
		return repairBatch{}, errors.New("Check at least one file to repair")
	}
	if e := validateDestination(s.Root); e != nil {
		return repairBatch{}, e
	}
	return planWithMatches(ctx, s, out, progress, false, picks, matches, planned...)
}
func planWithMatches(ctx context.Context, s ScanResult, out string, progress func(string, int, int), isolate bool, picks repairSelection, matches earlierResults, planned ...string) (repairBatch, error) {
	b := repairBatch{Root: s.Root, Out: out}
	if isolate || picks != nil {
		chosen, err := picks.subset(s)
		if err != nil {
			return b, err
		}
		s.Findings = chosen
	}
	store, e := storeRoot(out, s.Root)
	if e != nil {
		return b, e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return b, e
	}
	defer unlock()
	reviews, e := readDecisions(store)
	if e != nil {
		return b, e
	}
	var todo []Finding
	for _, f := range s.Findings {
		if needsRepair(f) {
			todo = append(todo, f)
		}
	}
	if len(todo) == 0 {
		return b, errors.New("No confirmed damage or empty files to recover.")
	}
	if b.Folder, e = createRun(out, s.Root, "Repairs", planned...); e != nil {
		return b, e
	}
	if isolate {
		if e = checkCodexClosed(); e != nil {
			return b, e
		}
		b.Safety = safetyRoot(b.Root, b.Folder)
		if e = ensureSafety(b); e != nil {
			return b, e
		}
	}
	roots := snapshotRoots(store)
	for i, f := range todo {
		if ctx.Err() != nil {
			return b, ctx.Err()
		}
		if progress != nil {
			progress(f.Relative, i+1, len(todo))
		}
		r := repairItem{Name: f.Relative, Kind: f.Kind, State: "Skipped", OldHash: f.SHA256, OldSize: f.Size}
		if rev, ok := reviews[f.Relative]; ok && rev.SHA256 == f.SHA256 && (rev.Decision == "PASSED" || rev.Decision == "DEFERRED") {
			r.Note = "A saved manual review blocks this repair."
		} else if err := b.prepareOne(ctx, f, &r, roots, matches.lookup(f.Relative, f.SHA256)); err != nil {
			r.Note = err.Error()
			r.State = "Skipped"
			r.Selected = false
		}
		b.Items = append(b.Items, r)
	}
	if ctx.Err() != nil {
		return b, ctx.Err()
	}
	sort.SliceStable(b.Items, func(i, j int) bool { return b.Items[i].State == readyState && b.Items[j].State != readyState })
	if e = jsonNew(filepath.Join(b.Folder, "Repair-plan.json"), b); e != nil {
		return b, e
	}
	return b, nil
}

func (b repairBatch) prepareOne(ctx context.Context, f Finding, r *repairItem, roots []string, match earlierMatch) error {
	if checkKind(r.Name) == "" || checkKind(r.Name) != f.Kind {
		return errors.New("Unsupported source path")
	}
	fresh := checkedFile(ctx, b.Root, r.Name)
	if !needsRepair(fresh) || !sameVerdict(f, fresh) {
		return errors.New("The source changed. Check files again.")
	}
	if f.Size > maxFile || f.DecodedBytes > maxFile {
		if classify(r.Name) != "" {
			if err := copyRaw(b.Root, f, b.original(*r)); err != nil {
				return err
			}
			r.OriginalSaved = true
		}
		r.State = "Review"
		r.Note = "Over the 128 MiB limit. File > Extract readable text can save fragments."
		return nil
	}
	src := filepath.Join(b.Root, r.Name)
	old, e := readSystemBytes(src, r.Kind == "SQLite")
	if e != nil || hash(old) != r.OldHash {
		return errors.New("Could not confirm original file. Check again.")
	}
	if e = verifiedWrite(b.original(*r), old); e != nil {
		return e
	}
	r.OriginalSaved = true
	if e = canRestoreHere(b.Root, *r); e != nil {
		r.State = "Preserved"
		r.Note = e.Error()
		return nil
	}
	if b.Safety != "" {
		if e = b.hold(r); e != nil {
			return e
		}
	}
	return b.repairVerified(ctx, r, roots, match)
}

func (b repairBatch) repairVerified(ctx context.Context, r *repairItem, roots []string, matched ...earlierMatch) error {
	old, e := readSystemBytes(b.original(*r), r.Kind == "SQLite")
	if e != nil || hash(old) != r.OldHash {
		return errors.New("The preserved copy failed verification")
	}
	// Read from the verified preserved file into a separate buffer. Only
	// the output is written to Ready. Never edit an input or a backup.
	candidate, missing, note := repairText(*r, old)
	if candidate == nil || missing > 0 {
		if len(matched) > 0 && matched[0].Usable && matched[0].stillValid(b, *r) {
			choice := recoveryChoice{Backup: matched[0]}
			if data, lost, why, err := choice.material(ctx, b.Root, *r); err == nil {
				return stageReview(ctx, &b, r, data, lost, why, choice)
			}
			return errors.New("Backup changed during verification. Original saved. Check again.")
		}
		if back, path := backupFor(ctx, roots, *r, old); back != nil {
			candidate, missing = back, 0
			r.FromBackup = path
			note = "Use a verified backup. It may predate recent changes."
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(candidate) == 0 || len(candidate) > maxFile || (missing > 0 && r.Kind != "ROLLOUT") {
		r.State = "Needs backup"
		r.Note = "Original saved. No usable repair or matching backup found."
		if !compressed(r.Name) && r.Kind != "SQLite" && len(old) > 0 && bytes.IndexByte(old, 0) >= 0 && utf8.Valid(old) {
			// An inside-value deletion is an inference. Save only a clearly marked
			// external text trial if the resulting document can be parsed.
			trial := bytes.ReplaceAll(old, []byte{0}, nil)
			valid := false
			if len(trial) > 0 && !bytes.Equal(trial, old) {
				switch r.Kind {
				case "JSON":
					valid = strictJSON(trial)
				case "TOML":
					v := parseTOML(trial)
					valid = v.State == "valid" && len(v.Shape) > 0
				case "JSONL", "ROLLOUT":
					p := parseRecords(trial, false)
					valid = p.valid > 0 && p.invalid == 0
				}
			}
			if valid {
				if e = verifiedWrite(filepath.Join(b.Folder, "Review", r.Name+".trial.txt"), trial); e != nil {
					return e
				}
				r.Note += " A guess made by removing internal zero bytes is in Review. It cannot be restored automatically."
			}
		}
		if len(candidate) > 0 && missing > 0 && r.Kind == "JSONL" {
			if e = verifiedWrite(filepath.Join(b.Folder, "Review", r.Name+".intact.txt"), candidate); e != nil {
				return e
			}
			r.Note += " Intact records saved in Review."
		}
		return nil
	}
	if compressed(r.Name) {
		plain := candidate
		if r.FromBackup == "" {
			candidate, e = encodeCheckedLog(r.Name, plain)
			if e != nil {
				return e
			}
			note += " Zstandard round trip verified."
		} else {
			plain, e = decodedLive(r.Name, candidate)
			if e != nil {
				return errors.New("The compressed backup could not be verified")
			}
		}
		r.DecodedSHA256 = hash(plain)
	}
	if r.FromBackup == "" && (r.Kind == "ROLLOUT" || r.Kind == "JSONL") {
		body, er := decodedLive(r.Name, candidate)
		if er != nil || checkLogBytes(r.Name, body) != "" {
			return errors.New("The proposed log layout could not be verified. Original kept.")
		}
		if missing > 0 {
			original, er := decodedLive(r.Name, old)
			if er != nil {
				return er
			}
			audit, er := auditJSON(ctx, original, true, true)
			if er != nil || audit == nil || audit.reviewOnly() || audit.Blank > 0 || audit.invalid()-audit.Padded != missing || audit.Objects+audit.Padded != parseRecords(body, false).valid {
				return errors.New("Record counts do not match. Original kept.")
			}
			note += " " + audit.first() + " Missing content cannot be inferred."
		}
	}
	if !matchesCopy(b.original(*r), r.OldHash, r.OldSize) {
		return errors.New("The untouched copy changed. Stopping.")
	}
	if !matchesCopy(b.ready(*r), hash(candidate), int64(len(candidate))) {
		if e = verifiedWrite(b.ready(*r), candidate); e != nil {
			return e
		}
	}
	if compressed(r.Name) {
		written, e := readSystemBytes(b.ready(*r), false)
		if e != nil || !checkedLogDigest(*r, written) {
			return errors.New("The saved Zstandard copy failed verification")
		}
	}
	r.NewHash = hash(candidate)
	r.NewSize = int64(len(candidate))
	check := checkedFile(ctx, filepath.Join(b.Folder, "Ready"), r.Name)
	if check.SHA256 != r.NewHash || check.Status != healthy || !check.CanBackup {
		return errors.New("Repair did not pass a fresh check. Original retained.")
	}
	r.State = readyState
	r.Note = note
	r.Lost = missing
	// Require an explicit selection for lossy repairs, older versions and
	// zero-length files that might have been intentionally empty.
	r.Selected = missing == 0 && r.FromBackup == "" && r.OldSize > 0
	return nil
}

func checkedLogDigest(r repairItem, frame []byte) bool {
	if !compressed(r.Name) {
		return true
	}
	plain, e := decodedLive(r.Name, frame)
	return e == nil && len(plain) > 0 && r.DecodedSHA256 != "" && hash(plain) == r.DecodedSHA256
}
