package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type updateReceipt struct {
	verified                                      map[string]Finding
	failed                                        map[string]bool
	Folder, Report, Previous                      string
	Added, Replaced, Retained, Unchanged, Skipped int
	Problems                                      []string
	Entries                                       []updateEntry
}

func (r updateReceipt) summary() string {
	return fmt.Sprintf("%d new, %d replaced, %d unchanged, %d kept from backup, %d skipped. %d access warnings.", r.Added, r.Replaced, r.Unchanged, r.Retained, r.Skipped, len(r.Problems))
}
func (p *updatePlan) prompt(out string) string {
	dst := "Create a protected Current backup under\n" + out + "\n\nThe selected source folder stays unchanged. Eligible files found only in the backup will be carried forward."
	if managedBackup(out, p.Live.Root, p.Backup.Root) {
		dst = "Update this app-managed backup?\n" + p.Backup.Root + "\n\nEach replacement keeps a verified copy in Previous. Unchanged files stay in place."
	}
	if n := p.reviewCount(); n > 0 {
		dst += fmt.Sprintf("\n\nRows cleared by you    %d\nThe report keeps the original findings.", n)
	}
	return dst + "\n\n" + p.summary() + "\n\nThe report covers both folders. This includes all eligible files regardless of repair checkboxes. Backups can contain private data. No current Codex files will be changed."
}

func verifiedInput(ctx context.Context, base string, f Finding, reviews approvalBook) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.Relative == "" || !filepath.IsLocal(f.Relative) || checkKind(f.Relative) != f.Kind || f.Kind == "" {
		return nil, errors.New("Unsupported input")
	}
	fresh := checkedFile(ctx, base, f.Relative)
	if !sameVerdict(f, fresh) || fresh.VerifiedIssue != f.VerifiedIssue {
		return nil, errors.New("File changed since the scan. Check again")
	}
	if f.approvedBackup() {
		reviews.attach(base, &fresh)
		if !fresh.approvedBackup() || !f.approvedAt.Equal(fresh.approvedAt) {
			return nil, errors.New("Approval changed. Rescan this file")
		}
	}
	return validatedUpdateBytes(ctx, base, fresh)
}

func applyUpdateFile(ctx context.Context, p *updatePlan, r updateEntry, receipt *updateReceipt, inPlace bool, out string, reviews approvalBook) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !filepath.IsLocal(r.Name) || checkKind(r.Name) == "" || r.Live.Relative != "" && rootKey(r.Name) != rootKey(r.Live.Relative) || r.Backup.Relative != "" && rootKey(r.Name) != rootKey(r.Backup.Relative) {
		return "", errors.New("Name mismatch")
	}
	if !r.writesLive() && r.Decision != noChange && r.Decision != retainGood {
		return "", errors.New(r.Why)
	}
	backed := r.Backup.Relative != ""
	if inPlace && backed && !r.writesLive() {
		// Nothing to stage, hash, update or archive for this row.
		if r.Decision == noChange {
			receipt.Unchanged++
			return "Unchanged", nil
		}
		receipt.Retained++
		return "Kept existing backup", nil
	}
	var data, prior []byte
	var err error
	selected := r.Live
	if backed {
		if r.Decision == replaceBad {
			f := checkedFile(ctx, p.Backup.Root, r.Backup.Relative)
			if !f.VerifiedIssue || !sameVerdict(f, r.Backup) || f.Size > maxFile {
				return "", errors.New("The previous damage could not be confirmed")
			}
			prior, err = readSystemBytes(filepath.Join(p.Backup.Root, r.Backup.Relative), f.Kind == "SQLite")
			if err != nil || hash(prior) != f.SHA256 {
				return "", errors.New("Cannot preserve the damaged version")
			}
		} else {
			prior, err = verifiedInput(ctx, p.Backup.Root, r.Backup, reviews)
			if err != nil {
				return "", fmt.Errorf("Backup needs review. %w", err)
			}
		}
	} else if p.Backup.Root != "" {
		if _, e := os.Lstat(filepath.Join(p.Backup.Root, r.Name)); !os.IsNotExist(e) {
			return "", errors.New("Backup changed since the scan")
		}
	}
	if r.writesLive() {
		data, err = verifiedInput(ctx, p.Live.Root, r.Live, reviews)
		if err != nil {
			return "", fmt.Errorf("Current file needs review. %w", err)
		}
		// Re-evaluate the decision using the newly verified files, never a
		// previous report or a checkbox passed through the recovery workflow.
		decision, _ := decideWithBytes(ctx, p.Live.Root, p.Backup.Root, r, r.Conflict, data, prior)
		if decision != r.Decision {
			return "", errors.New("The comparison changed. Check both folders again")
		}
	}
	if !r.writesLive() {
		if !backed {
			return "", errors.New("No verified backup to retain")
		}
		selected = r.Backup
		data = prior
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	dest := filepath.Join(receipt.Folder, r.Name)
	if !within(dest, receipt.Folder) || len(data) == 0 || hash(data) != selected.SHA256 {
		return "", errors.New("Could not verify replacement bytes")
	}
	if err = guidedSibling(receipt.Folder, r.Name); err != nil {
		return "", err
	}
	if selected.Kind == "SQLite" {
		if err = dbIdle(dest); err != nil {
			return "", err
		}
	}
	replace := inPlace && backed
	if replace {
		if !managedBackup(out, p.Live.Root, receipt.Folder) || rootKey(receipt.Folder) != rootKey(p.Backup.Root) {
			return "", errors.New("Destination is no longer the active managed backup")
		}
		if !matchesCopy(dest, r.Backup.SHA256, r.Backup.Size) {
			return "", errors.New("Backup changed before saving its previous version")
		}
		previous := filepath.Join(receipt.Previous, r.Name)
		if err = verifiedWrite(previous, prior); err != nil || !matchesCopy(previous, r.Backup.SHA256, r.Backup.Size) {
			return "", errors.New("Could not verify the previous version. File left in place")
		}
		if !r.Backup.Modified.IsZero() {
			if err = os.Chtimes(previous, r.Backup.Modified, r.Backup.Modified); err != nil {
				return "", errors.New("Could not preserve the previous modification date. File left in place")
			}
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if selected.Kind == "SQLite" {
		if err = dbIdle(dest); err != nil {
			return "", err
		}
	}
	if err = atomicStore(dest, data, prior, replace); err != nil {
		return "", err
	}
	// Apply the source time to the new private copy only. Comparisons always
	// require hashes and content checks in addition to dates.
	if !selected.Modified.IsZero() && matchesCopy(dest, selected.SHA256, selected.Size) {
		if e := os.Chtimes(dest, selected.Modified, selected.Modified); e != nil {
			receipt.Problems = append(receipt.Problems, r.Name+" - modification date could not be retained")
		}
	}
	checked := (&scanIndex{}).check(context.Background(), receipt.Folder, r.Name, true)
	if selected.approvedBackup() {
		// Bind the verified, app-written destination separately. Never
		// clear another manual backup or a different path on a hash alone.
		if reviews == nil || !checked.mayApprove() || checked.SHA256 != selected.SHA256 ||
			checked.Kind != selected.Kind || checked.Size != selected.Size || checked.Status != selected.Status {
			return "", errors.New("The reviewed copy did not pass its post-write check")
		}
		reviews[approvalKey(receipt.Folder, checked.Relative)] = backupApproval{checked.Kind, checked.SHA256, selected.approvedAt}
		reviews.attach(receipt.Folder, &checked)
	} else if checked.SHA256 != selected.SHA256 || checked.Status != healthy || !checked.CanBackup {
		return "", errors.New("Post-write verification failed. Inspect the backup and the retained version")
	}
	if receipt.verified == nil {
		receipt.verified = make(map[string]Finding)
	}
	receipt.verified[rootKey(r.Name)] = checked
	if !r.writesLive() {
		receipt.Retained++
		if selected.approvedBackup() {
			return "Copied user-reviewed backup into Current", nil
		}
		return "Copied verified backup into Current", nil
	}
	if backed {
		receipt.Replaced++
		if inPlace {
			return "Updated and saved previous version", nil
		}
		return "Copied current version. Input backup retained", nil
	}
	receipt.Added++
	return "Copied new file", nil
}

func updateBackup(ctx context.Context, p *updatePlan, out string, approved bool, progress func(string, int, int)) (updateReceipt, error) {
	var result updateReceipt
	if !approved || p == nil || p.Live.Root == "" || p.Blocked != "" || len(p.Entries) == 0 {
		return result, errors.New("Check both folders and confirm the backup first")
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	root, e := safeRoot(p.Live.Root)
	if e != nil || root != p.Live.Root {
		return result, errors.New("The current folder is unavailable")
	}
	out, e = safeOutput(out, root)
	if e != nil {
		return result, e
	}
	cp := p.Backup.Root
	if e = checkSeparation(root, out, cp); e != nil {
		return result, e
	}
	if cp != "" {
		if _, e = safeRoot(cp); e != nil {
			return result, errors.New("Reconnect the backup and scan again")
		}
	}
	if p.Managed && !managedBackup(out, root, cp) {
		return result, errors.New("Managed backup changed. Check files again")
	}
	if p.noWrites() {
		if progress != nil {
			progress("No files to copy", len(p.Entries), len(p.Entries))
		}
		if ctx.Err() == nil {
			return updateReceipt{Folder: cp, Unchanged: p.Same, Retained: p.Retained, Skipped: p.Review, Entries: append([]updateEntry(nil), p.Entries...)}, nil
		}
		// An explicitly canceled run still receives a cancellation report.
	}
	store, e := storeRoot(out, root)
	if e != nil {
		return result, e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return result, e
	}
	defer unlock()
	var reviews approvalBook
	if p.reviewCount() > 0 {
		book, release, e := lockApprovals(out, root, cp)
		if e != nil {
			return result, e
		}
		defer release()
		reviews = book
	}
	inPlace := managedBackup(out, root, cp)
	base := filepath.Join(store, "updates")
	if e = safeMkdir(base); e != nil {
		return result, e
	}
	run := filepath.Dir(cp)
	if !inPlace {
		run, e = os.MkdirTemp(base, time.Now().UTC().Format("20060102-150405.000000000")+"-")
		if e != nil {
			return result, e
		}
	}
	result.Folder = filepath.Join(run, "Current")
	if e = safeMkdir(result.Folder); e != nil {
		return result, e
	}
	log, e := os.MkdirTemp(run, "Report-"+time.Now().Format("20060102-150405")+"-")
	if e != nil {
		return result, e
	}
	result.Report = filepath.Join(log, "Backup-report.csv")
	result.Previous = filepath.Join(run, "Previous", filepath.Base(log))
	result.Problems = append(result.Problems, p.Live.Warnings...)
	result.Problems = append(result.Problems, p.Backup.Warnings...)
	result.Entries = append([]updateEntry(nil), p.Entries...)
	result.failed = make(map[string]bool)
	for i := range result.Entries {
		r := &result.Entries[i]
		if ctx.Err() != nil {
			r.Outcome = "Canceled before this file"
			result.Skipped++
			continue
		}
		if progress != nil && (!inPlace || r.writesLive() || i == 0) {
			progress("Verifying backup   "+r.Name, i+1, len(result.Entries))
		}
		outcome, err := applyUpdateFile(ctx, p, *r, &result, inPlace, out, reviews)
		if err != nil {
			result.Skipped++
			if r.writesLive() || !inPlace && (r.Decision == noChange || r.Decision == retainGood) {
				result.failed[rootKey(r.Name)] = true
			}
			outcome = "Skipped. " + err.Error()
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				outcome = "Canceled before this file"
			}
		}
		r.Outcome = outcome
	}
	if reviews != nil {
		for _, f := range result.verified {
			if f.approvedBackup() {
				if err := reviews.save(out); err != nil {
					result.Problems = append(result.Problems, "Backup bytes saved but approval could not be saved. Recheck the backup before using it.")
					for k, v := range result.verified {
						if v.approvedBackup() {
							v.approvedAt = time.Time{}
							v.Assessment = fileLabel(v)
							result.verified[k] = v
						}
					}
				}
				break
			}
		}
	}
	if err := writeUpdateReport(p, result, log); err != nil {
		return result, fmt.Errorf("Could not finish the report. Inspect %s. %w", log, err)
	}
	if !inPlace && ctx.Err() == nil && result.Added+result.Retained+result.Replaced > 0 {
		if e = verifiedWrite(filepath.Join(run, "Source-id.txt"), []byte(hash([]byte(rootKey(root))))); e != nil {
			return result, e
		}
	}
	return result, ctx.Err()
}

func writeUpdateReport(p *updatePlan, result updateReceipt, log string) error {
	err := createCSV(context.Background(), log, filepath.Base(result.Report), func(write csvRow) error {
		if e := write("Relative path", "Result", "Decision", "Reason", "Current health", "Backup health", "Current bytes", "Backup bytes", "Current SHA-256", "Backup SHA-256", "Current detail", "Backup detail"); e != nil {
			return e
		}
		health := func(f Finding) string {
			if f.approvedBackup() {
				return approvedLabel + " by user (" + scanLabel(f) + ")"
			}
			if s := healthIssue(f); s != "" {
				return s
			}
			return "Passed"
		}
		size := func(f Finding) string {
			if f.Relative == "" {
				return ""
			}
			return strconv.FormatInt(f.Size, 10)
		}
		for _, r := range result.Entries {
			a, b := r.Live, r.Backup
			if e := write(r.Name, r.Outcome, r.Decision, r.Why, health(a), health(b), size(a), size(b), a.SHA256, b.SHA256, a.Detail, b.Detail); e != nil {
				return e
			}
		}
		for _, x := range p.Export {
			if e := write("ChatGPT / "+x.Name, "Checked separately", x.Status, x.Reason, x.Status, "Import digest", strconv.FormatInt(x.Size, 10), "", x.Actual, x.Expected, "", ""); e != nil {
				return e
			}
		}
		for _, x := range result.Problems {
			if e := write("", "Access warning", "Needs review", x, "", "", "", "", "", "", "", ""); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var text strings.Builder
	fmt.Fprintf(&text, productName+" %s\r\n%s\r\n\r\nCurrent files\r\n%s\r\n\r\nBackup checked\r\n%s\r\n\r\nBackup output\r\n%s\r\n\r\nPrevious versions when replaced\r\n%s\r\n\r\n", version, result.summary(), p.Live.Root, p.Backup.Root, result.Folder, result.Previous)
	for _, r := range result.Entries {
		fmt.Fprintf(&text, "%s   %s\r\n    %s\r\n", r.Outcome, r.Name, r.Why)
		if r.Live.approvedBackup() {
			fmt.Fprintf(&text, "    Current file    %s\r\n    %s\r\n", r.Live.approvalNote(), r.Live.Detail)
		}
		if r.Backup.approvedBackup() {
			fmt.Fprintf(&text, "    Backup file    %s\r\n    %s\r\n", r.Backup.approvalNote(), r.Backup.Detail)
		}
	}
	if len(p.Export) > 0 {
		fmt.Fprintf(&text, "\r\n%s\r\n", p.exportSummary())
		for _, x := range p.Export {
			fmt.Fprintf(&text, "%s    %s    %s\r\n", x.Name, x.Status, x.Reason)
		}
	}
	for _, msg := range result.Problems {
		fmt.Fprintf(&text, "Needs review   %s\r\n", msg)
	}
	return verifiedWrite(filepath.Join(log, "Backup-report.txt"), []byte(text.String()))
}
