package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Only search the explicitly chosen tree and history belonging to the active
// source/output pair. A report on disk never supplies a candidate path.
func backupHistory(ctx context.Context, root, out, selected string) []string {
	seen := map[string]bool{}
	var roots []string
	add := func(dir string) bool {
		if dir == "" || ctx.Err() != nil || seen[rootKey(dir)] {
			return false
		}
		abs, e := safeRoot(dir)
		if e != nil || checkSeparation(root, out, abs) != nil || seen[rootKey(abs)] {
			return false
		}
		seen[rootKey(abs)] = true
		roots = append(roots, abs)
		return true
	}
	add(selected)
	if !filepath.IsAbs(out) || !filepath.IsAbs(root) {
		return roots
	}
	store := updateStore(out, root)
	if _, e := safeRoot(store); e != nil {
		return roots
	}
	updates := filepath.Join(store, "updates")
	visit := func(parent string, fn func(string) bool) {
		if _, e := safeRoot(parent); e != nil {
			return
		}
		d, _ := os.ReadDir(parent)
		for i := len(d) - 1; i >= 0 && ctx.Err() == nil; i-- {
			if !d[i].IsDir() || strings.HasPrefix(d[i].Name(), ".") {
				continue
			}
			if !fn(filepath.Join(parent, d[i].Name())) {
				break
			}
		}
	}
	count, prior := 0, 0
	visit(updates, func(run string) bool {
		cur := filepath.Join(run, "Current")
		if !managedBackup(out, root, cur) {
			return true
		}
		add(cur)
		count++
		if prior < 30 {
			visit(filepath.Join(run, "Previous"), func(path string) bool {
				if strings.HasPrefix(filepath.Base(path), "Report-") && add(path) {
					prior++
				}
				return prior < 30
			})
		}
		return count < 10
	})
	for _, dir := range snapshotRoots(store) {
		add(dir)
	}
	return roots
}

func previousFolder(out, root, dir string) bool {
	run := filepath.Dir(filepath.Dir(dir))
	return filepath.Base(filepath.Dir(dir)) == "Previous" && strings.HasPrefix(filepath.Base(dir), "Report-") &&
		managedBackup(out, root, filepath.Join(run, "Current"))
}

func candidateTarget(f Finding) bool {
	// A verified empty file warrants a lookup only. It may be intentional.
	if f.Status == review && f.Size == 0 && f.SHA256 == hash(nil) && f.Kind == checkKind(f.Relative) && repairAllowed(f.Relative) && !reviewBlocks(f) {
		return true
	}
	if f.Status != healthy && f.SHA256 == "" && f.Kind == checkKind(f.Relative) && repairAllowed(f.Relative) && !reviewBlocks(f) {
		return true
	}
	return canPick(f) || (f.Relative == "config.toml" && f.Kind == "TOML" && f.Status == review &&
		f.Encoding == "UTF-8" && f.SHA256 != "" && f.CanBackup && f.Size > 0 && f.Size <= maxTOML && !reviewBlocks(f))
}

// Keep the newest compatible version by file modification time. Every
// surviving log record must still be present. Age alone grants no approval.
func bestBackups(ctx context.Context, root, out, dir string, s ScanResult, b repairBatch, progress func(string, int, int), inventory ...*ScanResult) (earlierResults, error) {
	result := earlierResults{Items: make(map[string]earlierMatch)}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	needed := b.heldCount() > 0
	for _, f := range s.Findings {
		if candidateTarget(f) {
			needed = true
			break
		}
	}
	if !needed {
		return result, nil
	}
	roots := backupHistory(ctx, root, out, dir)
	for i, base := range roots {
		if progress != nil {
			progress("Checking earlier copies", i+1, len(roots))
		}
		a, e := compareEarlier(ctx, root, out, base, s, b, nil, inventory...)
		if e != nil {
			return earlierResults{}, e
		}
		if a.Warning != "" && result.Warning == "" {
			result.Warning = a.Warning
		}
		result.Checked++
		for k, m := range a.Items {
			prev, ok := result.Items[k]
			if !ok || m.Usable && (!prev.Usable || m.Modified.After(prev.Modified) ||
				m.Modified.Equal(prev.Modified) && m.Records > prev.Records) ||
				!prev.Usable && !m.Usable && (prev.Detail == "" && m.Detail != "" ||
					m.Summary == "Backup for review" && (prev.Summary != m.Summary || m.Modified.After(prev.Modified))) {
				result.Items[k] = m
			}
		}
	}
	for _, m := range result.Items {
		if m.Usable {
			result.Found++
		}
	}
	return result, ctx.Err()
}
