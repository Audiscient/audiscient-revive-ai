package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	batchRestore = "Restore"
	batchClean   = "Clean up"
	batchUndo    = "Undo"
	batchReturn  = "Return originals"
)

func applies(r repairItem, action string) bool {
	switch action {
	case batchReturn:
		return r.Held
	case batchRestore:
		return r.State == readyState && r.Selected
	case batchClean:
		return r.State == installedState && !r.Cleaned
	case batchUndo:
		return r.State == installedState
	}
	return false
}
func matchesCopy(path, h string, n int64) bool {
	got, size, e := digestPath(path)
	return e == nil && h != "" && got == h && n == size
}
func (b repairBatch) verifyAction(r repairItem, action string) ([]byte, []byte, error) {
	if !applies(r, action) || !r.OriginalSaved || action != batchReturn && (r.OldHash == r.NewHash || r.NewSize == 0) || r.NewSize > maxFile || r.OldSize > maxFile {
		return nil, nil, errors.New("No matching repair to apply")
	}
	if e := canRestoreHere(b.Root, r); e != nil {
		return nil, nil, e
	}
	live := filepath.Join(b.Root, r.Name)
	db := r.Kind == "SQLite"
	original, e := readSystemBytes(b.original(r), db)
	if e != nil || hash(original) != r.OldHash || int64(len(original)) != r.OldSize {
		return nil, nil, errors.New("Original backup changed or is missing")
	}
	if b.Safety != "" {
		if b.Safety != safetyRoot(b.Root, b.Folder) || !matchesCopy(b.heldPath(r), r.OldHash, r.OldSize) {
			return nil, nil, errors.New("The moved original is missing or changed. Both copies are protected")
		}
	} else if r.Held {
		return nil, nil, errors.New("No safety folder")
	}
	var now []byte
	if r.Held {
		if err := vacant(b.Root, r); err != nil {
			return nil, nil, err
		}
		if action == batchReturn {
			return nil, original, nil
		}
		now = original
	} else {
		now, e = readSystemBytes(live, db)
		if e != nil {
			return nil, nil, e
		}
	}
	if action == batchRestore {
		if r.sourceCheck != nil && !r.sourceCheck.stillValid(b, r) {
			return nil, nil, errors.New("The reviewed backup changed. Compare it again")
		}
		if r.Earlier != nil {
			if !r.Held || !r.Earlier.stillValid(b, r) {
				return nil, nil, errors.New("The selected backup changed or is unavailable. Reconnect the drive and compare again")
			}
		}
		if hash(now) != r.OldHash {
			return nil, nil, errors.New("Source changed since the scan. Check files again.")
		}
		d, e := existingStore(b.Out, b.Root)
		if e != nil {
			return nil, nil, e
		}
		reviews, e := readDecisions(d)
		if e != nil {
			return nil, nil, e
		}
		if rev, ok := reviews[r.Name]; ok && rev.SHA256 == r.OldHash && (rev.Decision == "PASSED" || rev.Decision == "DEFERRED") {
			return nil, nil, errors.New("Saved review blocks restoration")
		}
		next, e := readSystemBytes(b.ready(r), db)
		if e != nil || hash(next) != r.NewHash || int64(len(next)) != r.NewSize || !checkedLogDigest(r, next) {
			return nil, nil, errors.New("Prepared copy changed")
		}
		checked := checkedFile(context.Background(), b.readyRoot(r), r.Name)
		if checked.Status != healthy || checked.SHA256 != r.NewHash {
			return nil, nil, errors.New("Prepared copy failed validation")
		}
		return now, next, nil
	}
	if hash(now) != r.NewHash || int64(len(now)) != r.NewSize {
		return nil, nil, errors.New("Restored file has changed. Its newer content is protected.")
	}
	if action == batchClean {
		if !matchesCopy(b.ready(r), r.NewHash, r.NewSize) {
			return nil, nil, errors.New("Prepared file was removed or edited")
		}
		if r.LocalCopy != "" {
			name := filepath.Base(r.LocalCopy)
			if filepath.Dir(r.LocalCopy) != filepath.Dir(live) || !strings.HasPrefix(name, ".codex-recovery-") || !strings.HasSuffix(name, ".stage.original.bak") || !matchesCopy(r.LocalCopy, r.OldHash, r.OldSize) {
				return nil, nil, errors.New("Local rollback duplicate does not match. Kept both copies.")
			}
		}
	}
	return now, original, nil
}

func (b *repairBatch) act(action string, approved bool, progress func(string, int, int)) error {
	if !approved {
		return errors.New("Confirmation is required")
	}
	if action != batchRestore && action != batchUndo && action != batchClean && action != batchReturn {
		return errors.New("Unknown action")
	}
	root, e := safeRoot(b.Root)
	if e != nil || root != b.Root {
		return errors.New("Source folder changed")
	}
	out, e := safeOutput(b.Out, b.Root)
	if e != nil {
		return e
	}
	if !inRepairStore(b.Folder, out) || !strings.HasPrefix(filepath.Base(b.Folder), "CodexRecovery-Repairs-") {
		return errors.New("Repair folder does not match")
	}
	if _, e = safeExisting(b.Folder, true); e != nil {
		return e
	}
	if e = checkCodexClosed(); e != nil {
		return e
	}
	store, e := existingStore(b.Out, b.Root)
	if e != nil {
		return e
	}
	if _, e = safeExisting(store, true); e != nil {
		return e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return e
	}
	defer unlock()
	var indices []int
	for i, r := range b.Items {
		if applies(r, action) {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return errors.New("No files selected for this step")
	}
	// Validate the entire selection before the first write. Repeat the relevant
	// checks immediately before each operation to handle intervening edits.
	copies := ""
	for j, i := range indices {
		r := b.Items[i]
		if progress != nil {
			progress("Verifying "+r.Name, j+1, len(indices))
		}
		current, _, err := b.verifyAction(r, action)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		// Held files already have two verified originals and a vacant target.
		if !r.Held && (action == batchRestore || action == batchUndo) {
			if copies == "" {
				copies, e = changeFolder(b.Folder, action)
				if e != nil {
					return e
				}
			}
			if e = keepBefore(copies, r.Name, current); e != nil {
				return fmt.Errorf("%s: %w", r.Name, e)
			}
		}
	}
	// Recheck the entire set before writing the undo receipt or changing any file.
	if copies != "" {
		for _, i := range indices {
			r := b.Items[i]
			if r.Held {
				continue
			}
			digest, size := r.OldHash, r.OldSize
			if action == batchUndo {
				digest, size = r.NewHash, r.NewSize
			}
			if !matchesCopy(filepath.Join(copies, r.Name), digest, size) {
				return errors.New("Automatic backup changed. No replacements started.")
			}
		}
	}
	var history historyState
	tracked := action == batchRestore || action == batchUndo
	if tracked {
		history, e = beginHistory(*b, action)
		if e != nil {
			return e
		}
	}
	for j, i := range indices {
		r := &b.Items[i]
		if progress != nil {
			progress(action+"  "+r.Name, j+1, len(indices))
		}
		if e = checkCodexClosed(); e != nil {
			return e
		}
		if e = b.changeFrom(r, action, copies); e != nil {
			return fmt.Errorf("Stopped at %s after %d of %d. %w", r.Name, j, len(indices), e)
		}
	}
	if tracked {
		if e = history.finish(); e != nil {
			return fmt.Errorf("Live change completed but the receipt could not be finalized. %s %w", interruptionHint, e)
		}
	}
	return jsonNew(filepath.Join(b.Folder, strings.ReplaceAll(action, " ", "-")+"-"+time.Now().Format("20060102-150405.000000000")+".json"), b)
}

func (b *repairBatch) changeOne(r *repairItem, action string) error {
	return b.changeFrom(r, action, "")
}

func (b *repairBatch) changeFrom(r *repairItem, action, copies string) error {
	current, next, e := b.verifyAction(*r, action)
	if e != nil {
		return e
	}
	live := filepath.Join(b.Root, r.Name)
	if action == batchClean {
		if !matchesCopy(live, r.NewHash, r.NewSize) || !matchesCopy(b.original(*r), r.OldHash, r.OldSize) {
			return errors.New("A retained file changed. Cleanup stopped.")
		}
		if e = removeDuplicate(b.ready(*r), r.NewHash, r.NewSize); e != nil {
			return e
		}
		r.Cleaned = true
		r.Note = "Removed the prepared duplicate only. Originals and backups are retained."
		return nil
	}
	if r.Held {
		if e = publishMissing(b.Root, *r, next); e != nil {
			return e
		}
		r.Held = false
		r.Selected = false
		if action == batchReturn {
			r.State = "Returned"
			r.Note = "Original bytes returned, including damage. Safety copies retained."
			if !matchesCopy(live, r.OldHash, r.OldSize) {
				r.State = "Check now"
				return errors.New("Original return could not be verified")
			}
			return nil
		}
		r.State = installedState
		r.Note = "Recovered and checked. Both safety copies retained."
		if check := checkedFile(context.Background(), b.Root, r.Name); check.Status != healthy || check.SHA256 != r.NewHash {
			r.State = "Check now"
			return errors.New("Could not verify the recovered file. Inspect both safety copies")
		}
		return nil
	}
	if copies == "" {
		copies, e = changeFolder(b.Folder, action)
		if e != nil {
			return e
		}
		if e = keepBefore(copies, r.Name, current); e != nil {
			return e
		}
	}
	if !matchesCopy(filepath.Join(copies, r.Name), hash(current), int64(len(current))) {
		return errors.New("The automatic backup was changed or removed. This file was left alone.")
	}
	local, e := platformLive(live, current, next, "REPLACE")
	if e != nil {
		return e
	}
	r.Selected = false
	r.LocalCopy = local
	if action == batchUndo {
		r.State = "Undone"
		r.Note = "Original bytes restored. The earlier damage may be present again."
		if !matchesCopy(live, r.OldHash, r.OldSize) {
			r.State = "Check now"
			return errors.New("Undo completed but verification failed. Keep Codex closed.")
		}
		return nil
	}
	r.State = installedState
	r.Note = "Replacement verified. The original is in the Originals folder."
	check := checkedFile(context.Background(), b.Root, r.Name)
	if check.Status != healthy || check.SHA256 != r.NewHash || !matchesCopy(local, r.OldHash, r.OldSize) {
		r.State = "Check now"
		r.Note = "File replaced but verification failed. Keep Codex closed and inspect Originals."
		return errors.New(r.Note)
	}
	return nil
}

// Each invocation holds one source-root lock. Reports are never trusted as
// commands. Keep the prior state alive if a UI operation is still running.
func (b repairBatch) clone() repairBatch {
	b.Items = append([]repairItem(nil), b.Items...)
	return b
}
