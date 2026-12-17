package main

import (
	"errors"
	"os"
	"path/filepath"
)

// Never use the installed demo, a real profile or a previously repaired demo
// as the working tree. A second launch always starts with a clean example.
func newDemo(appDir string, chats bool) (string, string, error) {
	name := "Demo-Recovery"
	if chats {
		name = "Demo-Chats"
	}
	from, e := safeRoot(filepath.Join(appDir, name))
	if e != nil {
		return "", "", e
	}
	run, e := os.MkdirTemp("", "CodexRecovery-Example-")
	if e != nil {
		return "", "", e
	}
	root := filepath.Join(run, "Sample-Codex")
	out := filepath.Join(run, "Saved")
	if e = safeMkdir(out); e != nil {
		return "", "", e
	}
	n := 0
	e = filepath.WalkDir(from, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if _, e = safeExisting(p, d.IsDir()); e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(from, p)
		if e != nil {
			return e
		}
		if checkKind(rel) == "" {
			return errors.New("Unexpected file in the sample folder")
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		if st.Size() > 1<<20 || n >= 20 {
			return errors.New("Unexpected sample size")
		}
		data, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		n++
		return verifiedWrite(filepath.Join(root, rel), data)
	})
	if e != nil || n == 0 {
		os.RemoveAll(run)
		if e == nil {
			e = errors.New("No sample files found")
		}
		return "", "", e
	}
	return root, out, nil
}
