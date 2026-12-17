package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxHistory = 8 << 20
const historyFile = "Last-restore.dpapi"
const interruptionHint = "A restore or undo was interrupted. Keep Codex closed. Choose File > Undo last restore to review the files."

// This receipt contains no file contents or command paths. It can only be
// used for an explicitly confirmed undo, never for installation or cleanup.
type restoreEntry struct {
	Name, Before, After string
	OldSize, NewSize    int64
	Held                bool
}
type restoreReceipt struct {
	Version                           int
	Source, Output, Run, Action       string
	Nested, Safety, Startup, Finished bool
	Entries                           []restoreEntry
}
type historyState struct {
	receipt restoreReceipt
	raw     []byte
	path    string
}

func (h historyState) pending() bool { return len(h.raw) > 0 && !h.receipt.Finished }
func (h historyState) token() string { return hash(h.raw) }
func folderID(p string) string       { return hash([]byte(rootKey(p))) }
func (a restoreReceipt) folder(out string) string {
	if a.Nested {
		out = copiesHome(out)
	}
	return filepath.Join(out, a.Run)
}
func (a restoreReceipt) validate(root, out string) error {
	fail := errors.New("Restore receipt does not match these folders or is invalid")
	if a.Version != 1 || a.Source != folderID(root) || a.Output != folderID(out) || (a.Action != batchRestore && a.Action != batchUndo) || len(a.Entries) == 0 || !filepath.IsLocal(a.Run) || filepath.Base(a.Run) != a.Run || strings.ContainsAny(a.Run, ":/\\") || !strings.HasPrefix(a.Run, "CodexRecovery-Repairs-") || !inRepairStore(a.folder(out), out) {
		return fail
	}
	seen := map[string]bool{}
	for _, item := range a.Entries {
		n := item.Name
		k := rootKey(n)
		if seen[k] || !filepath.IsLocal(n) || filepath.Clean(n) != n || strings.Contains(n, ":") || !repairAllowed(n) || checkKind(n) == "" || item.Before == item.After || item.OldSize < 0 || item.NewSize <= 0 || item.NewSize > maxFile || item.OldSize > maxFile || item.Held && !a.Safety {
			return fail
		}
		for _, s := range []string{item.Before, item.After} {
			if _, err := hex.DecodeString(s); err != nil || len(s) != 64 {
				return fail
			}
		}
		seen[k] = true
	}
	return nil
}

func readHistory(root, out string) (historyState, error) {
	var h historyState
	store, e := existingStore(out, root)
	if e != nil {
		return h, e
	}
	h.path = filepath.Join(store, historyFile)
	st, e := safeExisting(h.path, false)
	if os.IsNotExist(e) {
		return h, nil
	}
	if e != nil {
		return h, e
	}
	if st.Size() == 0 || st.Size() > maxHistory {
		return h, errors.New("Invalid restore receipt size")
	}
	h.raw, e = existingBytes(h.path)
	if e != nil {
		return h, e
	}
	clear, e := protectHistory(h.raw, false)
	if e != nil {
		return h, e
	}
	if e = json.Unmarshal(clear, &h.receipt); e != nil {
		return h, errors.New("Unreadable restore receipt")
	}
	return h, h.receipt.validate(root, out)
}
func (h *historyState) save() error {
	data, e := json.Marshal(h.receipt)
	if e != nil {
		return e
	}
	protected, e := protectHistory(data, true)
	if e != nil {
		return e
	}
	if e = atomicStore(h.path, protected, h.raw, len(h.raw) > 0); e != nil {
		return e
	}
	disk, e := existingBytes(h.path)
	if e != nil || !bytes.Equal(disk, protected) {
		return errors.New("Could not verify saved restore receipt")
	}
	clear, e := protectHistory(disk, false)
	if e != nil || !bytes.Equal(data, clear) {
		return errors.New("Could not reopen saved restore receipt")
	}
	h.raw = disk
	return nil
}

// Called with storeLock held after preflight and before the first live write.
func beginHistory(b repairBatch, action string) (historyState, error) {
	h, e := readHistory(b.Root, b.Out)
	if e != nil {
		return h, e
	}
	if b.undoToken != "" && (action != batchUndo || b.undoToken != h.token()) {
		return h, errors.New("Restore history changed. Review the latest restore again")
	}
	if h.pending() && b.undoToken == "" {
		return h, errors.New(interruptionHint)
	}
	if action == batchUndo && len(h.raw) > 0 && (rootKey(h.receipt.folder(b.Out)) != rootKey(b.Folder) || h.receipt.Finished && h.receipt.Action == batchUndo) {
		return h, errors.New("The last restore changed. Review it from the File menu")
	}
	a := restoreReceipt{Version: 1, Source: folderID(b.Root), Output: folderID(b.Out), Run: filepath.Base(b.Folder), Nested: filepath.Dir(b.Folder) == copiesHome(b.Out), Safety: b.Safety != "", Startup: b.Startup, Action: action}
	for _, r := range b.Items {
		if applies(r, action) || action == batchRestore && r.State == installedState {
			a.Entries = append(a.Entries, restoreEntry{r.Name, r.OldHash, r.NewHash, r.OldSize, r.NewSize, r.Held})
		}
	}
	if e = a.validate(b.Root, b.Out); e != nil {
		return h, e
	}
	h.receipt = a
	e = h.save()
	return h, e
}

func (h *historyState) finish() error {
	h.receipt.Finished = true
	return h.save()
}

type undoReview struct {
	Batch            repairBatch
	Pending          bool
	Already, Missing int
}

// Classify by the bytes actually on disk. Nothing is inferred from a
// mutable report, a timestamp, or which iteration was about to start.
func reviewUndo(root, out string) (undoReview, error) {
	var v undoReview
	root, e := safeRoot(root)
	if e != nil {
		return v, e
	}
	out, e = safeOutput(out, root)
	if e != nil {
		return v, e
	}
	h, e := readHistory(root, out)
	if e != nil {
		return v, e
	}
	a := h.receipt
	if len(h.raw) == 0 || a.Finished && a.Action == batchUndo {
		return v, errors.New("No saved restore to undo for this Codex folder and save location")
	}
	v.Pending = h.pending()
	b := repairBatch{Root: root, Out: out, Folder: a.folder(out), Startup: a.Startup, undoToken: h.token()}
	if _, e = safeExisting(b.Folder, true); e != nil {
		return v, e
	}
	if a.Safety {
		b.Safety = safetyRoot(root, b.Folder)
	}
	v.Batch = b
	for _, x := range a.Entries {
		r := repairItem{Name: x.Name, Kind: checkKind(x.Name), OldHash: x.Before, NewHash: x.After, OldSize: x.OldSize, NewSize: x.NewSize, OriginalSaved: true, State: installedState, Cleaned: true}
		path := filepath.Join(root, r.Name)
		if !matchesCopy(b.original(r), x.Before, x.OldSize) || a.Safety && !matchesCopy(b.heldPath(r), x.Before, x.OldSize) {
			return v, fmt.Errorf("Saved original missing or changed for %s. Undo blocked", r.Name)
		}
		if _, err := safeExisting(path, false); os.IsNotExist(err) && x.Held && v.Pending {
			v.Missing++
			continue
		}
		if matchesCopy(path, x.Before, x.OldSize) {
			v.Already++
			continue
		}
		if _, _, err := b.verifyAction(r, batchUndo); err != nil {
			return v, fmt.Errorf("%s: %w", r.Name, err)
		}
		b.Items = append(b.Items, r)
	}
	v.Batch = b
	return v, nil
}

// Explicitly close an interrupted receipt without altering any live file.
// A stale dialog must never close a newer or still running operation.
func acknowledgeHistory(b repairBatch, approved bool) error {
	if !approved || b.undoToken == "" {
		return errors.New("Confirmation required")
	}
	store, e := existingStore(b.Out, b.Root)
	if e != nil {
		return e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return e
	}
	defer unlock()
	h, e := readHistory(b.Root, b.Out)
	if e != nil {
		return e
	}
	if !h.pending() || h.token() != b.undoToken {
		return errors.New("Restore history changed. Check again")
	}
	h.receipt.Action = batchUndo
	return h.finish()
}
