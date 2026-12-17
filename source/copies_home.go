package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const copiesDirectory = "Codex Recovery Copies"

func copiesHome(out string) string { return filepath.Join(out, copiesDirectory) }
func inRepairStore(folder, out string) bool {
	parent := filepath.Dir(folder)
	return parent == out || parent == copiesHome(out)
}

// Choose the exact name before asking. Declining a repair writes nothing.
// Never reuse a run, even if a folder appears after the preview.
func proposeRun(out, kind string) string {
	var nonce [5]byte
	rand.Read(nonce[:])
	return filepath.Join(copiesHome(out), "CodexRecovery-"+kind+"-"+time.Now().Format("20060102-150405")+"-"+hex.EncodeToString(nonce[:]))
}
func createRun(out, root, kind string, planned ...string) (string, error) {
	parent, e := safeOutput(out, root)
	if e != nil {
		return "", e
	}
	base := copiesHome(parent)
	var folder string
	if len(planned) == 0 {
		folder = proposeRun(parent, kind)
	} else {
		folder = planned[0]
	}
	if filepath.Dir(folder) != base || filepath.Clean(folder) != folder || !strings.HasPrefix(filepath.Base(folder), "CodexRecovery-"+kind+"-") || !filepath.IsLocal(filepath.Base(folder)) {
		return "", errors.New("The selected copies folder changed. Start the operation again")
	}
	if _, e = guardedDestination(base, root); e != nil {
		return "", e
	}
	if cp := protectedCopy.Load(); cp != nil && (within(base, *cp) || sameFolder(base, *cp)) {
		return "", errors.New("Keep the copies folder outside the source backup")
	}
	if e = os.Mkdir(base, 0700); e != nil && !os.IsExist(e) {
		return "", e
	}
	if _, e = safeOutput(base, root); e != nil {
		return "", e
	}
	if e = os.Mkdir(folder, 0700); e != nil {
		return "", fmt.Errorf("Cannot create a new copies folder. Nothing was overwritten. %w", e)
	}
	if _, e = safeExisting(folder, true); e != nil {
		return "", e
	}
	return folder, nil
}
func (c copyResult) preserved(r copyRecord) string {
	if !r.Preserved {
		return ""
	}
	return filepath.Join(c.Folder, "Originals", r.Input.Relative)
}
func (c copyResult) savedCount() int {
	n := 0
	for _, r := range c.Files {
		if r.Preserved {
			n++
		}
	}
	return n
}
func copyPrompt(items []copyInput, folder string) string {
	dest := filepath.Join(folder, "Originals")
	if len(items) == 1 {
		dest = filepath.Join(dest, items[0].Relative)
	}
	names := make([]string, 0, 4)
	for i, item := range items {
		if i == 4 {
			names = append(names, fmt.Sprintf("... and %d more", len(items)-i))
			break
		}
		names = append(names, item.path())
	}
	return fmt.Sprintf("Keep the source in place and check %d file(s)?\n\n%s\n\nVerified original%s\n%s\n\nEach readable, unchanged input is saved and checked before repair. If verification fails, that file is skipped.\n\nOnly proposed results go in Ready. They may omit unreadable lines or change settings. Compare them before restoring. Nothing is installed.", len(items), strings.Join(names, "\n"), map[bool]string{true: "s"}[len(items) > 1], dest)
}
