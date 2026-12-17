package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// A hand-made copy is a read-only input. Never register it as an output store.
// The window may change either of the other folders after the picker closes.
var protectedCopy atomic.Pointer[string]

func checkSeparation(root, out, copyRoot string) error {
	if copyRoot == "" {
		return nil
	}
	cp, err := canonical(copyRoot)
	if err != nil || !filepath.IsAbs(copyRoot) || filepath.Dir(cp) == cp {
		return errors.New("Choose the copied Codex folder itself")
	}
	if root != "" {
		live, e := canonical(root)
		if e != nil || within(cp, live) || within(live, cp) || sameFolder(cp, live) {
			return errors.New("Choose an earlier copy outside the current Codex folder")
		}
	}
	if out != "" {
		dest, e := canonical(out)
		if e != nil || within(dest, cp) || sameFolder(cp, dest) || (within(cp, filepath.Join(dest, "CodexRecovery-store")) && !recognizedBackup(dest, root, cp)) {
			return errors.New("Choose a separate Save copies in folder outside the backup. For a manual copy, you can also use File > Open backup folder")
		}
		if within(cp, dest) {
			part, _ := filepath.Rel(dest, cp)
			location := strings.ToLower(filepath.ToSlash(part))
			if strings.HasPrefix(location, "codexrecovery-repairs-") || strings.HasPrefix(location, strings.ToLower(copiesDirectory)+"/codexrecovery-repairs-") {
				return errors.New("Keep the earlier copy outside recovery work folders")
			}
		}
	}
	return nil
}

func sameFolder(a, b string) bool {
	x, ex := os.Stat(a)
	y, ey := os.Stat(b)
	return ex == nil && ey == nil && os.SameFile(x, y)
}

type earlierMatch struct {
	Root, Relative, Target, OldHash, SHA256 string
	Modified                                time.Time
	Size                                    int64
	Records, Intact                         int
	Usable, InspectOnly                     bool
	Summary, Detail                         string
}

func (m earlierMatch) path() string { return filepath.Join(m.Root, m.Relative) }
func (m earlierMatch) date() string { return m.Modified.Local().Format("2006-01-02 15:04") }
func (m earlierMatch) description() string {
	if m.Summary == "" {
		return ""
	}
	s := m.Summary
	if !m.Modified.IsZero() {
		s += "    /    Modified " + m.date()
	}
	if m.Detail != "" {
		s += "\r\n" + m.Detail
	}
	if m.Relative != "" {
		s += "\r\n" + m.path()
	}
	return s
}

type earlierResults struct {
	Checked int
	Checks  map[string]chainFinding
	Plan    *updatePlan
	Items   map[string]earlierMatch
	Warning string
	Found   int
}

func (res earlierResults) lookup(name, digest string) earlierMatch {
	if m, ok := res.Items[name]; ok && m.OldHash == digest {
		return m
	}
	return earlierMatch{}
}
func (res earlierResults) report() string {
	if res.Warning != "" {
		return res.Warning
	}
	return fmt.Sprintf("%d of %d eligible files have a backup option.", res.Found, len(res.Items))
}

// Search only the known Codex session layout. Other kinds must occupy the
// identical relative path. A moved rollout needs an exact session UUID.
func earlierKey(rel string) string {
	if classify(rel) != "ROLLOUT" {
		return rootKey(rel)
	}
	if id := sessionID(filepath.Base(rel)); id != "" {
		return "session:" + id
	}
	if compressed(rel) {
		rel = rel[:len(rel)-4]
	}
	return rootKey(rel)
}

func compareEarlier(ctx context.Context, root, out, dir string, scan ScanResult, b repairBatch, progress func(string, int, int), inventory ...*ScanResult) (earlierResults, error) {
	var res earlierResults
	if dir == "" {
		return res, nil
	}
	if err := checkSeparation(root, out, dir); err != nil {
		res.Warning = err.Error()
		return res, nil
	}
	cp, err := safeRoot(dir)
	if err != nil {
		res.Warning = "Backup folder unavailable. Reconnect it or choose a different copy."
		return res, nil
	}
	var targets []repairItem
	base := root
	if b.Folder != "" {
		if rootKey(root) != rootKey(b.Root) || rootKey(out) != rootKey(b.Out) {
			return res, errors.New("Recovery folders changed")
		}
		base = filepath.Join(b.Folder, "Originals")
		for _, r := range b.Items {
			if r.Held && r.OriginalSaved && repairAllowed(r.Name) && r.Kind == checkKind(r.Name) {
				targets = append(targets, r)
			}
		}
	} else if rootKey(root) == rootKey(scan.Root) {
		for _, f := range scan.Findings {
			if candidateTarget(f) {
				targets = append(targets, repairItem{Name: f.Relative, Kind: f.Kind, OldHash: f.SHA256, OldSize: f.Size})
			}
		}
	}
	res.Items = make(map[string]earlierMatch)
	sessions := map[string][]string{}
	for _, r := range targets {
		if r.Kind == "ROLLOUT" {
			sessions[earlierKey(r.Name)] = nil
		}
	}
	if len(sessions) > 0 {
		if progress != nil {
			progress("Looking for matching sessions in the backup", 0, len(targets))
		}
		record := func(rel string) {
			if k := earlierKey(rel); classify(rel) == "ROLLOUT" {
				if a, ok := sessions[k]; ok {
					sessions[k] = append(a, rel)
				}
			}
		}
		var warnings []string
		if len(inventory) > 0 && inventory[0] != nil && inventory[0].Root == cp {
			// Reuse the namespace just discovered by the two-folder check.
			// inspectEarlier still verifies every proposed recovery file.
			for _, f := range inventory[0].Findings {
				record(f.Relative)
			}
			warnings = inventory[0].Warnings
		} else {
			_, warnings = discoverState(ctx, cp, record)
		}
		if len(warnings) > 0 {
			res.Warning = "Some backup paths could not be checked. Review the matches individually."
		}
	}
	for i, r := range targets {
		if ctx.Err() != nil {
			return earlierResults{}, ctx.Err()
		}
		if progress != nil {
			progress("Comparing backup   "+r.Name, i+1, len(targets))
		}
		path := r.Name
		if r.Kind == "ROLLOUT" {
			choices := sessions[earlierKey(r.Name)]
			if len(choices) != 1 {
				msg := "No matching session"
				if len(choices) > 1 {
					msg = "Multiple copies found"
				}
				m := earlierMatch{Target: r.Name, OldHash: r.OldHash, Summary: msg}
				if len(choices) > 1 {
					m.Detail = "Choose a folder with one unambiguous copy of this chat."
				}
				res.Items[r.Name] = m
				continue
			}
			path = choices[0]
		}
		m, _ := inspectEarlier(ctx, base, cp, r, path)
		res.Items[r.Name] = m
		if m.Usable {
			res.Found++
		}
	}
	if ctx.Err() != nil {
		return earlierResults{}, ctx.Err()
	}
	return res, nil
}

func inspectEarlier(ctx context.Context, originalRoot, cp string, r repairItem, rel string) (earlierMatch, []byte) {
	m := earlierMatch{Root: cp, Relative: rel, Target: r.Name, OldHash: r.OldHash}
	reject := func(reason string, detail string) (earlierMatch, []byte) {
		m.Summary = reason
		m.Detail = detail
		return m, nil
	}
	if !repairAllowed(r.Name) || r.Kind != checkKind(r.Name) || !repairAllowed(rel) || checkKind(rel) != r.Kind || earlierKey(rel) != earlierKey(r.Name) || !within(m.path(), cp) {
		return reject("Different file", "")
	}
	st, e := safeExisting(m.path(), false)
	if os.IsNotExist(e) {
		return reject("No matching file", "")
	}
	if e != nil {
		return reject("Backup unavailable", "Choose an accessible copy without links.")
	}
	m.Modified, m.Size = st.ModTime(), st.Size()
	if m.Size == 0 || m.Size > maxFile {
		return reject("Empty or too large", "Backup files must be nonempty and at most 128 MiB.")
	}
	if e = canRestoreHere(cp, repairItem{Name: rel, Kind: r.Kind}); e != nil {
		return reject("Backup needs review", e.Error())
	}
	f := checkedFile(ctx, cp, rel)
	if ctx.Err() != nil || f.Status != healthy || !f.CanBackup || f.DecodedBytes > maxFile || f.SHA256 == "" || f.SHA256 == r.OldHash {
		return reject("Backup failed checks", f.Detail)
	}
	db := r.Kind == "SQLite"
	if r.OldHash == "" {
		if _, e := validatedUpdateBytes(ctx, cp, f); e != nil {
			return reject("Backup needs review", "Could not validate the candidate independently.")
		}
		return reject("Backup for review", "A matching backup passed its own checks. The original could not be fully verified, so replacement is blocked.")
	}
	old, e := readSystemBytes(filepath.Join(originalRoot, r.Name), db)
	if e != nil || hash(old) != r.OldHash || int64(len(old)) != r.OldSize {
		return reject("Original changed", "Check the current files again.")
	}
	data, e := readSystemBytes(m.path(), db)
	if e != nil || hash(data) != f.SHA256 || int64(len(data)) != m.Size {
		return reject("Backup changed", "Compare the folder again.")
	}
	m.SHA256 = f.SHA256
	m.Detail = "Same path and valid format. Check the profile and date. Newer changes may be missing."
	switch r.Kind {
	case "JSON":
		body := bytes.TrimSpace(data)
		if len(body) == 0 || body[0] != '{' && body[0] != '[' || !strictJSON(data) {
			return reject("Unexpected JSON", "Expected a JSON object or array.")
		}
		if a := bytes.Trim(old, " \t\n\r\x00"); len(a) > 0 && (a[0] == '{' || a[0] == '[') && a[0] != body[0] {
			return reject("Different JSON structure", "")
		}
	case "TOML":
		if v := parseTOML(data); v.State != "valid" || len(v.Shape) == 0 {
			return reject("No valid settings", "")
		}
	case "ROLLOUT", "JSONL":
		var plain []byte
		if len(old) > 0 && !zeroPaddingRecord(old) {
			plain, e = decodedLive(r.Name, old)
			if e != nil {
				return reject("Cannot compare records", "The damaged log could not be decoded. Try File > Extract readable text first.")
			}
		}
		next, e := decodedLive(rel, data)
		if e != nil {
			return reject("Cannot read backup", "")
		}
		count, intact, why := compareRecords(ctx, r.Name, plain, next)
		m.Records, m.Intact = count, intact
		if why != "" {
			return reject("Backup blocked", why)
		}
		m.Detail = fmt.Sprintf("%d backup records. All %d readable records match in place. Unreadable content may differ.", count, intact)
		if intact == 0 {
			m.Detail = fmt.Sprintf("%d backup records. No readable original records to compare. Confirm the profile and date.", count)
		}
		if compressed(r.Name) != compressed(rel) {
			data = next
			if compressed(r.Name) {
				data, e = encodeCheckedLog(r.Name, next)
				if e != nil {
					return reject("Conversion failed", "Could not verify the compressed copy.")
				}
			}
		}
	}
	if len(data) == 0 || len(data) > maxFile || hash(data) == r.OldHash {
		return reject("No usable change", "")
	}
	m.Usable = true
	m.Summary = "Backup found"
	if len(old) == 0 {
		m.InspectOnly = true
		m.Summary = "Earlier copy available"
		m.Detail = "Empty files can be intentional. Compare this copy before deciding. Replacement is blocked. " + m.Detail
		return m, nil
	}
	return m, data
}

// Reject divergent logs even when the filename, length and timestamps match.
// A valid object padded at its edges still counts as readable. Never delete
// embedded NULs to invent a match. Extra records at the end are acceptable.
func compareRecords(ctx context.Context, name string, old, next []byte) (count, intact int, reason string) {
	old = bytes.TrimPrefix(old, []byte{0xef, 0xbb, 0xbf})
	rollout := classify(name) == "ROLLOUT"
	shape := newLogShape(name)
	for len(next) > 0 {
		if ctx.Err() != nil {
			return count, intact, "Comparison canceled."
		}
		y := bytes.Trim(lineFrom(&next), " \t\r")
		count++
		if len(y) > maxRecord || !objectRecord(y) {
			return count, intact, fmt.Sprintf("Invalid backup record at line %d.", count)
		}
		if rollout && bytes.Contains(y, []byte("session_meta")) {
			shape.read(y, int64(count))
			if shape.issue != "" {
				return count, intact, shape.issue
			}
		}
		if len(old) > 0 {
			x := bytes.Trim(lineFrom(&old), " \t\r\x00")
			if objectRecord(x) {
				intact++
				if !bytes.Equal(x, y) {
					return count, intact, fmt.Sprintf("Record %d differs. Restoring could replace readable messages.", count)
				}
			}
		}
	}
	if count == 0 {
		return 0, 0, "No usable records."
	}
	if len(bytes.Trim(old, " \t\r\n\x00")) > 0 {
		return count, intact, "Backup ends early. Restoring could lose newer records."
	}
	return count, intact, ""
}
