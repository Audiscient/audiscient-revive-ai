package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func withoutFolderQuotes(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 1 && path[0] == '"' && path[len(path)-1] == '"' {
		path = path[1 : len(path)-1]
	}
	return path
}

func backupLabel(path string) string {
	chars := []rune(path)
	if len(chars) <= 62 {
		return path
	}
	return string(chars[:3]) + "…" + string(chars[len(chars)-55:])
}

// A copy may have any name. For a wrapper folder, look only for an immediate
// Codex child. Never search other profiles, traverse links or guess by date.
func manualBackupPath(path string) (string, error) {
	path = withoutFolderQuotes(path)
	if !filepath.IsAbs(path) {
		return "", errors.New("Choose a backup folder or paste its full path")
	}
	dir, e := safeRoot(path)
	if e != nil {
		return "", e
	}
	if strings.EqualFold(filepath.Base(dir), ".codex") {
		return dir, nil
	}
	hasData := func(dir string) bool {
		for _, name := range []string{"config.toml", "session_index.jsonl", "history.jsonl", "sessions", "archived_sessions", "sqlite"} {
			p := filepath.Join(dir, name)
			st, err := os.Lstat(p)
			if err == nil && !isLink(p, st) && st.IsDir() == (name == "sessions" || name == "archived_sessions" || name == "sqlite") {
				return true
			}
		}
		return false
	}
	if hasData(dir) {
		return dir, nil
	}
	found := ""
	for _, n := range []string{".codex", "codex"} {
		p := filepath.Join(dir, n)
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if isLink(p, info) {
			return "", fmt.Errorf("Choose the original folder directly. Linked folder refused: %s", p)
		}
		if !info.IsDir() {
			continue
		}
		if _, err = safeRoot(p); err != nil {
			return "", err
		}
		if n == "codex" && !hasData(p) {
			continue
		}
		if found != "" {
			return "", errors.New("This folder contains two possible Codex copies. Select the one you want directly")
		}
		found = p
	}
	if found != "" {
		return found, nil
	}
	return dir, nil
}

// A standalone backup never becomes a live scan or an update plan in the UI.
// The index belongs to the single folder that was checked.
type readOnlyBackup struct {
	Scan               ScanResult
	IndexFile, Warning string
}

func (b readOnlyBackup) indexRows() *updatePlan {
	p := &updatePlan{Live: b.Scan, Entries: make([]updateEntry, 0, len(b.Scan.Findings))}
	for _, f := range b.Scan.Findings {
		p.Entries = append(p.Entries, updateEntry{Name: f.Relative, Live: f, Decision: "Checked only", Why: "Read-only backup check"})
	}
	return p
}
func (b *readOnlyBackup) saveIndex(ctx context.Context, ix *scanIndex) {
	p := b.indexRows()
	ix.save(ctx, p)
	b.IndexFile, b.Warning = p.IndexFile, p.IndexWarning
}
func backupIndex(settings, current, out, dir string, full bool) *scanIndex {
	// Keep this independent of the two-folder comparison cache. A custom
	// active folder must also stay outside the index directory.
	if settings != "" {
		settings = filepath.Join(filepath.Dir(settings), "BackupChecks", filepath.Base(settings))
		if current != "" && !permittedIndex(indexDirectory(settings, dir, out), dir, current) {
			settings = ""
		}
	}
	return loadScanIndex(settings, dir, out, current, full)
}
