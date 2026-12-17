package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// The additional checks stay outside the legacy install and salvage allowlists.
// In particular, a binary database must never go through text recovery.
func checkKind(rel string) string {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, ":\x00") {
		return ""
	}
	if k := classify(rel); k != "" {
		return k
	}
	name := strings.ToLower(filepath.Base(rel))
	for _, part := range []string{"auth", "credential", "secret", "token", "password", "private", "keyring", "cookie", "apikey", "api_key"} {
		if strings.Contains(name, part) {
			return ""
		}
	}
	dir := strings.ToLower(filepath.Dir(rel))
	if dir == "." || dir == "sqlite" {
		switch filepath.Ext(name) {
		case ".sqlite", ".sqlite3", ".db":
			return "SQLite"
		}
	}
	if dir != "." {
		return ""
	}
	if extraJSON(name) {
		if strings.HasSuffix(name, ".json.zst") {
			return "JSON"
		}
		return "JSONL"
	}
	switch filepath.Ext(name) {
	case ".json":
		return "JSON"
	case ".jsonl":
		return "JSONL"
	case ".toml":
		return "TOML"
	}
	return ""
}

// Additional container types are read-only. Discovery never adds them to
// the system repair or update allowlist.
func extraJSON(name string) bool {
	if filepath.Base(name) != name {
		return false
	}
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".ndjson") || strings.HasSuffix(name, ".json.zst") || strings.HasSuffix(name, ".jsonl.zst") || strings.HasSuffix(name, ".ndjson.zst")
}
func dbIdle(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(path + suffix); !os.IsNotExist(e) {
			return fmt.Errorf("SQLite companion %s is present or inaccessible. It may remain after shutdown. Keep the files together. Close Codex before rescanning", suffix)
		}
	}
	return nil
}

func readSystemBytes(path string, db bool) ([]byte, error) {
	if !db {
		return readBoundedPath(path)
	}
	if e := dbIdle(path); e != nil {
		return nil, e
	}
	st, e := safeExisting(path, false)
	if e != nil {
		return nil, e
	}
	if st.Size() > maxFile {
		return nil, errors.New("Database exceeds the 128 MiB snapshot limit")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !identityMatches(path, a) || a.Size() != st.Size() || !a.ModTime().Equal(st.ModTime()) {
		return nil, errors.New("Database changed before the read")
	}
	b, e := io.ReadAll(io.LimitReader(f, maxFile+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != st.Size() || len(b) > maxFile || !unchanged(f, a) {
		return nil, errors.New("Database changed while being read")
	}
	return b, dbIdle(path)
}

func extraCheck(ctx context.Context, root, rel string) Finding {
	f := Finding{Relative: rel, Kind: checkKind(rel), Status: notValidated}
	fail := func(s string) Finding {
		f.Status = notValidated
		f.Detail = s
		f.VerifiedIssue = false
		f.CanBackup = false
		return f
	}
	if f.Kind == "" || classify(rel) != "" {
		return fail("Unsupported system file")
	}
	path := filepath.Join(root, rel)
	st, e := safeExisting(path, false)
	if e != nil {
		return fail(e.Error())
	}
	f.Size, f.Modified = st.Size(), st.ModTime()
	if f.Kind == "SQLite" && (st.Size() > maxFile || dbIdle(path) != nil) {
		return inspectDatabaseSet(ctx, path, f)
	}
	if st.Size() > maxFile || (f.Kind == "TOML" && f.Size > maxTOML) {
		return fail("File exceeds this format's check limit")
	}
	if extraJSON(rel) {
		c, e := checkJSONFile(ctx, path)
		if e != nil {
			return fail(e.Error())
		}
		f.Compressed = c.Compressed
		f.Encoding = "UTF-8"
		if c.Compressed {
			f.Encoding = "Zstandard / UTF-8"
		}
		f.SHA256, f.DecodedBytes, f.ZeroBytes = c.Hash, int64(c.DecodedBytes), c.TextZeros
		f.JSON, f.Valid, f.Invalid = c.JSON, c.Good, c.Bad
		f.Detail = c.Note + " This standalone format is checked only. Use Save original only for a separate copy."
		f.Status = review
		if c.Verdict == chainPass && c.Decoded && (!c.Compressed || c.RoundTrip) {
			f.FormatOnly = true
			f.reviewable = true
		}
		return f
	}
	b, e := readSystemBytes(path, f.Kind == "SQLite")
	if e != nil {
		return fail(e.Error())
	}
	f.SHA256 = hash(b)
	if f.Kind != "SQLite" {
		if why := foreignText(b, f.Kind); why != "" {
			if !utf8.Valid(b) || signature(b) != "" {
				return fail(why)
			}
			f.hold(why)
			return f
		}
	}
	f.Encoding = "UTF-8"
	f.Status = healthy
	f.CanBackup = true
	switch {
	case len(b) == 0:
		f.Status = review
		f.Detail = "Empty file. It may be new. Check a backup if you expected content."
	case f.Kind == "SQLite":
		f.Encoding = "SQLite"
		if bytes.Count(b, []byte{0}) == len(b) {
			return fail("All bytes are zero. There is no SQLite header. This may be an uninitialized or reserved file. Compare a verified backup.")
		} else if !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) {
			return fail("No recognized SQLite header. This may be another format or an encrypted database.")
		} else {
			ok, err := databaseCheck(ctx, b)
			if err != nil {
				return fail(err.Error())
			}
			if ok {
				f.Detail = "SQLite integrity and foreign key checks passed on a private copy. Only declared relationships can be checked."
			} else {
				ok2, e2 := databaseCheck(ctx, b)
				if ok2 || e2 != nil {
					return fail("A second private database check was inconclusive. Compare a consistent backup.")
				}
				f.Status = backupNeeded
				f.Verification = "Two private SQLite reads reported structural errors."
				f.Detail = "SQLite reported a structural problem twice. Compare a verified backup."
			}
		}
	case len(bytes.Trim(b, "\x00 \t\r\n")) == 0 && bytes.IndexByte(b, 0) >= 0:
		f.Status = backupNeeded
		f.Detail = "Only zero bytes and whitespace remain. Look for a backup."
		f.ZeroBytes = bytes.Count(b, []byte{0})
	default:
		_, enc, err := decode(b)
		if err != nil || enc != "UTF-8" || !utf8.Valid(b) {
			return fail("Nonstandard or ambiguous text encoding. Inspect a backup.")
		}
		f.ZeroBytes = bytes.Count(b, []byte{0})
		if len(bytes.TrimSpace(b)) == 0 {
			f.Status = review
			f.Detail = "No content to check."
			break
		}
		switch f.Kind {
		case "JSON":
			f.JSON = &jsonAudit{}
			if f.JSON.add(b, 1, 0, false) {
				f.Detail = "Valid JSON."
				if f.JSON.Scalars > 0 {
					f.Status = review
					f.reviewable = true
					f.Detail = "Valid scalar JSON. Check whether this system file should contain an object or array."
				}
			} else {
				f.Invalid = 1
				f.Status = backupNeeded
				f.Detail = "Invalid JSON syntax. Check for an incomplete edit or use a backup."
			}
		case "TOML":
			r := parseTOML(b)
			f.Detail = r.detail()
			if r.State == "unavailable" {
				return fail(r.detail())
			}
			if r.State != "valid" || len(r.Shape) == 0 {
				f.Status = review
			}
			if f.ZeroBytes > 0 {
				f.Status = backupNeeded
				f.Detail = "Raw zero bytes in the settings file."
			}
		case "JSONL":
			r := parseRecords(b, false)
			f.JSON = r.audit
			f.Rejected = r.rejected
			f.Valid = r.valid
			f.Invalid = r.invalid
			f.Blank = r.blank
			f.NonObjects = r.nonObjects
			f.Detail = fmt.Sprintf("%d readable records, %d unreadable.", r.valid, r.invalid)
			if r.invalid > 0 {
				f.Status = partial
				if r.valid == 0 {
					f.Status = backupNeeded
				}
			} else if r.nonObjects > 0 || r.blank > 0 {
				f.Status = review
			}
			if r.invalid == 1 && b[len(b)-1] != '\n' && !strictJSON(b[bytes.LastIndexByte(b, '\n')+1:]) {
				f.Status = review
				f.Detail = "The last line may still be writing. Check again when idle."
			}
		}
	}
	if ctx.Err() != nil {
		return fail("Check canceled")
	}
	h, n, err := digestPath(path)
	after, er := safeExisting(path, false)
	if err != nil || er != nil || h != f.SHA256 || n != f.Size || !after.ModTime().Equal(f.Modified) {
		return fail("File changed during the check. Try again when idle.")
	}
	if f.Kind == "SQLite" && dbIdle(path) != nil {
		return fail("SQLite companions changed during the check. Rescan when idle and keep all files together.")
	}
	f.guardJSON()
	f.guardEvidence()
	if (f.Status == backupNeeded || f.Status == partial) && f.Kind != "SQLite" {
		if f.JSON != nil {
			confirm, err := auditJSON(ctx, b, f.Kind == "JSONL", true)
			if err != nil || confirm == nil || confirm.jsonCounts != f.JSON.jsonCounts {
				f.hold("Two JSON checks disagreed. No repair is authorized.")
				return f
			}
		}
		f.Verification = "Stable SHA-256 and invalid raw NULs in decoded text."
	}
	f.VerifiedIssue = f.Status == backupNeeded || f.Status == partial
	return f
}

func checkedFile(ctx context.Context, root, rel string) Finding {
	var f Finding
	if classify(rel) != "" {
		f = reviewTail(ctx, root, inspectState(ctx, root, rel, nil))
	} else {
		f = extraCheck(ctx, root, rel)
	}
	if f.Kind == "TOML" && f.VerifiedIssue && f.ZeroBytes > 0 {
		f.Detail = fmt.Sprintf("The settings contain %d zero byte(s). Check for trailing padding or compare a backup.", f.ZeroBytes)
	}
	f.Assessment = fileLabel(f)
	return f
}

// An unfinished JSON line can be an ordinary in-progress write. The narrow
// exception here needs two stable reads and actual zero padding outside a
// complete record, or a last line consisting solely of zero padding.
func reviewTail(ctx context.Context, root string, f Finding) Finding {
	if f.JSON.reviewOnly() || f.Compatibility != "" {
		return f
	}
	if f.Kind != "ROLLOUT" && f.Kind != "JSONL" || (f.Status != review && !f.VerifiedIssue) || f.Invalid != 1 || f.ZeroBytes == 0 || f.Size > maxFile || f.DecodedBytes > maxFile || !streamUTF8(f.Encoding) {
		return f
	}
	b, e := readState(root, f.Relative)
	if e != nil || hash(b) != f.SHA256 {
		return f
	}
	d, e := decodedLive(f.Relative, b)
	if e != nil || len(d) == 0 || d[len(d)-1] == '\n' {
		return f
	}
	last := d[bytes.LastIndexByte(d, '\n')+1:]
	if bytes.IndexByte(last, 0) < 0 || (!zeroPaddingRecord(last) && !objectRecord(bytes.Trim(last, " \t\r\x00"))) {
		return f
	}
	g := streamPass(ctx, root, f.Relative, true, nil, nil)
	if !sameVerdict(f, g) {
		return f
	}
	if !f.VerifiedIssue {
		f.Status = partial
		f.VerifiedIssue = true
	}
	lineNumber := bytes.Count(d, []byte{'\n'}) + 1

	f.Pattern = "Trailing NUL bytes"
	f.Detail = fmt.Sprintf("%d trailing NUL bytes on line %d. %d readable records. A backup may contain more.", len(d)-len(bytes.TrimRight(d, "\x00")), lineNumber, f.Valid)
	if !bytes.HasSuffix(d, []byte{0}) {
		f.Pattern = "NUL padding"
		f.Detail = "NUL padding outside the last record. Check the original before restoring."
	}
	if f.RepairBlock != "" {
		f.Detail += " " + f.RepairBlock
	}
	return f
}
func fileLabel(f Finding) string {
	if f.approvedBackup() {
		return approvedLabel
	}
	return scanLabel(f)
}
func scanLabel(f Finding) string {
	switch {
	case f.RepairBlock != "" && f.VerifiedIssue:
		return "Format error"
	case f.Status == readable:
		return "Readable"
	case f.FormatOnly:
		return "Format valid"
	case f.Database != nil && f.Database.Passed:
		return "Check only"
	case f.Compatibility != "":
		return "Needs review"
	case f.Status == healthy:
		if f.Kind == "SQLite" || classify(f.Relative) != "" {
			return "Verified"
		}
		return "Format valid"
	case f.VerifiedIssue && f.Status == partial && f.Valid > 0:
		return "Recoverable"
	case f.VerifiedIssue:
		return "Damaged"
	case f.Status == notValidated && (strings.Contains(f.Detail, "Detected ") || strings.Contains(f.Detail, "header mismatch") || strings.Contains(f.Detail, "Unsupported")):
		return "Unsupported"
	default:
		return "Needs review"
	}
}
func checkFiles(ctx context.Context, root string, progress func(string, int, int)) (ScanResult, error) {
	return checkFilesLive(ctx, root, progress, nil)
}

// The UI receives uncommitted discovery and check events. Only the final
// result returned on success is eligible for backup or repair.
type checkNotice struct {
	Stage        string
	Index, Total int
	File         Finding
}

func checkFilesLive(ctx context.Context, root string, progress func(string, int, int), notice func(checkNotice), caches ...*scanIndex) (ScanResult, error) {
	ix := firstIndex(caches)
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}
	path, err := safeRoot(root)
	if err != nil {
		return ScanResult{}, err
	}
	s := ScanResult{Version: version, Root: path, At: time.Now(), Findings: []Finding{}}
	count := 0
	found := func(name string) {
		if notice != nil {
			notice(checkNotice{"Queued", count, 0, Finding{Relative: name, Kind: checkKind(name)}})
		}
		count++
	}
	files, warnings := discoverState(ctx, path, found)
	s.Warnings = warnings
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}
	var extra []string
	for _, sub := range []string{".", "sqlite"} {
		p := filepath.Join(s.Root, sub)
		if _, err := safeExisting(p, true); err != nil {
			if !os.IsNotExist(err) {
				s.Warnings = append(s.Warnings, err.Error())
			}
			continue
		}
		files, err := os.ReadDir(p)
		if err != nil {
			s.Warnings = append(s.Warnings, err.Error())
			continue
		}
		for _, d := range files {
			rel := filepath.Join(sub, d.Name())
			if !d.IsDir() && classify(rel) == "" && checkKind(rel) != "" {
				if ctx.Err() != nil {
					return ScanResult{}, ctx.Err()
				}
				extra = append(extra, rel)
				found(rel)
			}
		}
	}
	files = append(files, extra...)
	for i, rel := range files {
		if ctx.Err() != nil {
			return ScanResult{}, ctx.Err()
		}
		if notice != nil {
			notice(checkNotice{"Checking", i, len(files), Finding{Relative: rel, Kind: checkKind(rel)}})
		}
		if progress != nil {
			progress(rel, i+1, len(files))
		}
		if ctx.Err() != nil {
			return ScanResult{}, ctx.Err()
		}
		f := ix.check(ctx, s.Root, rel, false)
		if ctx.Err() != nil {
			return ScanResult{}, ctx.Err()
		}
		s.Findings = append(s.Findings, f)
		if notice != nil {
			notice(checkNotice{"Checked", i, len(files), f})
		}
	}
	sort.SliceStable(s.Findings, func(i, j int) bool {
		a, b := s.Findings[i], s.Findings[j]
		rank := func(f Finding) int {
			if f.VerifiedIssue {
				return 0
			}
			if f.Status == healthy || f.Status == readable {
				return 2
			}
			return 1
		}
		return rank(a) < rank(b)
	})
	return s, ctx.Err()
}

type snapshotResult struct {
	Folder  string
	Created time.Time
	Files   []string
	Skipped []string
	Bytes   int64
}

// A backup always has a new directory. A chat backup includes both archives
// and active rollouts regardless of current screen filters, including damaged
// but readable logs. Only files independently validated later can be restored.
func saveSnapshot(ctx context.Context, s ScanResult, out string, chats bool, progress func(string, int, int)) (snapshotResult, error) {
	res := snapshotResult{Created: time.Now()}
	dir, e := storeRoot(out, s.Root)
	if e != nil {
		return res, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return res, e
	}
	defer unlock()
	parent := filepath.Join(dir, "snapshots")
	if e = safeMkdir(parent); e != nil {
		return res, e
	}
	tmp, e := os.MkdirTemp(parent, ".saving-")
	if e != nil {
		return res, e
	}
	defer os.RemoveAll(tmp)
	for i, f := range s.Findings {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if chats && f.Kind != "ROLLOUT" && !strings.EqualFold(f.Relative, "session_index.jsonl") {
			continue
		}
		if progress != nil {
			progress(f.Relative, i+1, len(s.Findings))
		}
		if e = saveSnapshotFile(ctx, s.Root, tmp, f, chats); e != nil {
			res.Skipped = append(res.Skipped, f.Relative+" - "+e.Error())
			continue
		}
		res.Files = append(res.Files, f.Relative)
		res.Bytes += f.Size
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if len(res.Files) == 0 {
		return res, errors.New("No eligible files were copied. Check the selected folder and scan results.")
	}
	res.Skipped = append(res.Skipped, s.Warnings...)
	dest := filepath.Join(parent, res.Created.Format("2006-01-02 150405")+"-"+strings.TrimPrefix(filepath.Base(tmp), ".saving-"))
	res.Folder = dest
	if e = jsonNew(filepath.Join(tmp, "Backup-report.txt"), res); e != nil {
		return res, e
	}
	if e = os.Rename(tmp, dest); e != nil {
		return res, e
	}
	return res, nil
}

func saveSnapshotFile(ctx context.Context, root, tmp string, f Finding, chats bool) error {
	if checkKind(f.Relative) == "" || f.Kind != checkKind(f.Relative) || !f.CanBackup || f.SHA256 == "" || (!chats && f.Status != healthy) {
		return errors.New("Not eligible for this backup")
	}
	dest := filepath.Join(tmp, f.Relative)
	if classify(f.Relative) != "" {
		if !chats && !streamTrusted(f) {
			return errors.New("File needs review")
		}
		return copyRaw(root, f, dest)
	}
	fresh := extraCheck(ctx, root, f.Relative)
	if !sameVerdict(f, fresh) || fresh.Status != healthy {
		return errors.New("File changed since the check")
	}
	b, err := readSystemBytes(filepath.Join(root, f.Relative), f.Kind == "SQLite")
	if err != nil || hash(b) != f.SHA256 {
		return errors.New("Could not verify source")
	}
	return verifiedWrite(dest, b)
}

func saveAllChats(ctx context.Context, root, out string, progress func(string, int, int)) (snapshotResult, error) {
	r, e := safeRoot(root)
	if e != nil {
		return snapshotResult{}, e
	}
	rels, warnings := enumerateContext(ctx, r)
	s := ScanResult{Root: r, Warnings: warnings}
	for i, rel := range rels {
		if ctx.Err() != nil {
			return snapshotResult{}, ctx.Err()
		}
		if classify(rel) != "ROLLOUT" && rel != "session_index.jsonl" {
			continue
		}
		if progress != nil {
			progress(rel, i+1, len(rels))
		}
		path := filepath.Join(r, rel)
		// Raw backup may preserve a truncated compressed file which cannot decode.
		h, n, err := digestSalvagePath(ctx, path)
		st, err2 := safeExisting(path, false)
		if err != nil || err2 != nil || n > deepSourceLimit {
			s.Warnings = append(s.Warnings, rel+" - unreadable or exceeds 4 GiB")
			continue
		}
		s.Findings = append(s.Findings, Finding{Relative: rel, Kind: classify(rel), SHA256: h, Size: n, Modified: st.ModTime(), CanBackup: true})
	}
	return saveSnapshot(ctx, s, out, true, progress)
}
