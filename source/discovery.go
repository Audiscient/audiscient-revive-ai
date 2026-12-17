package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Discovery struct {
	Roots     []string
	Warnings  []string
	Skipped   int
	Deep      bool
	Cancelled bool
}

func rootKey(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}
func rootLooksLikeCodex(p string, named bool) bool {
	if named {
		_, e := safeExisting(p, true)
		return e == nil
	}
	// Cheap metadata probes only. Full ancestry validation is reserved for candidates.
	count := 0
	for _, n := range []string{"config.toml", "history.jsonl", "session_index.jsonl", "sessions", "archived_sessions"} {
		wantDir := n == "sessions" || n == "archived_sessions"
		q := filepath.Join(p, n)
		st, e := os.Lstat(q)
		if e == nil && !isLink(q, st) && (wantDir && st.IsDir() || !wantDir && st.Mode().IsRegular()) {
			count++
		}
		if count >= 2 {
			_, e := safeExisting(p, true)
			return e == nil
		}
	}
	return false
}
func discover(deep bool, extra []string, progress func(string, int, int)) Discovery {
	return discoverContext(context.Background(), deep, extra, progress)
}
func discoverContext(ctx context.Context, deep bool, extra []string, progress func(string, int, int)) Discovery {
	return discoverWithScope(ctx, deep, extra, true, progress)
}

// Startup probes only the current user's known candidate paths. It never
// enumerates drives or other users' profile directories. The GUI runs it off
// the window thread, and deep discovery is an explicit separate action.
func discoverQuick(ctx context.Context) Discovery {
	return discoverWithScope(ctx, false, nil, false, nil)
}
func discoverWithScope(ctx context.Context, deep bool, extra []string, allProfiles bool, progress func(string, int, int)) Discovery {
	d := Discovery{Deep: deep, Roots: []string{}}
	seen := map[string]bool{}
	warn := func(p string, e error) {
		d.Skipped++
		if len(d.Warnings) < 100 {
			d.Warnings = append(d.Warnings, p+": "+e.Error())
		}
	}
	add := func(p string, explicit bool) bool {
		if p == "" || ctx.Err() != nil {
			return false
		}
		r, e := safeRoot(p)
		if e != nil {
			return false
		}
		if !rootLooksLikeCodex(r, explicit || strings.EqualFold(filepath.Base(r), ".codex")) {
			return false
		}
		k := rootKey(r)
		if !seen[k] {
			seen[k] = true
			d.Roots = append(d.Roots, r)
		}
		return true
	}
	// The environment override is authoritative as a candidate, not as a license to read arbitrary files.
	if ctx.Err() != nil {
		d.Cancelled = true
		return d
	}
	if h := os.Getenv("CODEX_HOME"); h != "" {
		if !add(h, true) {
			warn(h, fmt.Errorf("CODEX_HOME not accessible"))
		}
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		add(filepath.Join(home, ".codex"), true)
	}
	for _, v := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA", "APPDATA", "USERPROFILE", "HOME"} {
		if p := os.Getenv(v); filepath.IsAbs(p) {
			for _, n := range []string{".codex", "codex", "OpenAI/Codex"} {
				add(filepath.Join(p, filepath.FromSlash(n)), false)
			}
		}
	}
	if allProfiles && ctx.Err() == nil {
		for _, parent := range profileParents() {
			if ctx.Err() != nil {
				break
			}
			entries, e := os.ReadDir(parent)
			if e != nil {
				continue
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					break
				}
				if entry.IsDir() {
					add(filepath.Join(parent, entry.Name(), ".codex"), true)
				}
			}
		}
	}
	if ctx.Err() != nil {
		d.Cancelled = true
		return d
	}
	if !deep && len(extra) == 0 {
		return d
	}
	roots := append([]string{}, extra...)
	if deep {
		roots = append(roots, discoveryVolumes()...)
	}
	visited := map[string]bool{}
	n := 0
	for _, base := range roots {
		if ctx.Err() != nil {
			d.Cancelled = true
			return d
		}
		p, e := canonical(base)
		if e != nil {
			warn(base, e)
			continue
		}
		if _, e = safeExisting(p, true); e != nil {
			warn(p, e)
			continue
		}
		_ = filepath.WalkDir(p, func(path string, de fs.DirEntry, e error) error {
			if ctx.Err() != nil {
				d.Cancelled = true
				return ctx.Err()
			}
			if e != nil {
				warn(path, e)
				return nil
			}
			if !de.IsDir() {
				return nil
			}
			k := rootKey(path)
			if visited[k] {
				return filepath.SkipDir
			}
			visited[k] = true
			if path != p && skipDiscovery(path) {
				return filepath.SkipDir
			}
			st, e := de.Info()
			if e != nil {
				warn(path, e)
				return filepath.SkipDir
			}
			if isLink(path, st) {
				return filepath.SkipDir
			}
			n++
			if progress != nil && n%250 == 0 {
				progress(path, n, 0)
			}
			// A directory name or state-marker combination only. Never open candidate contents here.
			if rootLooksLikeCodex(path, strings.EqualFold(de.Name(), ".codex")) {
				add(path, false)
				return filepath.SkipDir
			}
			return nil
		})
	}
	if ctx.Err() != nil {
		d.Cancelled = true
	}
	return d
}
func skipDiscovery(p string) bool {
	n := strings.ToLower(filepath.Base(p))
	if n == "codexrecovery-store" || strings.HasPrefix(n, "codexrecovery-") || n == "$recycle.bin" || n == "system volume information" {
		return true
	}
	if runtime.GOOS != "windows" {
		switch p {
		case "/proc", "/sys", "/dev", "/run", "/private/var/vm":
			return true
		}
	}
	return false
}
