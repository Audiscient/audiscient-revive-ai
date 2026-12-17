package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	projectCopyFormat           = "3.6.0-project-copy-v1"
	projectCopyManifestLimit    = int64(128) << 20
	projectCopyFileLimit        = int64(32) << 20
	projectCopyTotalLimit       = int64(512) << 20
	projectCopyEntryLimit       = 10000
	projectCopyIncomplete       = "COPY_INCOMPLETE.txt"
	projectCopyIncompleteNotice = "This project copy did not finish verification and must not be treated as complete.\nThe original project and saved recovery export were not replaced.\nThe application will refuse to reuse this incomplete folder as a completed copy.\n"
)

type ProjectCopyEntry struct {
	Relative, ArtifactPath, SHA256, Source, Note string
	Bytes                                        int64
}

type ProjectCopyPlan struct {
	Source, ExportFolder, Destination, PlanHash string
	Entries                                     []ProjectCopyEntry
	Warnings                                    []string
}

type projectCopyReceipt struct {
	Format, ExportManifestSHA256 string
	Plan                         ProjectCopyPlan
}

// Only full-file snapshots qualify. Text decoded from a declared encoding is
// explicitly qualified; inferred encodings and reconstructed candidates do not.
func projectCopyEligible(a SalvageArtifact) bool {
	return a.Kind == "Available project text" && a.Confidence == "Exact available snapshot" ||
		a.Kind == "Git file version" && a.Confidence == "Exact historical Git blob" ||
		a.Kind == "Decoded project text" && a.Confidence == "Decoded text"
}

func projectCopyHashValid(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32
}

// Case-insensitive filesystems can equate more Unicode forms than ToLower.
// Use the representative of the complete simple-fold cycle for collisions.
func projectCopyCaseKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		key := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < key {
				key = next
			}
		}
		b.WriteRune(key)
	}
	return b.String()
}

func projectCopyRelative(rel string) error {
	if !utf8.ValidString(rel) {
		return errors.New("Project filenames must be valid UTF-8 so their exact names survive the saved plan")
	}
	if len(rel) == 0 || len(rel) > 2048 || len(strings.Split(rel, "/")) > 64 {
		return errors.New("Project copy path exceeds its length or depth budget")
	}
	if !projectSupportedPath(rel) {
		return fmt.Errorf("Unsupported or unsafe project copy path: %s", boundedSalvageMetadata(rel, 250))
	}
	if _, e := salvageArtifactPath(filepath.Join(string(filepath.Separator), "safe-copy-root"), rel); e != nil {
		return e
	}
	// Win32 additionally recognizes superscript 1/2/3 in device aliases. Do
	// this check on every platform so a copy prepared on Unix stays portable.
	replacer := strings.NewReplacer("¹", "1", "²", "2", "³", "3")
	for _, part := range strings.Split(rel, "/") {
		stem := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if strings.HasSuffix(stem, " ") {
			return errors.New("A project filename has an ambiguous Windows basename")
		}
		device := replacer.Replace(stem)
		if len(device) == 4 && (strings.HasPrefix(device, "COM") || strings.HasPrefix(device, "LPT")) &&
			device[3] >= '0' && device[3] <= '9' {
			return errors.New("A project filename is a Windows device alias")
		}
	}
	return nil
}

// A manifest is data, not instructions. Read a bounded regular file twice and
// reject changes, linked paths, extra JSON values and unknown schema fields.
func projectCopyReadManifest(ctx context.Context, folder string) (SalvageResult, []byte, error) {
	var r SalvageResult
	folder, e := canonical(folder)
	if e != nil {
		return r, nil, e
	}
	if _, e = safeExisting(folder, true); e != nil {
		return r, nil, e
	}
	p := filepath.Join(folder, "manifest.json")
	b, e := projectCopyReadStable(ctx, p, projectCopyManifestLimit)
	if e != nil {
		return r, nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&r); e != nil {
		return r, nil, errors.New("The saved export manifest could not be read safely")
	}
	var tail any
	if e = dec.Decode(&tail); e != io.EOF {
		return r, nil, errors.New("The saved export manifest has trailing data")
	}
	if r.Mode != "Project files" && r.Mode != "project-files" {
		return r, nil, errors.New("Create Project Copy requires a Project Files export, not session snippets or reconstruction candidates")
	}
	if !filepath.IsAbs(r.Source) || !filepath.IsAbs(r.Folder) || !filepath.IsAbs(r.ManifestPath) {
		return r, nil, errors.New("The export manifest does not contain absolute source/output locations")
	}
	recorded, e := canonical(r.Folder)
	if e != nil || rootKey(recorded) != rootKey(folder) || filepath.Clean(r.ManifestPath) != p {
		return r, nil, errors.New("The saved export manifest belongs to a different folder")
	}
	source, e := canonical(r.Source)
	if e != nil || within(folder, source) || within(source, folder) {
		return r, nil, errors.New("Project copy export overlaps the original project")
	}
	if _, e = safeExisting(source, true); e != nil && !os.IsNotExist(e) {
		return r, nil, errors.New("The original project location is linked or could not be checked safely")
	}
	if len(r.Artifacts) > projectCopyEntryLimit {
		return r, nil, errors.New("The saved export exceeds the project-copy item budget")
	}
	return r, b, nil
}

func projectCopyReadStable(ctx context.Context, p string, limit int64) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	st, e := safeExisting(p, false)
	if e != nil {
		return nil, e
	}
	if st.Size() < 0 || st.Size() > limit {
		return nil, errors.New("Saved project-copy metadata exceeds its read budget")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !os.SameFile(st, a) || !identityMatches(p, a) || st.Size() != a.Size() || !st.ModTime().Equal(a.ModTime()) {
		return nil, errors.New("Saved project-copy metadata changed before reading")
	}
	b, e := io.ReadAll(io.LimitReader(&countedReader{ctx: ctx, r: f}, a.Size()+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != a.Size() || !unchanged(f, a) {
		return nil, errors.New("Saved project-copy metadata changed during reading")
	}
	h, n, e := digestSalvagePath(ctx, p)
	if e != nil || n != int64(len(b)) || h != hash(b) || !unchanged(f, a) {
		return nil, errors.New("Saved project-copy metadata changed between verification reads")
	}
	return b, nil
}

func planProjectCopy(r SalvageResult) (ProjectCopyPlan, error) {
	return planProjectCopyContext(context.Background(), r)
}

func planProjectCopyContext(ctx context.Context, r SalvageResult) (ProjectCopyPlan, error) {
	saved, body, e := projectCopyReadManifest(ctx, r.Folder)
	if e != nil {
		return ProjectCopyPlan{}, e
	}
	// Bind the on-screen export to its saved content before creating a plan.
	a, e := json.Marshal(saved)
	if e != nil {
		return ProjectCopyPlan{}, e
	}
	b, e := json.Marshal(r)
	if e != nil || !bytes.Equal(a, b) {
		return ProjectCopyPlan{}, errors.New("The saved export changed or no longer matches the selected review. Open a fresh Project Files export")
	}
	return projectCopyPlanFromSaved(ctx, saved, hash(body))
}

func projectCopyPlanFromSaved(ctx context.Context, r SalvageResult, manifestSHA string) (ProjectCopyPlan, error) {
	p := ProjectCopyPlan{Source: r.Source, ExportFolder: r.Folder}
	seenExact := map[string]bool{}
	names := map[string]string{}
	files := map[string]bool{}
	dirs := map[string]bool{}
	var total int64
	excluded, duplicate, converted := 0, 0, 0
	for _, a := range r.Artifacts {
		if e := ctx.Err(); e != nil {
			return p, e
		}
		if !projectCopyEligible(a) {
			excluded++
			continue
		}
		if e := projectCopyRelative(a.OriginalPath); e != nil {
			return p, e
		}
		if seenExact[a.OriginalPath] {
			duplicate++
			continue
		}
		if !projectCopyHashValid(a.SHA256) || a.Bytes < 0 || a.Bytes > projectCopyFileLimit {
			return p, errors.New("A selected whole-file artifact has an invalid hash or exceeds the 32 MiB file budget")
		}
		total += a.Bytes
		if total > projectCopyTotalLimit {
			return p, errors.New("The assembled project copy would exceed 512 MiB")
		}
		parts := strings.Split(a.OriginalPath, "/")
		for i := range parts {
			name := strings.Join(parts[:i+1], "/")
			key := projectCopyCaseKey(name)
			if old, ok := names[key]; ok && old != name {
				return p, fmt.Errorf("Case-colliding project paths require review: %s and %s", old, name)
			}
			names[key] = name
			if i < len(parts)-1 {
				if files[key] {
					return p, fmt.Errorf("A project path is both a file and a directory: %s", name)
				}
				dirs[key] = true
			} else {
				if dirs[key] {
					return p, fmt.Errorf("A project path is both a file and a directory: %s", name)
				}
				files[key] = true
			}
		}
		artifact, e := salvageArtifactPath(r.Folder, a.Path)
		if e != nil {
			return p, e
		}
		st, e := safeExisting(artifact, false)
		if e != nil || st.Size() != a.Bytes {
			return p, fmt.Errorf("Saved whole-file artifact is missing or changed: %s", a.Path)
		}
		h, n, e := digestSalvagePath(ctx, artifact)
		if e != nil || h != a.SHA256 || n != a.Bytes {
			return p, fmt.Errorf("Saved whole-file artifact failed verification: %s", a.Path)
		}
		entry := ProjectCopyEntry{
			Relative: a.OriginalPath, ArtifactPath: a.Path, SHA256: a.SHA256,
			Source: a.Source, Note: a.Note, Bytes: a.Bytes,
		}
		if a.Kind == "Decoded project text" {
			entry.Note += " This copy uses decoded UTF-8 text rather than the original file encoding."
			converted++
		}
		p.Entries = append(p.Entries, entry)
		seenExact[a.OriginalPath] = true
	}
	if len(p.Entries) == 0 {
		return p, errors.New("No eligible whole project files are available. Fragments, inferred encodings, NUL-removal trials and session snippets remain review-only")
	}
	p.Warnings = []string{
		"Selection policy: the first eligible whole-file version for each exact path is used. Project Files exports list current files first, then recent Git versions. A historical version is not proof of the newest intended content.",
		fmt.Sprintf("The copy contains %d whole files (%d bytes). %d additional versions of selected paths and %d non-eligible review items are excluded.", len(p.Entries), total, duplicate, excluded),
		"Fragments, NUL-removal trials, uncertain encoding candidates and code extracted from conversations are not assembled into the project tree.",
		"Binary assets, dependencies, excluded folders, unsupported files and unavailable history may be missing. This is a source/text recovery copy; its build and runtime behaviour have not been verified.",
		"Backup/editor filenames retain their exact suffixes. A file named example.py.bak remains example.py.bak; it is not silently renamed to example.py.",
		"Files are copied into a new external directory. No original project file is replaced, no patch is applied and no code is run.",
	}
	if converted > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d selected files are known-encoding text converted to UTF-8. The raw originals remain in the recovery export.", converted))
	}
	if !r.Complete {
		p.Warnings = append(p.Warnings, "The source export was partial. Review its limitations before relying on the assembled copy.")
	}
	for _, warning := range r.Warnings {
		if len(p.Warnings) >= 110 {
			break
		}
		p.Warnings = append(p.Warnings, boundedSalvageMetadata("Export limitation: "+warning, 4096))
	}
	key, e := json.Marshal(struct {
		Format, Source, ExportFolder, ManifestSHA256 string
		Entries                                      []ProjectCopyEntry
		Warnings                                     []string
	}{projectCopyFormat, p.Source, p.ExportFolder, manifestSHA, p.Entries, p.Warnings})
	if e != nil {
		return p, e
	}
	p.PlanHash = hash(key)
	p.Destination = filepath.Join(p.ExportFolder, "project-copy-"+p.PlanHash[:32], "files")
	return p, nil
}

func createProjectCopy(ctx context.Context, p ProjectCopyPlan, approved bool) (string, error) {
	if !approved {
		return "", errors.New("Approve the concrete project-copy plan before creating files")
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	saved, manifest, e := projectCopyReadManifest(ctx, p.ExportFolder)
	if e != nil {
		return "", e
	}
	manifestSHA := hash(manifest)
	want, e := projectCopyPlanFromSaved(ctx, saved, manifestSHA)
	if e != nil {
		return "", e
	}
	given, e := json.Marshal(p)
	if e != nil {
		return "", e
	}
	expected, e := json.Marshal(want)
	if e != nil || !bytes.Equal(given, expected) {
		return "", errors.New("The approved project-copy plan changed. Review a newly prepared plan")
	}
	wrapper := filepath.Dir(want.Destination)
	if filepath.Dir(wrapper) != want.ExportFolder || !within(want.Destination, want.ExportFolder) ||
		within(want.Destination, want.Source) || within(want.Source, want.Destination) {
		return "", errors.New("Project-copy destination escaped its external export folder")
	}
	receipt, e := json.MarshalIndent(projectCopyReceipt{projectCopyFormat, manifestSHA, want}, "", "  ")
	if e != nil {
		return "", e
	}
	receipt = append(receipt, '\n')
	if _, e = os.Lstat(wrapper); e == nil {
		if e = verifyProjectCopy(ctx, wrapper, want.Entries, receipt); e != nil {
			return "", fmt.Errorf("Existing project copy was not replaced: %w", e)
		}
		return want.Destination, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	stage, e := os.MkdirTemp(want.ExportFolder, ".project-copy-preparing-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(stage)
	tree := filepath.Join(stage, "files")
	if e = safeMkdir(tree); e != nil {
		return "", e
	}
	for _, entry := range want.Entries {
		if e = copyProjectArtifact(ctx, want.ExportFolder, tree, entry); e != nil {
			return "", e
		}
	}
	if e = verifiedWrite(filepath.Join(stage, "copy-manifest.json"), receipt); e != nil {
		return "", e
	}
	if e = verifyProjectCopy(ctx, stage, want.Entries, receipt); e != nil {
		return "", e
	}
	// Recheck the displayed export identity after copying and before committing.
	_, latest, e := projectCopyReadManifest(ctx, want.ExportFolder)
	if e != nil || hash(latest) != manifestSHA {
		return "", errors.New("The saved export changed during assembly. The prepared copy was not committed")
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	if _, e = safeExisting(want.ExportFolder, true); e != nil {
		return "", e
	}
	return publishProjectCopy(ctx, stage, wrapper, want, receipt)
}

// Exclusively reserve the final wrapper. Portable os.Rename can replace an
// existing empty directory on Unix, so never rename over the wrapper itself.
// Inside this newly created private directory, publish the complete staged
// tree, verify it, then remove the incomplete marker as the commit point.
// Interrupted reservations remain visibly incomplete and are never merged
// into or reused. Only the separate temporary stage is removed by the caller.
func publishProjectCopy(ctx context.Context, stage, wrapper string, p ProjectCopyPlan, receipt []byte) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if e := os.Mkdir(wrapper, 0700); e != nil {
		return "", fmt.Errorf("Project-copy destination was not reserved; no existing folder was replaced: %w", e)
	}
	incomplete := func(e error) error {
		return fmt.Errorf("Project copy remains incomplete at %s; its existing contents were preserved: %w", wrapper, e)
	}
	reserved, e := safeExisting(wrapper, true)
	if e != nil {
		return "", incomplete(e)
	}
	checkReservation := func() error {
		now, e := safeExisting(wrapper, true)
		if e != nil || !os.SameFile(reserved, now) {
			return errors.New("The newly reserved project-copy directory changed")
		}
		return nil
	}
	marker := filepath.Join(wrapper, projectCopyIncomplete)
	if e = verifiedWrite(marker, []byte(projectCopyIncompleteNotice)); e != nil {
		return "", incomplete(e)
	}
	markerInfo, e := safeExisting(marker, false)
	if e != nil {
		return "", incomplete(e)
	}
	if e = ctx.Err(); e != nil {
		return "", incomplete(e)
	}
	if e = checkReservation(); e != nil {
		return "", incomplete(e)
	}
	items, e := projectDirectoryEntries(ctx, wrapper, 1)
	if e != nil || len(items) != 1 || items[0].Name() != projectCopyIncomplete {
		return "", incomplete(errors.New("Unexpected data appeared in the newly reserved copy directory"))
	}
	if e = os.Rename(filepath.Join(stage, "files"), filepath.Join(wrapper, "files")); e != nil {
		return "", incomplete(e)
	}
	if e = checkReservation(); e != nil {
		return "", incomplete(e)
	}
	if e = verifiedWrite(filepath.Join(wrapper, "copy-manifest.json"), receipt); e != nil {
		return "", incomplete(e)
	}
	if e = verifyProjectCopyState(ctx, wrapper, p.Entries, receipt, true); e != nil {
		return "", incomplete(e)
	}
	if e = ctx.Err(); e != nil {
		return "", incomplete(e)
	}
	if e = checkReservation(); e != nil {
		return "", incomplete(e)
	}
	now, e := safeExisting(marker, false)
	if e != nil || !os.SameFile(markerInfo, now) {
		return "", incomplete(errors.New("The incomplete-copy marker changed"))
	}
	if e = os.Remove(marker); e != nil {
		return "", incomplete(e)
	}
	return p.Destination, nil
}

func copyProjectArtifact(ctx context.Context, export, tree string, entry ProjectCopyEntry) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := projectCopyRelative(entry.Relative); e != nil {
		return e
	}
	srcPath, e := salvageArtifactPath(export, entry.ArtifactPath)
	if e != nil {
		return e
	}
	dst, e := salvageArtifactPath(tree, entry.Relative)
	if e != nil {
		return e
	}
	st, e := safeExisting(srcPath, false)
	if e != nil || st.Size() != entry.Bytes {
		return errors.New("Saved artifact changed before project copy")
	}
	src, e := os.Open(srcPath)
	if e != nil {
		return e
	}
	defer src.Close()
	a, e := src.Stat()
	if e != nil || !os.SameFile(st, a) || !identityMatches(srcPath, a) || !st.ModTime().Equal(a.ModTime()) || a.Size() != entry.Bytes {
		return errors.New("Saved artifact changed before project copy")
	}
	if e = safeMkdir(filepath.Dir(dst)); e != nil {
		return e
	}
	w, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		w.Close()
		if !ok {
			os.Remove(dst)
		}
	}()
	n, e := io.CopyBuffer(w, io.LimitReader(&countedReader{ctx: ctx, r: src}, entry.Bytes+1), make([]byte, 256*1024))
	if e != nil {
		return e
	}
	if n != entry.Bytes || !unchanged(src, a) {
		return errors.New("Saved artifact changed while copying")
	}
	if e = w.Sync(); e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	h, size, e := digestSalvagePath(ctx, dst)
	if e != nil || h != entry.SHA256 || size != entry.Bytes {
		return errors.New("Assembled project file did not match the selected artifact")
	}
	ok = true
	return nil
}

func verifyProjectCopy(ctx context.Context, wrapper string, entries []ProjectCopyEntry, receipt []byte) error {
	return verifyProjectCopyState(ctx, wrapper, entries, receipt, false)
}

func verifyProjectCopyState(ctx context.Context, wrapper string, entries []ProjectCopyEntry, receipt []byte, incomplete bool) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if _, e := safeExisting(wrapper, true); e != nil {
		return e
	}
	st, e := safeExisting(filepath.Join(wrapper, "copy-manifest.json"), false)
	if e != nil || st.Size() != int64(len(receipt)) {
		return errors.New("Copy receipt is missing or changed")
	}
	h, n, e := digestSalvagePath(ctx, filepath.Join(wrapper, "copy-manifest.json"))
	if e != nil || h != hash(receipt) || n != int64(len(receipt)) {
		return errors.New("Copy receipt failed verification")
	}
	tree := filepath.Join(wrapper, "files")
	if _, e = safeExisting(tree, true); e != nil {
		return e
	}
	// Refuse a changed wrapper, including user-added files beside the tree.
	rootNames := map[string]bool{"copy-manifest.json": true, "files": true}
	if incomplete {
		rootNames[projectCopyIncomplete] = true
		marker := filepath.Join(wrapper, projectCopyIncomplete)
		st, e := safeExisting(marker, false)
		if e != nil || st.Size() != int64(len(projectCopyIncompleteNotice)) {
			return errors.New("Incomplete-copy marker changed")
		}
		h, n, e := digestSalvagePath(ctx, marker)
		if e != nil || n != int64(len(projectCopyIncompleteNotice)) || h != hash([]byte(projectCopyIncompleteNotice)) {
			return errors.New("Incomplete-copy marker failed verification")
		}
	}
	rootEntries, e := projectDirectoryEntries(ctx, wrapper, len(rootNames))
	if e != nil || len(rootEntries) != len(rootNames) {
		return errors.New("Existing project-copy wrapper contains unexpected items")
	}
	for _, de := range rootEntries {
		if !rootNames[de.Name()] {
			return errors.New("Existing project-copy wrapper contains unexpected items")
		}
	}
	expectedFiles := map[string]ProjectCopyEntry{}
	expectedDirs := map[string]bool{"": true}
	for _, entry := range entries {
		if e = projectCopyRelative(entry.Relative); e != nil {
			return e
		}
		expectedFiles[entry.Relative] = entry
		parts := strings.Split(entry.Relative, "/")
		for i := 1; i < len(parts); i++ {
			expectedDirs[strings.Join(parts[:i], "/")] = true
		}
	}
	seenFiles, seenDirs := 0, 0
	var visit func(string) error
	visit = func(rel string) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if !expectedDirs[rel] {
			return errors.New("Existing project copy has an unexpected directory")
		}
		seenDirs++
		dir := tree
		if rel != "" {
			var e error
			dir, e = salvageArtifactPath(tree, rel)
			if e != nil {
				return e
			}
		}
		if _, e := safeExisting(dir, true); e != nil {
			return e
		}
		f, e := os.Open(dir)
		if e != nil {
			return e
		}
		defer f.Close()
		for {
			if e := ctx.Err(); e != nil {
				return e
			}
			batch, readErr := f.ReadDir(256)
			for _, de := range batch {
				name := de.Name()
				if rel != "" {
					name = rel + "/" + name
				}
				p, e := salvageArtifactPath(tree, name)
				if e != nil {
					return e
				}
				info, e := de.Info()
				if e != nil || isLink(p, info) {
					return errors.New("Linked or unreadable path in existing project copy")
				}
				if info.IsDir() {
					if e = visit(name); e != nil {
						return e
					}
					continue
				}
				entry, found := expectedFiles[name]
				if !found || !info.Mode().IsRegular() || info.Size() != entry.Bytes {
					return fmt.Errorf("Unexpected or changed file in existing project copy: %s", name)
				}
				h, n, e := digestSalvagePath(ctx, p)
				if e != nil || h != entry.SHA256 || n != entry.Bytes {
					return fmt.Errorf("Project copy file changed: %s", name)
				}
				seenFiles++
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return readErr
			}
		}
		return nil
	}
	if e = visit(""); e != nil {
		return e
	}
	if seenFiles != len(expectedFiles) || seenDirs != len(expectedDirs) {
		return errors.New("Existing project copy is incomplete")
	}
	return nil
}
