package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Originals is a byte-verified backup. Safety contains the actual moved files.
// A cross-volume move may cause a copy/delete, so the actual rename stays on
// the source volume, even when the user saves backups on another drive.
func safetyRoot(root, folder string) string {
	if strings.EqualFold(filepath.VolumeName(root), filepath.VolumeName(folder)) {
		return filepath.Join(folder, "Safety")
	}
	return filepath.Join(filepath.Dir(root), filepath.Base(folder), "Safety")
}
func (b repairBatch) heldPath(r repairItem) string {
	if b.Startup && r.Name == configName {
		return filepath.Join(b.Safety, disabledName)
	}
	return filepath.Join(b.Safety, r.Name)
}
func (b repairBatch) heldCount() int {
	n := 0
	for _, r := range b.Items {
		if r.Held {
			n++
		}
	}
	return n
}
func ensureSafety(b repairBatch) error {
	if within(b.Safety, b.Root) || within(b.Root, b.Safety) {
		return errors.New("The safety folder must be separate from Codex")
	}
	if filepath.Dir(b.Safety) != b.Folder {
		base := filepath.Dir(filepath.Dir(b.Safety))
		if _, e := safeOutput(base, b.Root); e != nil {
			return fmt.Errorf("Choose a save folder on the Codex drive. %w", e)
		}
		if e := os.Mkdir(filepath.Dir(b.Safety), 0700); e != nil {
			return e
		}
	}
	if e := os.Mkdir(b.Safety, 0700); e != nil {
		return e
	}
	if _, e := safeExisting(b.Safety, true); e != nil {
		return e
	}
	note := "Recovery folder\r\n\r\nCodex folder\r\n" + b.Root + "\r\n\r\nMoved originals\r\n" + b.Safety + "\r\n\r\nVerified backups\r\n" + filepath.Join(b.Folder, "Originals") + "\r\n\r\nKeep both safety copies. Ready contains candidates only. Review contains partial material.\r\nTo resume, select the same Codex folder and choose File > Reopen safety folder. Select the folder containing this file. Review before restoring. Never overwrite a file that Codex has recreated.\r\n"
	if b.Startup {
		note += "\r\nStartup recovery\r\nThe actual original is in Safety as " + disabledName + ". Originals contains a separate verified copy. Return originals only while config.toml is absent. A newly created file stays protected.\r\n"
	}
	if e := verifiedWrite(filepath.Join(b.Folder, "Source-id.txt"), []byte(hash([]byte(rootKey(b.Root))))); e != nil {
		return e
	}
	return verifiedWrite(filepath.Join(b.Folder, "READ-ME-FIRST.txt"), []byte(note))
}
func (b repairBatch) hold(r *repairItem) error {
	if !r.OriginalSaved || b.Safety == "" || b.Safety != safetyRoot(b.Root, b.Folder) || !repairAllowed(r.Name) || !matchesCopy(b.original(*r), r.OldHash, r.OldSize) {
		return errors.New("A verified external backup is required")
	}
	dst := b.heldPath(*r)
	if e := safeMkdir(filepath.Dir(dst)); e != nil {
		return e
	}
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		return errors.New("The safety folder already contains this file")
	}
	if err := checkCodexClosed(); err != nil {
		return err
	}
	if err := canRestoreHere(b.Root, *r); err != nil {
		return err
	}
	if e := moveVerifiedOriginal(filepath.Join(b.Root, r.Name), dst, *r); e != nil {
		return fmt.Errorf("Could not move the original. %w", e)
	}
	r.Held = true
	if !matchesCopy(dst, r.OldHash, r.OldSize) {
		return errors.New("Inspect the moved original. Its verified backup is in Originals")
	}
	return nil
}
func vacant(root string, r repairItem) error {
	if e := canRestoreHere(root, r); e != nil {
		return e
	}
	p := filepath.Join(root, r.Name)
	if _, e := safeExisting(filepath.Dir(p), true); e != nil {
		return e
	}
	if _, e := os.Lstat(p); !os.IsNotExist(e) {
		return errors.New("A file appeared in the original location. Nothing will overwrite it")
	}
	return nil
}
func publishMissing(root string, r repairItem, data []byte) error {
	if e := checkCodexClosed(); e != nil {
		return e
	}
	if e := vacant(root, r); e != nil {
		return e
	}
	// With exists=false, Windows publishes the staged bytes by a no-replace rename.
	return atomicStore(filepath.Join(root, r.Name), data, nil, false)
}

// Never trust path or command data from an old report. Rebuild proposals
// only from paired originals under explicitly chosen directories. The user
// must reselect replacements, and any occupied destination is ineligible.
func resumeSafety(ctx context.Context, root, folder string, progress func(string, int, int)) (repairBatch, error) {
	var b repairBatch
	src, e := safeRoot(root)
	if e != nil {
		return b, e
	}
	dir, e := safeOutput(folder, src)
	if e != nil {
		return b, e
	}
	if !strings.HasPrefix(filepath.Base(dir), "CodexRecovery-Repairs-") {
		return b, errors.New("Choose the CodexRecovery-Repairs folder containing READ-ME-FIRST.txt")
	}
	id, e := readBoundedPath(filepath.Join(dir, "Source-id.txt"))
	if e != nil || string(id) != hash([]byte(rootKey(src))) {
		return b, errors.New("Select the original Codex folder before reopening this recovery")
	}
	out := filepath.Dir(dir)
	if filepath.Base(out) == copiesDirectory {
		out = filepath.Dir(out)
	}
	b = repairBatch{Root: src, Out: out, Folder: dir, Safety: safetyRoot(src, dir)}
	if _, e = safeOutput(b.Safety, src); e != nil {
		return b, e
	}
	saved := filepath.Join(dir, "Originals")
	scan, e := checkFiles(ctx, saved, nil)
	if e != nil {
		return b, e
	}
	store, e := storeRoot(b.Out, src)
	if e != nil {
		return b, e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return b, e
	}
	defer unlock()
	roots := snapshotRoots(store)
	for i, f := range scan.Findings {
		if ctx.Err() != nil {
			return b, ctx.Err()
		}
		r := repairItem{Name: f.Relative, Kind: f.Kind, OldHash: f.SHA256, OldSize: f.Size, State: "Preserved", OriginalSaved: true, Held: true}
		if len(scan.Findings) == 1 && f.Relative == configName && invalidStartupFile(saved, f) && matchesCopy(filepath.Join(b.Safety, disabledName), f.SHA256, f.Size) && vacant(src, r) == nil {
			b.Startup = true
			r.State = "Set aside"
			r.Note = "Waiting for replacement settings. Return originals is available while the path is empty."
			b.Items = append(b.Items, r)
			continue
		}
		if !needsRepair(f) || f.Size > maxFile || f.DecodedBytes > maxFile || vacant(src, r) != nil || !matchesCopy(b.heldPath(r), r.OldHash, r.OldSize) {
			continue
		}
		if progress != nil {
			progress(f.Relative, i+1, len(scan.Findings))
		}
		if e = b.repairVerified(ctx, &r, roots); e != nil {
			r.State = "Preserved"
			r.Note = e.Error()
		}
		r.Selected = false
		b.Items = append(b.Items, r)
	}
	if len(b.Items) == 0 {
		return b, errors.New("No missing file has two matching safety copies and an eligible destination. Existing files are protected")
	}
	return b, jsonNew(filepath.Join(b.Folder, "Reopened-"+time.Now().Format("20060102-150405.000000000")+".json"), b)
}
