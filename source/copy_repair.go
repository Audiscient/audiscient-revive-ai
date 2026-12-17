package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// A copy result is deliberately separate from a repairBatch. It has no
// installation commands, no Held flags and no authority over a live path.
type copyInput struct{ Root, Relative, Expected string }
type copyRecord struct {
	Preserved                       bool
	Input                           copyInput
	Name, Kind, State, Note         string
	OldHash, NewHash, DecodedSHA256 string
	Kept, Omitted                   int
}
type copyResult struct {
	Folder string
	Files  []copyRecord
}

func (s copyInput) path() string               { return filepath.Join(s.Root, s.Relative) }
func (c copyResult) ready(r copyRecord) string { return filepath.Join(c.Folder, "Ready", r.Name) }
func (c copyResult) count() int {
	n := 0
	for _, r := range c.Files {
		if r.State == readyState {
			n++
		}
	}
	return n
}

// Keep canonical relative paths for Codex logs even when chosen directly
// in Explorer. Loose downloads never gain a guessed installation path.
func pickedCopy(path, expected string) (copyInput, error) {
	if !filepath.IsAbs(path) {
		return copyInput{}, errors.New("Choose a file using its full path")
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	s := copyInput{dir, filepath.Base(path), expected}
	for n := 0; n < 4; n++ {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		rel, e := filepath.Rel(dir, path)
		if e == nil && (classify(rel) == "ROLLOUT" || checkKind(rel) == "SQLite") {
			s.Root, s.Relative = dir, rel
			break
		}
	}
	return s, nil
}
func (s copyInput) format() (name, kind, codec string) {
	rel := s.Relative
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, ":\x00") {
		return
	}
	name = rel
	if strings.EqualFold(rel, disabledName) {
		name = configName
	}
	kind = checkKind(name)
	codec = name
	if kind == "ROLLOUT" || kind == "SQLite" || kind == "TOML" {
		return
	}
	if parts := jsonSuffix.FindStringSubmatch(name); parts != nil && filepath.Base(name) == name {
		// Keep credential and secret exclusions even for numbered downloads.
		if checkKind(name+".json") == "" {
			return "", "", ""
		}
		if strings.EqualFold(parts[1], "json") {
			kind = "JSON"
		} else {
			kind = "JSONL"
		}
		codec = "copy.jsonl" + strings.ToLower(parts[2])
	}
	return
}
func (s copyInput) supported() bool { _, k, _ := s.format(); return k != "" }
func copyOutput(live, out string, items []copyInput) (string, error) {
	if len(items) == 0 {
		return "", errors.New("Choose at least one file to repair")
	}
	base, err := safeOutput(out, live)
	if err != nil {
		return "", err
	}
	for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(base)), "/") {
		if strings.HasPrefix(part, "codexrecovery-repairs-") || part == "codexrecovery-store" || part == "safety" || part == "originals" {
			return "", errors.New("Choose a save folder outside your backup store and Safety folders")
		}
	}
	names := map[string]bool{}
	for _, s := range items {
		name, kind, _ := s.format()
		if kind == "" || !filepath.IsAbs(s.Root) {
			return "", errors.New("Choose a supported local settings file, database or chat log. Credential files are excluded")
		}
		if within(base, s.Root) || sameFolder(base, s.Root) || within(copiesHome(base), s.Root) || sameFolder(copiesHome(base), s.Root) {
			return "", errors.New("Choose a separate save folder outside the source folder")
		}
		key := strings.ToLower(filepath.ToSlash(name))
		if names[key] {
			return "", fmt.Errorf("Two files have the same output name. Repair them separately: %s", name)
		}
		names[key] = true
	}
	return base, nil
}
func repairCopies(ctx context.Context, live, out string, items []copyInput, progress func(string, int, int)) (copyResult, error) {
	return writeCopies(ctx, live, out, items, progress, false)
}
func writeCopies(ctx context.Context, live, out string, items []copyInput, progress func(string, int, int), keepOnly bool, planned ...string) (c copyResult, err error) {
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	base, e := copyOutput(live, out, items)
	if e != nil {
		return c, e
	}
	c.Folder, e = createRun(base, live, "Copies", planned...)
	if e != nil {
		return c, e
	}
	var report strings.Builder
	report.WriteString("AUDISCIENT REVIVE AI    /    COPY REPAIR\r\n\r\nSources stay in place. Originals holds verified copies of readable, unchanged inputs.\r\nReady holds verified results. Check omissions before deciding whether to use a copy.\r\nA valid format cannot establish that a chat is complete.\r\n")
	for i, s := range items {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(s.Relative, i+1, len(items))
		}
		name, kind, codec := s.format()
		r := copyRecord{Input: s, Name: name, Kind: kind, State: "Review"}
		if e := r.run(ctx, c.Folder, codec, keepOnly); e != nil {
			r.State = "Skipped"
			r.Note = e.Error()
			r.NewHash = ""
		}
		c.Files = append(c.Files, r)
		fmt.Fprintf(&report, "\r\n%s    %s\r\n%s\r\n", r.State, s.path(), r.Note)
		if r.Preserved {
			fmt.Fprintf(&report, "Verified original    %s\r\nSHA-256    %s\r\n", c.preserved(r), r.OldHash)
		} else {
			report.WriteString("No verified original was saved. No repair made.\r\n")
		}
		if r.State == readyState {
			fmt.Fprintf(&report, "Saved copy    %s\r\n", c.ready(r))
		}
	}
	if ctx.Err() != nil {
		report.WriteString("\r\nStopped early. Check the results above for completed files.\r\n")
	}
	if e = jsonNew(filepath.Join(c.Folder, "Copy-report.json"), c); e != nil {
		return c, e
	}
	if e = verifiedWrite(filepath.Join(c.Folder, "Read-me.txt"), []byte(report.String())); e != nil {
		return c, e
	}
	return c, ctx.Err()
}
func (r *copyRecord) run(ctx context.Context, folder, codec string, keepOnly bool) error {
	s := r.Input
	st, e := safeExisting(s.path(), false)
	if e != nil {
		return e
	}
	if st.Size() > maxFile || r.Kind == "TOML" && st.Size() > maxTOML {
		return errors.New("Over the repair size limit. Try File > Extract readable text for a session")
	}
	raw, e := readSystemBytes(s.path(), r.Kind == "SQLite")
	if e != nil {
		return e
	}
	r.OldHash = hash(raw)
	if s.Expected != "" && s.Expected != r.OldHash {
		return errors.New("This file changed. Check it again before repairing")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	preserved := filepath.Join(folder, "Originals", s.Relative)
	if e = atomicStore(preserved, raw, nil, false); e != nil {
		return e
	}
	saved, e := readSystemBytes(preserved, r.Kind == "SQLite")
	if e != nil || !bytes.Equal(saved, raw) || hash(saved) != r.OldHash {
		return errors.New("The separate original could not be verified")
	}
	r.Preserved = true
	if !matchesCopy(s.path(), r.OldHash, int64(len(raw))) {
		return errors.New("Input changed after copying. Keep the verified snapshot and rescan")
	}
	if r.Kind == "SQLite" && dbIdle(s.path()) != nil {
		return errors.New("Database companions changed. Do not use this file in isolation")
	}
	if keepOnly {
		r.State = "Saved"
		r.Note = "Verified original only. No repair attempted."
		return nil
	}
	if r.Kind == "SQLite" {
		f := checkedFile(ctx, s.Root, s.Relative)
		r.Note = f.Detail
		if f.Status == healthy && f.SHA256 == r.OldHash {
			r.State = "Passed"
		} else {
			r.Note += " Use a healthy backup. Database bytes are never stripped."
		}
		return nil
	}
	if len(raw) == 0 {
		r.Note = "Empty file. Look for a backup if you expected content."
		return nil
	}
	plain, e := decodedLive(codec, saved)
	if e != nil {
		r.Note = "Could not decode the entire file. Check the format or try File > Extract readable text. No repair attempted."
		return nil
	}
	if len(bytes.Trim(plain, " \t\r\n\x00")) == 0 {
		r.Note = "No readable content. Look for a healthy backup."
		return nil
	}
	if _, enc, err := decode(plain[:min(65536, len(plain))]); err != nil || enc != "UTF-8" || !utf8.Valid(plain) {
		r.Note = "The text encoding is uncertain. No repair attempted."
		return nil
	}
	if why := foreignText(plain, r.Kind); why != "" {
		r.State, r.Note = "Review", why
		return nil
	}
	checkShape := func(data []byte) bool {
		var why string
		if strings.EqualFold(r.Name, configName) {
			why = configMismatch(data)
		} else if r.Kind == "JSONL" || r.Kind == "ROLLOUT" {
			why = checkLogBytes(r.Name, data)
		}
		if why != "" {
			r.State, r.Note = "Review", "Original saved. "+why+" No compatible replacement was established."
			return false
		}
		return true
	}
	lines := r.Kind == "ROLLOUT" || r.Kind == "JSONL"
	var audit *jsonAudit
	if r.Kind == "TOML" {
		v := parseTOML(plain)
		if v.State == "valid" && len(v.Shape) > 0 {
			if !checkShape(plain) {
				return nil
			}
			r.State, r.Note = "Passed", "No repair needed."
			return nil
		}
		if v.State == "unavailable" {
			r.Note = "The TOML parser is unavailable."
			return nil
		}
	} else {
		audit, e = auditJSON(ctx, plain, lines, true)
		if e != nil {
			return e
		}
		if audit.reviewOnly() || audit.BadUTF8 > 0 || audit.Blank > 0 || lines && audit.Syntax+audit.Trailing > 0 && bytes.IndexByte(plain, 0) >= 0 {
			r.Note = "Ambiguous JSON, unexpected values or blank lines. Check the file before changing it. " + audit.first()
			return nil
		}
		if audit.invalid() == 0 {
			if audit.valid() == 0 || audit.Scalars > 0 {
				r.Note = "Unexpected JSON structure. Check the file type."
				return nil
			}
			if !checkShape(plain) {
				return nil
			}
			r.State, r.Note = "Passed", "No format error found. Original saved without repair."
			return nil
		}
		if lines && plain[len(plain)-1] != '\n' && audit.Syntax > 0 && !strictJSON(plain[bytes.LastIndexByte(plain, '\n')+1:]) {
			r.Note = "The last record may still be writing. Check again when idle."
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if bytes.IndexByte(plain, 0) < 0 {
		r.State, r.Note = "Review", "Syntax needs review. No raw NULs were found. Compare an independent copy."
		return nil
	}
	body, lost, note := repairText(repairItem{Name: codec, Kind: r.Kind}, saved)
	if len(body) == 0 || bytes.Equal(body, plain) {
		r.Note = "No reliable repair found. Try a healthy backup."
		if audit != nil {
			r.Note += " " + audit.first()
		}
		return nil
	}
	if r.Kind == "TOML" {
		v := parseTOML(body)
		if v.State != "valid" || len(v.Shape) == 0 {
			return errors.New("The proposed settings failed their check")
		}
	} else {
		out, err := auditJSON(ctx, body, lines, true)
		if err != nil || out.invalid() != 0 || out.uncertain() != 0 || out.valid() == 0 || out.Scalars != 0 || out.Blank != 0 || lines && out.Arrays > 0 {
			return errors.New("The proposed JSON failed to parse cleanly")
		}
		if lines {
			if out.Objects != audit.Objects+audit.Padded || lost != audit.invalid()-audit.Padded {
				return errors.New("Record counts did not reconcile. Check the source manually")
			}
			r.Kept = out.Objects
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !checkShape(body) {
		return nil
	}
	encoded := body
	if compressed(codec) {
		encoded, e = encodeCheckedLog(codec, body)
		if e != nil {
			return e
		}
		note += " Zstandard round trip verified."
	}
	if !matchesCopy(preserved, r.OldHash, int64(len(raw))) {
		r.Preserved = false
		return errors.New("The saved original changed. No repair was published")
	}
	if !matchesCopy(s.path(), r.OldHash, int64(len(raw))) {
		return errors.New("Source changed. Check it again")
	}
	target := filepath.Join(folder, "Ready", r.Name)
	if e = atomicStore(target, encoded, nil, false); e != nil {
		return e
	}
	written, e := readBoundedPath(target)
	if e != nil {
		return e
	}
	decoded, e := decodedLive(codec, written)
	if e != nil || !bytes.Equal(decoded, body) || !bytes.Equal(written, encoded) {
		return errors.New("Saved result failed verification. Do not use this file")
	}
	r.NewHash, r.DecodedSHA256 = hash(written), hash(body)
	r.State, r.Note, r.Omitted = readyState, note, lost
	if lost > 0 {
		r.Note = fmt.Sprintf("%d readable records kept. %d unreadable lines omitted. ", r.Kept, lost)
		if lost == 1 {
			r.Note = fmt.Sprintf("%d readable records kept. One unreadable line omitted. ", r.Kept)
		}
		r.Note += audit.first() + " We cannot tell what was there."
		if compressed(codec) {
			r.Note += " Zstandard verified."
		}
	}
	return nil
}
