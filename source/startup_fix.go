package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const configName = "config.toml"
const disabledName = "config.toml.disabled"

type startupReview struct {
	planned   string
	Root, Out string
	File      Finding
	Check     chainFinding
	Options   earlierResults
	MayMove   bool
}

// Reuse the completed scan, including the candidate that was shown. Do not
// turn a review of a copied profile into an offer to edit its settings.
func startupAfterScan(ctx context.Context, s ScanResult, out string, options earlierResults) startupReview {
	c := options.Checks[configName]
	if !c.Copied || ctx.Err() != nil || c.Hash == "" || !options.lookup(configName, c.Hash).Usable {
		return startupReview{}
	}
	active, e := userCodexRoot()
	if e != nil || rootKey(active) != rootKey(s.Root) {
		return startupReview{}
	}
	for _, f := range s.Findings {
		if f.Relative == configName && f.SHA256 == c.Hash && startupInvalid(c, s.Root, f) && ctx.Err() == nil {
			return startupReview{Root: s.Root, Out: out, File: f, Check: c, Options: options, MayMove: true}
		}
	}
	return startupReview{}
}

func startupInvalid(c chainFinding, root string, f Finding) bool {
	return c.Copied && c.Hash == f.SHA256 && (c.Verdict == chainSyntax || c.Verdict == chainPadding || c.Verdict == chainDamage) && invalidStartupFile(root, f)
}

func userCodexRoot() (string, error) {
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return "", e
		}
		dir = filepath.Join(home, ".codex")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("Use an absolute Codex home folder")
	}
	return safeRoot(dir)
}

// A parser error by itself never enables the ordinary repair checkboxes.
// This separate, confirmed recovery applies only to the user's top-level
// config, only on stable UTF-8 input with a reproducible parse failure.
func invalidStartupFile(root string, f Finding) bool {
	if f.Relative != configName || f.Kind != "TOML" || f.Size <= 0 || f.Size > maxTOML || !f.CanBackup || f.SHA256 == "" || f.Encoding != "UTF-8" || reviewBlocks(f) {
		return false
	}
	b, e := readBoundedPath(filepath.Join(root, configName))
	if e != nil || int64(len(b)) != f.Size || hash(b) != f.SHA256 || !utf8.Valid(b) || bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) {
		return false
	}
	a, other := parseTOML(b), fullTOML(b)
	return a.State == "invalid" && other.State == "invalid"
}

func inspectStartup(ctx context.Context, root, out, dir string, progress func(string, int, int)) (startupReview, error) {
	var result startupReview
	live, e := userCodexRoot()
	if e != nil {
		return result, e
	}
	root, e = safeRoot(root)
	if e != nil || rootKey(root) != rootKey(live) {
		return result, errors.New("Choose your active Codex home for startup recovery. Project and backup folders are protected")
	}
	if e = checkSeparation(root, out, dir); e != nil {
		return result, e
	}
	result.Root, result.Out = root, out
	if _, e = safeExisting(filepath.Join(root, configName), false); e != nil {
		if os.IsNotExist(e) {
			result.Check = chainFinding{Verdict: "No user config", Note: "No config.toml is present. Open the app and check again. There is nothing to move."}
			return result, nil
		}
		return result, e
	}
	f := checkedFile(ctx, root, configName)
	result.File = f
	s := ScanResult{Root: root, Findings: []Finding{f}}
	result.Options, e = bestBackups(ctx, root, out, dir, s, repairBatch{}, progress)
	if e != nil {
		return result, e
	}
	if progress != nil {
		progress("Verifying a private copy of config.toml", 1, 1)
	}
	result.Check, _ = verifyCopy(ctx, root, f)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	result.MayMove = startupInvalid(result.Check, root, f)
	if !result.MayMove && f.Size == 0 && f.CanBackup {
		result.Check = chainFinding{Verdict: "Valid empty configuration", Note: "An empty TOML file is valid. No settings need to be moved."}
	}
	return result, nil
}

func (d startupReview) savedOriginal() string {
	if d.planned == "" {
		return copiesHome(d.Out)
	}
	return filepath.Join(d.planned, "Originals", configName) + "\n\nMoved file\n" + filepath.Join(safetyRoot(d.Root, d.planned), disabledName)
}
func (d startupReview) prompt() string {
	text := d.Check.description()
	if !d.MayMove {
		return text + "\n\nNo file will be moved. A valid file may still contain unsupported settings."
	}
	if m := d.Options.lookup(configName, d.File.SHA256); m.Usable {
		text += "\n\nValid backup modified " + m.date() + "\n" + m.path() + "\nChoose Use backup in Recovery before reopening if you want these settings."
	} else {
		text += "\n\nNo compatible backup found in the locations checked."
	}
	return text + "\n\nClose Codex and ChatGPT. Save a verified copy, then rename and move only this file to Safety as " + disabledName + "?\n" + filepath.Join(d.Root, configName) + "\n\nVerified original\n" + d.savedOriginal() + "\n\nThis sets aside your preferences. Check permissions before resuming work. Return originals can undo the move while the original path is empty."
}

func (d startupReview) restorePrompt() string {
	m := d.Options.lookup(configName, d.File.SHA256)
	return "The active config.toml failed repeated TOML checks.\n" + d.Check.description() +
		"\n\nNewest matching backup with valid settings syntax\n" + m.date() + "   (local modification time)\n" + m.path() +
		"\n\nReplace only\n" + filepath.Join(d.Root, configName) +
		"\n\nCheck that you trust this backup. Older settings can change permissions, tools and preferences. Syntax cannot prove that these settings will work." +
		"\n\nClose Codex and ChatGPT first. The damaged original will move to Safety and a second copy will be saved at\n" + d.savedOriginal() +
		"\n\nRestore the checked backup now?"
}

// One explicit approval covers exactly the displayed pair of files. Never
// substitute another version, or fall back to a reset if restoration fails.
func restoreStartup(ctx context.Context, d startupReview, approved bool) (repairBatch, error) {
	var b repairBatch
	if !approved || !d.MayMove || d.File.Relative != configName || d.File.Kind != "TOML" || d.Check.Hash != d.File.SHA256 {
		return b, errors.New("Confirm the specific settings backup first")
	}
	if e := ctx.Err(); e != nil {
		return b, e
	}
	m := d.Options.lookup(configName, d.File.SHA256)
	item := repairItem{Name: configName, Kind: "TOML", OldHash: d.File.SHA256, OldSize: d.File.Size}
	if !m.stillValid(repairBatch{Root: d.Root, Out: d.Out}, item) {
		return b, errors.New("The proposed backup changed or is unavailable. Check files again. Nothing moved")
	}
	check, data := inspectEarlier(ctx, d.Root, m.Root, item, m.Relative)
	if !check.Usable || check.SHA256 != m.SHA256 || !check.Modified.Equal(m.Modified) || hash(data) != m.SHA256 {
		return b, errors.New("The configuration or backup failed its final check. Nothing moved")
	}
	b, e := moveStartup(ctx, d, true)
	if e == nil {
		e = b.stageEarlier(ctx, 0, m)
	}
	if e == nil {
		b.Items[0].Selected = true
		e = b.act(batchRestore, true, nil)
	}
	if e != nil && b.heldCount() > 0 {
		// Only return bytes to a still-empty slot. A new config wins any race.
		if undo := b.act(batchReturn, true, nil); undo != nil {
			return b, fmt.Errorf("%w. Could not return the original automatically (%v). Check Recovery and keep both safety copies in %s and %s", e, undo, b.Folder, b.Safety)
		}
		return b, fmt.Errorf("%w. The original was returned unchanged. Copies are in %s", e, b.Folder)
	}
	return b, e
}

func moveStartup(ctx context.Context, d startupReview, approved bool) (repairBatch, error) {
	var b repairBatch
	if !approved || !d.MayMove {
		return b, errors.New("Confirmation and a failed syntax check are required")
	}
	if ctx.Err() != nil {
		return b, ctx.Err()
	}
	root, e := userCodexRoot()
	if e != nil || rootKey(root) != rootKey(d.Root) {
		return b, errors.New("Codex home changed. Check again")
	}
	if e = checkCodexClosed(); e != nil {
		return b, e
	}
	out, e := safeOutput(d.Out, root)
	if e != nil {
		return b, e
	}
	f := checkedFile(ctx, root, configName)
	if !sameVerdict(d.File, f) || !invalidStartupFile(root, f) {
		return b, errors.New("Settings changed or are no longer invalid. Nothing moved")
	}
	store, e := storeRoot(out, root)
	if e != nil {
		return b, e
	}
	unlock, e := storeLock(store)
	if e != nil {
		return b, e
	}
	defer unlock()
	if history, err := readHistory(root, out); err != nil {
		return b, err
	} else if history.pending() {
		return b, errors.New(interruptionHint)
	}
	reviews, e := readDecisions(store)
	if e != nil {
		return b, e
	}
	if rev, ok := reviews[configName]; ok && rev.SHA256 == f.SHA256 && (rev.Decision == "PASSED" || rev.Decision == "DEFERRED") {
		return b, errors.New("A saved review protects these settings")
	}
	data, e := readBoundedPath(filepath.Join(root, configName))
	if e != nil || hash(data) != f.SHA256 {
		return b, errors.New("Settings changed during verification")
	}
	b = repairBatch{Root: d.Root, Out: d.Out, Startup: true}
	if d.planned == "" {
		d.planned = proposeRun(out, "Repairs")
	}
	b.Folder, e = createRun(out, root, "Repairs", d.planned)
	if e != nil {
		return b, e
	}
	b.Safety = safetyRoot(b.Root, b.Folder)
	if e = ensureSafety(b); e != nil {
		return b, e
	}
	r := repairItem{Name: configName, Kind: "TOML", OldHash: f.SHA256, OldSize: f.Size, State: "Set aside", Note: "Waiting for a new config.toml. Reopen the app or return the original while the path is empty."}
	if e = verifiedWrite(b.original(r), data); e != nil {
		return b, e
	}
	r.OriginalSaved = true
	if ctx.Err() != nil {
		return b, ctx.Err()
	}
	e = b.hold(&r)
	b.Items = []repairItem{r}
	if e != nil {
		return b, e
	}
	return b, jsonNew(filepath.Join(b.Folder, "Repair-plan.json"), b)
}

// Accept an empty TOML file as valid defaults. Detect a replacement only
// after two matching checks. Never modify the newly created file.
func recreatedConfig(root string) (string, string) {
	path := filepath.Join(root, configName)
	st, e := safeExisting(path, false)
	if os.IsNotExist(e) {
		return "", ""
	}
	if e != nil || st.Size() > maxTOML {
		return "unreadable", "A new config appeared but could not be checked. It was left untouched."
	}
	b, e := readBoundedPath(path)
	if e != nil || int64(len(b)) != st.Size() {
		return "", ""
	}
	h := hash(b)
	v := parseTOML(b)
	if v.State != "valid" {
		return h, "A new config appeared. " + v.detail() + " It was left untouched."
	}
	if len(v.Shape) == 0 {
		return h, "A new config.toml appeared. Empty settings are valid TOML. Both original copies are safe."
	}
	return h, fmt.Sprintf("A new config.toml appeared and passed the syntax check (%d bytes). Both original copies are safe.", len(b))
}
