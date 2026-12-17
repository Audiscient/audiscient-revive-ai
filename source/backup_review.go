package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	approvedLabel = "Cleared"
	approveAction = "Clear review"
	revokeAction  = "Reopen review"
)

// A backup decision is independent of the legacy repair-only PASSED flag.
// Each key is bound to the canonical folder and one exact relative name.
// Files are checked again before approval, before copying and after writing.
type backupApproval struct {
	Kind, SHA256 string
	At           time.Time
}
type approvalBook map[string]backupApproval

func approvalKey(root, rel string) string {
	return hash([]byte(rootKey(filepath.Clean(root)) + "\x00" + rel))
}
func (f Finding) mayApprove() bool {
	if !f.reviewable || (f.Status != review && f.Status != readable) || f.VerifiedIssue ||
		f.CanInstall || f.CanIsolate || f.RepairBlock != "" || f.SHA256 == "" || f.Size <= 0 ||
		f.Size > maxFile || f.DecodedBytes > maxFile || f.ZeroBytes != 0 || f.Diagnostics.TextNUL != 0 ||
		f.Invalid != 0 || f.Blank != 0 || f.NonObjects != 0 || f.Database != nil ||
		f.Kind == "" || checkKind(f.Relative) != f.Kind || f.Decision != "" ||
		f.Encoding != "UTF-8" && f.Encoding != "Zstandard / UTF-8" {
		return false
	}
	if f.Kind == "TOML" {
		return f.Size <= maxTOML
	}
	if f.JSON == nil || f.JSON.invalid() != 0 || f.JSON.uncertain() != 0 || f.JSON.Blank != 0 || f.JSON.valid() == 0 {
		return false
	}
	switch f.Kind {
	case "JSON":
		return f.JSON.valid() == 1
	case "JSONL", "ROLLOUT":
		return f.JSON.Objects > 0 && f.JSON.valid() == f.JSON.Objects
	}
	return false
}
func (f Finding) approvedBackup() bool { return !f.approvedAt.IsZero() && f.mayApprove() }
func (f Finding) approvalCaption() string {
	if f.approvedBackup() {
		return revokeAction
	}
	if f.mayApprove() {
		return approveAction
	}
	return ""
}
func (m approvalBook) attach(root string, f *Finding) {
	f.approvedAt = time.Time{}
	if f.mayApprove() {
		if a, ok := m[approvalKey(root, f.Relative)]; ok && a.SHA256 == f.SHA256 && a.Kind == f.Kind && !a.At.IsZero() {
			f.approvedAt = a.At
		}
	}
	f.Assessment = fileLabel(*f)
}
func (m approvalBook) apply(s ScanResult) {
	for i := range s.Findings {
		m.attach(s.Root, &s.Findings[i])
	}
}
func approvalDir(out string) string {
	return filepath.Join(out, "CodexRecovery-store", "Backup reviews")
}
func approvalPath(out string) string { return filepath.Join(approvalDir(out), "approvals.json") }
func readApprovals(out string) (approvalBook, error) {
	m := approvalBook{}
	if !filepath.IsAbs(out) {
		return m, errors.New("Choose where to save copies first")
	}
	p := approvalPath(out)
	st, e := safeExisting(p, false)
	if os.IsNotExist(e) {
		return m, nil
	}
	if e != nil {
		return nil, e
	}
	if st.Size() > 8<<20 {
		return nil, errors.New("Review history exceeds the size limit")
	}
	b, e := existingBytes(p)
	if e != nil {
		return nil, e
	}
	if !strictJSON(b) || json.Unmarshal(b, &m) != nil || m == nil {
		return nil, errors.New("Backup reviews could not be verified. No approvals applied")
	}
	return m, nil
}

// Unreadable decisions never authorize a backup. A scan remains available
// if the chosen output drive is offline.
func loadApprovals(out string) approvalBook {
	m, e := readApprovals(out)
	if e != nil {
		return nil
	}
	return m
}
func lockApprovals(out string, sources ...string) (approvalBook, func(), error) {
	dir := approvalDir(out)
	if !filepath.IsAbs(out) {
		return nil, nil, errors.New("Choose a save folder first")
	}
	if _, e := safeExisting(out, true); e != nil {
		return nil, nil, e
	}
	for _, root := range sources {
		if root == "" {
			continue
		}
		if _, e := guardedDestination(out, root); e != nil {
			return nil, nil, e
		}
		if within(dir, root) || within(root, dir) || sameFolder(out, root) {
			return nil, nil, errors.New("Choose a location for copies outside the scanned folders")
		}
	}
	if e := safeMkdir(dir); e != nil {
		return nil, nil, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return nil, nil, e
	}
	m, e := readApprovals(out)
	if e != nil {
		unlock()
		return nil, nil, e
	}
	return m, unlock, nil
}
func (m approvalBook) save(out string) error {
	b, e := json.MarshalIndent(m, "", "  ")
	if e != nil {
		return e
	}
	if len(b)+1 > 8<<20 {
		return errors.New("Review history is full. No approval recorded")
	}
	return writeLatestManifest(approvalPath(out), m)
}

func changeApproval(ctx context.Context, out, root, other string, shown Finding, allow bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !shown.mayApprove() || allow == shown.approvedBackup() {
		return errors.New("Select a reviewable file and check its current status")
	}
	clean, e := safeRoot(root)
	if e != nil || clean != root {
		return errors.New("The scanned folder is no longer available")
	}
	if e = guidedSibling(root, shown.Relative); e != nil {
		return e
	}
	fresh := checkedFile(ctx, root, shown.Relative)
	if !fresh.mayApprove() || !sameVerdict(shown, fresh) {
		return errors.New("File or result changed. Rescan this file before reviewing it")
	}
	m, unlock, e := lockApprovals(out, root, other)
	if e != nil {
		return e
	}
	defer unlock()
	m.attach(root, &fresh)
	if !shown.approvedAt.Equal(fresh.approvedAt) {
		return errors.New("The saved decision changed. Rescan this file")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !matchesCopy(filepath.Join(root, fresh.Relative), fresh.SHA256, fresh.Size) {
		return errors.New("The source changed. Check this file again")
	}
	k := approvalKey(root, fresh.Relative)
	if allow {
		m[k] = backupApproval{fresh.Kind, fresh.SHA256, time.Now().UTC()}
	} else {
		delete(m, k)
	}
	return m.save(out)
}

func (p *updatePlan) reviewCount() int {
	n := 0
	for _, r := range p.Entries {
		if r.Live.approvedBackup() || r.Backup.approvedBackup() {
			n++
		}
	}
	return n
}
func (f Finding) approvalNote() string {
	if !f.approvedBackup() {
		return ""
	}
	return fmt.Sprintf("Cleared for backup on %s. The scan reported %s. Repair stays blocked.", f.approvedAt.Local().Format("2006-01-02 15:04"), scanLabel(f))
}

// Preserve the distinction between a reviewable layout and bytes that
// cannot be safely promoted. Never turn a manual approval into a repair.
func blockedReviewReason(f Finding) string {
	if f.mayApprove() || f.Status == healthy || f.Database != nil && f.Database.Passed {
		return ""
	}
	switch {
	case f.VerifiedIssue:
		return "Clear review is blocked by a format error. Verify offline or compare a backup."
	case f.RepairBlock != "" || f.ZeroBytes > 0 || f.Diagnostics.TextNUL > 0:
		return "Clear review is blocked because this file could not be verified. Check the evidence below."
	case f.Kind == "SQLite":
		return "Clear review requires a verified database. Close the apps and rescan this file."
	case f.SHA256 == "":
		return "Clear review needs a complete, stable read. Right-click and rescan this file."
	case f.Size == 0:
		return "Empty files cannot replace a backup. Compare an earlier copy."
	case f.Size > maxFile || f.DecodedBytes > maxFile:
		return "This file exceeds the backup limit. Keep an independent copy."
	case f.JSON != nil && (f.JSON.uncertain() > 0 || f.JSON.invalid() > 0 || f.JSON.Blank > 0):
		return "Clear review needs an unambiguous parse. Check the details and rescan when idle."
	case f.Decision != "":
		return "An earlier decision protects this file. Review that decision before backing up."
	default:
		return "Clear review is unavailable. The file’s format or identity could not be verified."
	}
}
