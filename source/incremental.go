package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Publish the already verified results of a backup. Never walk both trees
// or re-read every unchanged log just to repaint the desktop.
func afterBackup(ctx context.Context, settings, out string, old earlierResults, receipt updateReceipt) (ScanResult, earlierResults, error) {
	prev := old.Plan
	if prev == nil || !managedBackup(out, prev.Live.Root, receipt.Folder) {
		return ScanResult{}, earlierResults{}, errors.New("Backup folder changed. Check files again")
	}
	p := &updatePlan{Live: prev.Live, Backup: ScanResult{Root: receipt.Folder, At: time.Now(), Version: version}, Managed: true, Index: make(map[string]int), Export: prev.Export}
	p.Live.Findings = append([]Finding(nil), prev.Live.Findings...)
	result := old
	result.Plan = p
	result.Items = maps.Clone(old.Items)
	result.Checks = maps.Clone(old.Checks)
	sameFolder := prev.Backup.Root == receipt.Folder
	if sameFolder {
		p.Backup.Warnings = prev.Backup.Warnings
	}
	keep := make(map[string]updateEntry, len(prev.Entries))
	pos := make(map[string]int, len(p.Live.Findings))
	for i, f := range p.Live.Findings {
		pos[rootKey(f.Relative)] = i
	}
	for _, e := range prev.Entries {
		key := rootKey(e.Name)
		f, ok := receipt.verified[key]
		if ok {
			p.Backup.Findings = append(p.Backup.Findings, f)
			if e.writesLive() || e.Decision == noChange {
				e.Decision = noChange
				e.Why = "Verified current and backup copies match."
			}
			if m, yes := result.Items[e.Name]; yes && m.Root == prev.Backup.Root && m.SHA256 == f.SHA256 && m.Relative == f.Relative {
				m.Root, m.Modified = receipt.Folder, f.Modified
				result.Items[e.Name] = m
			}
		} else if sameFolder && e.Backup.Relative != "" {
			b := e.Backup
			if receipt.failed[key] {
				b = staleRow(b)
			}
			p.Backup.Findings = append(p.Backup.Findings, b)
		}
		if receipt.failed[key] {
			if i, found := pos[key]; found {
				p.Live.Findings[i] = staleRow(p.Live.Findings[i])
			}
			delete(result.Items, e.Name)
			delete(result.Checks, e.Name)
			e.Decision, e.Why = skipCheck, "Backup did not finish. Right-click and choose Rescan file."
		}
		keep[key] = e
	}
	result.Found = countMatches(result.Items)
	if e := p.compare(ctx, nil, nil, keep); e != nil {
		return ScanResult{}, earlierResults{}, e
	}
	ix := loadScanIndex(settings, p.Live.Root, out, p.Backup.Root, true)
	ix.save(ctx, p)
	return p.Live, result, ctx.Err()
}
func staleRow(f Finding) Finding {
	f.approvedAt = time.Time{}
	f.reviewable = false
	f.FormatOnly = false
	f.Status = notValidated
	f.Detail = "Changed or unavailable during the backup. Right-click and choose Rescan file."
	f.CanInstall, f.CanIsolate, f.CanBackup, f.VerifiedIssue, f.Reused = false, false, false, false, false
	f.IndexMark = nil
	return f
}

func findRow(s ScanResult, name string) (int, bool) {
	key := rootKey(name)
	for i, f := range s.Findings {
		if rootKey(f.Relative) == key {
			return i, true
		}
	}
	return -1, false
}

// A rescan bypasses the fast path for the selected relative path on each
// side. Reuse the rest of the inventory without rediscovering directories.
func refreshPath(ctx context.Context, ix *scanIndex, s ScanResult, name string) (ScanResult, Finding, error) {
	if s.Root == "" {
		return s, Finding{}, nil
	}
	if _, e := safeRoot(s.Root); e != nil {
		return s, Finding{}, e
	}
	i, found := findRow(s, name)
	if found {
		name = s.Findings[i].Relative
	}
	s.Findings = append([]Finding(nil), s.Findings...)
	if _, e := safeExisting(filepath.Join(s.Root, name), false); os.IsNotExist(e) {
		if found {
			s.Findings = append(s.Findings[:i], s.Findings[i+1:]...)
		}
		return s, Finding{}, nil
	}
	f := ix.check(ctx, s.Root, name, true)
	if found {
		s.Findings[i] = f
	} else {
		s.Findings = append(s.Findings, f)
	}
	return s, f, ctx.Err()
}

// Use only exact known candidate paths on a one-file refresh. New paths,
// moved logs and new session-ID collisions are discovered by Check files.
func rescanMatch(ctx context.Context, root, out, backup string, f Finding, prior earlierMatch, conflict bool) (earlierMatch, int) {
	if !candidateTarget(f) || conflict {
		return earlierMatch{}, 0
	}
	roots := backupHistory(ctx, root, out, backup)
	var best earlierMatch
	for _, cp := range roots {
		if ctx.Err() != nil {
			break
		}
		name := f.Relative
		if cp == prior.Root && prior.Relative != "" && earlierKey(prior.Relative) == earlierKey(name) {
			name = prior.Relative
		}
		r := repairItem{Name: f.Relative, Kind: f.Kind, OldSize: f.Size, OldHash: f.SHA256}
		m, _ := inspectEarlier(ctx, root, cp, r, name)
		if m.Usable && (!best.Usable || m.Modified.After(best.Modified)) || !best.Usable && (best.Summary == "" || m.Summary == "Backup for review") {
			best = m
		}
	}
	return best, len(roots)
}
func rescanPair(ctx context.Context, settings, out string, old earlierResults, root, name string) (earlierResults, error) {
	prev := old.Plan
	if prev == nil || prev.Blocked != "" || checkKind(name) == "" || ctx.Err() != nil {
		if ctx.Err() != nil {
			return old, ctx.Err()
		}
		return old, errors.New("Check both folders before refreshing this file")
	}
	selected := prev.Live
	if root != prev.Live.Root {
		if root == "" || root != prev.Backup.Root {
			return old, errors.New("The folder selection changed")
		}
		selected = prev.Backup
	}
	if _, found := findRow(selected, name); !found {
		return old, errors.New("Select a file in the last scan")
	}
	if err := checkSeparation(prev.Live.Root, out, prev.Backup.Root); err != nil {
		return old, err
	}
	if prev.Managed && !managedBackup(out, prev.Live.Root, prev.Backup.Root) {
		return old, errors.New("Managed backup changed. Check files again")
	}
	ix := loadScanIndex(settings, prev.Live.Root, out, prev.Backup.Root, true)
	live, f, err := refreshPath(ctx, ix, prev.Live, name)
	if err != nil {
		return old, err
	}
	backup, _, err := refreshPath(ctx, ix, prev.Backup, name)
	if err != nil {
		return old, err
	}
	reviews := loadApprovals(out)
	// Only refresh the approval for the requested pair. The rest of the
	// comparison (including the user selections) remains intact.
	if i, found := findRow(live, name); found {
		reviews.attach(live.Root, &live.Findings[i])
		f = live.Findings[i]
	}
	if i, found := findRow(backup, name); found {
		reviews.attach(backup.Root, &backup.Findings[i])
	}
	result := old
	result.Items = maps.Clone(old.Items)
	result.Checks = maps.Clone(old.Checks)
	if result.Items == nil {
		result.Items = make(map[string]earlierMatch)
	}
	if result.Checks == nil {
		result.Checks = make(map[string]chainFinding)
	}
	prior, _ := prev.entry(name)
	oldName := prior.Live.Relative
	if oldName == "" {
		oldName = name
	}
	delete(result.Items, oldName)
	delete(result.Checks, oldName)
	if f.Relative != "" && f.Status != healthy {
		m, n := rescanMatch(ctx, live.Root, out, backup.Root, f, old.Items[oldName], prior.Conflict)
		if n > 0 {
			result.Items[f.Relative] = m
			result.Checked = n
		}
		c, _ := verifyCopy(ctx, live.Root, f)
		result.Checks[f.Relative] = c
		if f.VerifiedIssue && !c.Confirmed {
			f = staleRow(f)
			f.Detail = c.Note
			i, _ := findRow(live, name)
			live.Findings[i] = f
			delete(result.Items, f.Relative)
		}
	}
	p := &updatePlan{Live: live, Backup: backup, Index: make(map[string]int), Export: prev.Export, Managed: prev.Managed}
	keep := make(map[string]updateEntry, len(prev.Entries))
	for _, e := range prev.Entries {
		if rootKey(name) != rootKey(e.Name) {
			keep[rootKey(e.Name)] = e
		}
	}
	if len(prev.Entries) == 0 {
		// Rows from an offline or cleared backup source have no comparison.
		// Do not reread unrelated items to fill in a missing plan.
		for _, x := range live.Findings {
			keep[rootKey(x.Relative)] = updateEntry{Decision: skipCheck, Why: "Check both folders to compare."}
		}
	}
	if err = p.compare(ctx, nil, nil, keep); err != nil {
		return old, err
	}
	result.Plan = p
	result.Found = countMatches(result.Items)
	ix.save(ctx, p)
	if ctx.Err() != nil {
		return old, ctx.Err()
	}
	return result, nil
}
func (p *updatePlan) rescanSummary(name string) string {
	row, ok := p.entry(name)
	if !ok {
		return "File no longer present in either folder. Other results are unchanged."
	}
	label := func(f Finding) string {
		if f.Relative == "" {
			return "Missing"
		}
		return fileLabel(f)
	}
	msg := "Current  " + label(row.Live)
	if p.Blocked != "" {
		msg += "    /    " + p.Blocked
	}
	if p.Backup.Root != "" {
		msg += "    /    Backup  " + label(row.Backup) + "    /    " + row.Decision
	}
	return fmt.Sprintf("Rescanned %s. %s", filepath.Base(name), msg)
}
