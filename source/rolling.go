package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

func trustedBackup(rel string, b []byte) bool {
	f := inspectBytes(rel, b)
	if f.Kind == "TOML" {
		return f.Status == healthy && f.Diagnostics.TextNUL == 0 && f.Encoding == "UTF-8"
	}
	return f.Status == healthy && f.Valid > 0 && f.Invalid == 0 && f.NonObjects == 0 && f.Blank == 0 && f.Encoding == "UTF-8"
}
func storeRoot(out, root string) (string, error) {
	p, e := safeOutput(out, root)
	if e != nil {
		return "", e
	}
	d := filepath.Join(p, "CodexRecovery-store", hash([]byte(rootKey(root)))[:24])
	if within(root, d) || within(d, root) {
		return "", errors.New("Backup store overlaps source")
	}
	if e = safeMkdir(d); e != nil {
		return "", e
	}
	return d, nil
}
func existingBytes(p string) ([]byte, error) {
	st, e := safeExisting(p, false)
	if e != nil {
		return nil, e
	}
	if st.Size() > maxFile {
		return nil, errors.New("Existing copy too large to verify")
	}
	return os.ReadFile(p)
}
func dedupCopy(p string, b []byte) error {
	if old, e := existingBytes(p); e == nil {
		if bytes.Equal(old, b) {
			return nil
		}
		return errors.New("Existing preservation copy differs; refused overwrite")
	} else if !os.IsNotExist(e) {
		return e
	}
	return verifiedWrite(p, b)
}

// Stage and verify first. Never truncate an existing backup in place.
func atomicStore(p string, b []byte, expected []byte, exists bool) error {
	if e := safeMkdir(filepath.Dir(p)); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".codex-recovery-stage-")
	if e != nil {
		return e
	}
	stage := f.Name()
	defer os.Remove(stage)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	v, e := os.ReadFile(stage)
	if e != nil || !bytes.Equal(v, b) {
		return errors.New("Staged copy verification failed")
	}
	if exists {
		old, e := existingBytes(p)
		if e != nil || !bytes.Equal(old, expected) {
			return errors.New("Existing backup changed; not overwritten")
		}
	} else if _, e := os.Lstat(p); !os.IsNotExist(e) {
		return errors.New("Unexpected backup collision")
	}
	if e := replaceStored(stage, p, exists); e != nil {
		return e
	}
	v, e = os.ReadFile(p)
	if e != nil || !bytes.Equal(v, b) {
		return errors.New("Committed backup could not be verified")
	}
	return nil
}
func promote(dir, rel string, b []byte) (string, string, error) {
	if !trustedBackup(rel, b) {
		return "", "Not validated; known-good backup retained", nil
	}
	p := filepath.Join(dir, "backup", rel)
	old, e := existingBytes(p)
	if os.IsNotExist(e) {
		return p, "Created validated backup", atomicStore(p, b, nil, false)
	}
	if e != nil {
		return "", "", e
	}
	if bytes.Equal(old, b) {
		return p, "Unchanged; reused backup", nil
	}
	if !trustedBackup(rel, old) {
		return p, "Existing backup needs review; refused overwrite", nil
	}
	if classify(rel) != "TOML" { // Append-only evidence guard: never trade existing records for a shorter/divergent file.
		if !bytes.HasPrefix(b, old) || len(b) <= len(old) || (old[len(old)-1] != '\n' && b[len(old)] != '\n' && b[len(old)] != '\r') {
			return p, "Existing backup retained: source is shorter or diverges; manual review", nil
		}
	} else if len(b) < len(old) || !configKeepsKeys(old, b) {
		return p, "Existing config retained: source is shorter or missing previous keys/tables; manual review", nil
	}
	return p, "Updated validated backup in place", atomicStore(p, b, old, true)
}
func preserveRolling(s ScanResult, out string, all bool, progress func(string, int, int)) (Preservation, error) {
	mode := "issues"
	if all {
		mode = "all"
	}
	return preserveMode(s, out, mode, progress)
}
