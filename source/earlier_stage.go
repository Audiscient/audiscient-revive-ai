package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (m earlierMatch) stillValid(b repairBatch, r repairItem) bool {
	if m.InspectOnly || !m.Usable || m.Target != r.Name || m.OldHash != r.OldHash ||
		!repairAllowed(m.Relative) || earlierKey(m.Relative) != earlierKey(r.Name) ||
		checkSeparation(b.Root, b.Out, m.Root) != nil || !within(m.path(), m.Root) {
		return false
	}
	st, e := safeExisting(m.path(), false)
	if e != nil || st.Size() != m.Size || !st.ModTime().Equal(m.Modified) {
		return false
	}
	if e = canRestoreHere(m.Root, repairItem{Name: m.Relative, Kind: r.Kind}); e != nil {
		return false
	}
	raw, e := readSystemBytes(m.path(), r.Kind == "SQLite")
	return e == nil && int64(len(raw)) == m.Size && hash(raw) == m.SHA256
}

// This only stages a copy. No live file is created, renamed or removed.
// The confirmed Restore action also serves the one-file startup workflow.
func (b *repairBatch) stageEarlier(ctx context.Context, i int, m earlierMatch) error {
	if i < 0 || i >= len(b.Items) {
		return errors.New("Select a file in Recovery")
	}
	r := b.Items[i]
	if r.Earlier != nil || !r.Held || !r.OriginalSaved || r.Kind != checkKind(r.Name) || !repairAllowed(r.Name) ||
		b.Safety != safetyRoot(b.Root, b.Folder) || !inRepairStore(b.Folder, b.Out) || !strings.HasPrefix(filepath.Base(b.Folder), "CodexRecovery-Repairs-") {
		return errors.New("Select a preserved original first")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, e := safeRoot(b.Root); e != nil {
		return e
	}
	if _, e := safeOutput(b.Folder, b.Root); e != nil {
		return e
	}
	if !m.stillValid(*b, r) {
		return errors.New("The backup changed or is unavailable. Choose the backup folder again")
	}
	if e := vacant(b.Root, r); e != nil {
		return e
	}
	if !matchesCopy(b.heldPath(r), r.OldHash, r.OldSize) {
		return errors.New("The original in Safety is missing or changed")
	}
	check, data := inspectEarlier(ctx, filepath.Join(b.Folder, "Originals"), m.Root, r, m.Relative)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !check.Usable || check.SHA256 != m.SHA256 || !check.Modified.Equal(m.Modified) {
		return fmt.Errorf("Comparison changed. %s %s", check.Summary, check.Detail)
	}
	original := r
	original.Selected = false
	r.previous = &original
	r.Earlier = &check
	r.FromBackup = check.path()
	r.NewHash, r.NewSize = hash(data), int64(len(data))
	r.DecodedSHA256 = ""
	if compressed(r.Name) {
		plain, e := decodedLive(r.Name, data)
		if e != nil || len(plain) == 0 {
			return errors.New("The staged session could not be decoded")
		}
		r.DecodedSHA256 = hash(plain)
	}
	dest := b.ready(r)
	if _, e := os.Lstat(dest); os.IsNotExist(e) {
		if err := verifiedWrite(dest, data); err != nil {
			return err
		}
	}
	saved, e := readSystemBytes(dest, r.Kind == "SQLite")
	if e != nil || hash(saved) != r.NewHash || !checkedLogDigest(r, saved) {
		return errors.New("The staged backup did not match. Both originals are safe")
	}
	f := checkedFile(ctx, b.readyRoot(r), r.Name)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.Status != healthy || f.SHA256 != r.NewHash || !f.CanBackup {
		return errors.New("Staged backup did not pass the final check")
	}
	r.State, r.Selected, r.Lost = readyState, false, 0
	r.Note = "Using backup modified " + check.date() + ". " + check.Detail
	b.Items[i] = r
	return nil
}

func (r *repairItem) resetEarlier() {
	if r.Held && r.Earlier != nil && r.previous != nil {
		*r = *r.previous
		r.Selected = false
	}
}
