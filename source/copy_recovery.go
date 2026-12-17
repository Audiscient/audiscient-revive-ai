package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The only bridge to Recovery is an explicit review. Stage a second copy
// in a live-root plan. Neither restore nor cleanup may target the export.
type recoveryChoice struct {
	File      copyRecord
	Directory string
	Backup    earlierMatch
}

func (p recoveryChoice) name() string {
	if p.Backup.Usable {
		return p.Backup.Target
	}
	return p.File.Name
}
func (p recoveryChoice) material(ctx context.Context, root string, r repairItem) ([]byte, int, string, error) {
	if p.Backup.Usable {
		m := p.Backup
		if m.OldHash != r.OldHash {
			return nil, 0, "", errors.New("Current file changed since comparison")
		}
		cm, data := inspectEarlier(ctx, root, m.Root, r, m.Relative)
		if !cm.Usable || cm.SHA256 != m.SHA256 || !cm.Modified.Equal(m.Modified) {
			return nil, 0, "", errors.New("Backup comparison changed. Check the file again")
		}
		return data, 0, "Backup from " + m.date() + ". " + cm.Detail, nil
	}
	rec := p.File
	if rec.State != readyState || rec.Name != r.Name || rec.Kind != r.Kind || rec.NewHash == "" || rec.OldHash == "" || !filepath.IsAbs(p.Directory) {
		return nil, 0, "", errors.New("Choose a verified repaired copy")
	}
	proposed := filepath.Join(p.Directory, "Ready")
	raw, e := readBoundedPath(filepath.Join(proposed, r.Name))
	if e != nil || hash(raw) != rec.NewHash {
		return nil, 0, "", errors.New("The repaired copy changed or is missing")
	}
	f := checkedFile(ctx, proposed, r.Name)
	if f.Status != healthy || !f.CanBackup || f.SHA256 != rec.NewHash {
		return nil, 0, "", errors.New("The repaired file could not be verified again")
	}
	if rec.OldHash != r.OldHash {
		if rootKey(root) == rootKey(rec.Input.Root) {
			return nil, 0, "", errors.New("The original file changed after repair. Recheck it before recovery")
		}
		// A different damaged backup is never interchangeable by name alone.
		// Protect settings and IDs as well as the positions of readable messages.
		if r.Kind != "ROLLOUT" && r.Kind != "JSONL" {
			return nil, 0, "", errors.New("This repair is for a different version. Review the current file separately")
		}
		cm, _ := inspectEarlier(ctx, root, proposed, r, r.Name)
		if !cm.Usable || cm.Intact == 0 || cm.SHA256 != rec.NewHash {
			return nil, 0, "", errors.New("This copy cannot be matched to all readable records in Codex. Keep it separate")
		}
	}
	return raw, rec.Omitted, rec.Note, nil
}

func validateDestination(root string) error {
	for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(root)), "/") {
		if strings.HasPrefix(part, "codexrecovery-repairs-") || strings.HasPrefix(part, "codexrecovery-copies-") || part == "codexrecovery-store" || part == "safety" || part == "originals" || part == "ready" || part == strings.ToLower(copiesDirectory) {
			return errors.New("Choose the active Codex folder as the destination. Leave saved copies separate")
		}
	}

	return nil
}
func reviewChoice(ctx context.Context, live, out string, choice recoveryChoice, prior repairBatch) (repairBatch, error) {
	fail := func(e error) (repairBatch, error) { return repairBatch{}, e }
	name := choice.name()
	root, e := safeRoot(live)
	if e != nil {
		return fail(errors.New("Choose your Codex data folder in Change folders before reviewing a replacement"))
	}
	if e = validateDestination(root); e != nil {
		return fail(e)
	}
	if !repairAllowed(name) || !filepath.IsLocal(name) {
		return fail(errors.New("This file has no recognized Codex destination. Keep the repaired copy for inspection"))
	}
	if _, e = safeOutput(out, root); e != nil {
		return fail(e)
	}
	if choice.Backup.Usable {
		if e = checkSeparation(root, out, choice.Backup.Root); e != nil {
			return fail(e)
		}
	} else if within(choice.Directory, root) || within(root, choice.Directory) || !strings.HasPrefix(filepath.Base(choice.Directory), "CodexRecovery-Copies-") {
		return fail(errors.New("Keep repaired copies separate from Codex"))
	}
	if e = canRestoreHere(root, repairItem{Name: name, Kind: checkKind(name)}); e != nil {
		return fail(e)
	}
	if e = ctx.Err(); e != nil {
		return fail(e)
	}
	// A held plan retains all other rows and both safety copies. The
	// replacement is re-bound to the original only if both copies match.
	if prior.heldCount() > 0 {
		if rootKey(root) != rootKey(prior.Root) || prior.Out != out || prior.Safety != safetyRoot(prior.Root, prior.Folder) || !inRepairStore(prior.Folder, out) {
			return fail(errors.New("Return to the original recovery before reviewing this copy"))
		}
		b := prior.clone()
		for i, r := range b.Items {
			if !r.Held || r.Name != name {
				continue
			}
			if vacant(root, r) != nil || !matchesCopy(b.heldPath(r), r.OldHash, r.OldSize) || !matchesCopy(b.original(r), r.OldHash, r.OldSize) {
				return fail(errors.New("The safety pair or destination changed"))
			}
			data, lost, note, err := choice.material(ctx, filepath.Join(b.Folder, "Originals"), r)
			if err != nil {
				return fail(err)
			}
			if _, e = safeExisting(b.Folder, true); e != nil {
				return fail(e)
			}
			dir, err := os.MkdirTemp(b.Folder, "Reviewed-")
			if err != nil {
				return fail(err)
			}
			r.reviewedDir = dir
			r.Earlier, r.previous = nil, nil
			for j := range b.Items {
				b.Items[j].Selected = false
			}
			if err = stageReview(ctx, &b, &r, data, lost, note, choice); err != nil {
				return fail(err)
			}
			b.Items[i] = r
			return b, nil
		}
		return fail(errors.New("Finish the active Safety recovery first. Your separate copy stays available"))
	}
	if prior.count(installedState) > 0 {
		return fail(errors.New("An active recovery still has Undo available. Start a new check before replacing that plan"))
	}
	f := checkedFile(ctx, root, name)
	if !canPick(f) {
		return fail(errors.New("No matching damaged file is eligible in Codex. Healthy or changed files stay in place. For a missing file, reopen its Safety folder"))
	}
	r := repairItem{Name: name, Kind: f.Kind, OldHash: f.SHA256, OldSize: f.Size}
	data, lost, note, e := choice.material(ctx, root, r)
	if e != nil {
		return fail(e)
	}
	old, e := readSystemBytes(filepath.Join(root, name), r.Kind == "SQLite")
	if e != nil || hash(old) != r.OldHash {
		return fail(errors.New("Source changed while reviewing. Recheck this file"))
	}
	store, e := storeRoot(out, root)
	if e != nil {
		return fail(e)
	}
	unlock, e := storeLock(store)
	if e != nil {
		return fail(e)
	}
	defer unlock()
	reviews, e := readDecisions(store)
	if e != nil {
		return fail(e)
	}
	if rev, ok := reviews[name]; ok && rev.SHA256 == r.OldHash && (rev.Decision == "PASSED" || rev.Decision == "DEFERRED") {
		return fail(errors.New("A saved review blocks this replacement"))
	}
	folder, e := newWork(out, root, "Repairs")
	if e != nil {
		return fail(e)
	}
	b := repairBatch{Root: root, Folder: folder, Out: out}
	if e = verifiedWrite(b.original(r), old); e != nil {
		return fail(e)
	}
	r.OriginalSaved = true
	if e = stageReview(ctx, &b, &r, data, lost, note, choice); e != nil {
		return fail(e)
	}
	b.Items = []repairItem{r}
	if e = jsonNew(filepath.Join(folder, "Repair-plan.json"), b); e != nil {
		return fail(e)
	}
	return b, nil
}
func stageReview(ctx context.Context, b *repairBatch, r *repairItem, data []byte, lost int, note string, p recoveryChoice) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.NewHash, r.NewSize = hash(data), int64(len(data))
	if r.NewHash == r.OldHash || len(data) == 0 {
		return errors.New("No replacement is needed")
	}
	r.State, r.Note, r.Lost, r.Selected = readyState, note, lost, false
	r.DecodedSHA256, r.FromBackup, r.sourceCheck = "", "", nil
	if p.Backup.Usable {
		r.FromBackup = p.Backup.path()
		r.sourceCheck = &p.Backup
	} else if !strings.EqualFold(p.File.Input.Root, b.Root) && !strings.EqualFold(p.File.Input.Root, b.Safety) {
		r.FromBackup = p.File.Input.path()
	}
	if compressed(r.Name) {
		d, e := decodedLive(r.Name, data)
		if e != nil {
			return e
		}
		r.DecodedSHA256 = hash(d)
	}
	if e := verifiedWrite(b.ready(*r), data); e != nil {
		return e
	}
	check := checkedFile(ctx, b.readyRoot(*r), r.Name)
	if check.Status != healthy || check.SHA256 != r.NewHash || !check.CanBackup {
		return fmt.Errorf("Failed to verify %s for recovery", r.Name)
	}
	return ctx.Err()
}
