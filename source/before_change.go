package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Originals is the immutable input to a repair. Before changes contains
// the bytes about to be displaced, which can differ on a later Undo.
const beforeChanges = "Before changes"

func changeFolder(parent, action string) (string, error) {
	if action != batchRestore && action != batchUndo {
		return "", errors.New("Unexpected change type")
	}
	dir := filepath.Join(parent, beforeChanges)
	if err := safeMkdir(dir); err != nil {
		return "", fmt.Errorf("Cannot create the automatic backup folder. %w", err)
	}
	path, e := os.MkdirTemp(dir, action+"-"+time.Now().Format("20060102-150405")+"-")
	if e != nil {
		return "", fmt.Errorf("Cannot start the automatic backup. %w", e)
	}
	_, e = safeExisting(path, true)
	return path, e
}

func keepBefore(folder, rel string, data []byte) error {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, "\x00:") || checkKind(rel) == "" || !within(filepath.Join(folder, rel), folder) {
		return errors.New("Unsafe automatic backup name")
	}
	if err := verifiedWrite(filepath.Join(folder, rel), data); err != nil {
		return fmt.Errorf("Automatic backup failed. Check the destination and free space. %w", err)
	}
	return nil
}

func checkedLiveChange(live, root, out, rel, action string, current, next []byte) (string, error) {
	run, err := createRun(out, root, "Before-change")
	if err != nil {
		return "", err
	}
	if err = keepBefore(run, rel, current); err != nil {
		return "", err
	}
	if filepath.Join(root, rel) != live {
		return "", errors.New("Live target changed")
	}
	return platformLive(live, current, next, action)
}
