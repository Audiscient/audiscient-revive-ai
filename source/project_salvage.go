package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Project recovery is deliberately an external export. No recovered pathname
// becomes a write target, and no Git checkout, reset, hook, filter or shell runs.
type projectSalvageLimits struct {
	Entries                            int
	FileBytes, InputBytes, OutputBytes int64
	Files, Directories, Artifacts      int
	Fragments                          int
	GitTreeBytes                       int64
}

var defaultProjectSalvageLimits = projectSalvageLimits{
	Entries:   100000,
	FileBytes: 16 * 1024 * 1024, InputBytes: 1024 * 1024 * 1024,
	OutputBytes: 512 * 1024 * 1024, Files: 10000, Directories: 20000,
	Artifacts: 10000, Fragments: 2000, GitTreeBytes: 16 * 1024 * 1024,
}

var errProjectBudget = errors.New("Project salvage reached its bounded export budget")

type projectCollector struct {
	entries                                                            int
	ctx                                                                context.Context
	stage                                                              string
	result                                                             SalvageResult
	limits                                                             projectSalvageLimits
	inputBytes, outputBytes                                            int64
	checked, directories                                               int
	intact, damaged, candidates, fragments, gitCopies, duplicateCopies int
	skipped, skippedFolders, skippedLinks, hiddenWarnings              int
	seen                                                               map[string]bool
	progress                                                           func(string, int, int)
}

func projectSalvage(ctx context.Context, projectRoot, out string, options ProjectSalvageOptions, progress func(string, int, int)) (SalvageResult, error) {
	return projectSalvageWithLimits(ctx, projectRoot, out, options, progress, defaultProjectSalvageLimits)
}

func projectSalvageWithLimits(ctx context.Context, projectRoot, out string, options ProjectSalvageOptions, progress func(string, int, int), limits projectSalvageLimits) (SalvageResult, error) {
	r := SalvageResult{Mode: "Project files", Source: projectRoot, Complete: true}
	if e := ctx.Err(); e != nil {
		return r, e
	}
	root, e := safeRoot(projectRoot)
	if e != nil {
		return r, e
	}
	if !utf8.ValidString(root) {
		return r, errors.New("The project folder name is not valid UTF-8 and cannot be recorded without changing its identity")
	}
	r.Source = root
	if strings.EqualFold(filepath.Base(root), ".codex") {
		return r, errors.New("Choose the project folder for Project Files mode; use File > Extract readable text for Codex session data")
	}
	if limits.FileBytes <= 0 || limits.InputBytes <= 0 || limits.OutputBytes <= 0 || limits.Files <= 0 || limits.Directories <= 0 || limits.Entries <= 0 || limits.Artifacts <= 0 || limits.Fragments <= 0 || limits.GitTreeBytes <= 0 {
		return r, errors.New("Invalid project recovery budget")
	}
	base, stage, e := newSalvageStage(out, root, "project-files")
	if e != nil {
		return r, e
	}
	defer os.RemoveAll(stage)
	c := &projectCollector{ctx: ctx, stage: stage, result: r, limits: limits, seen: map[string]bool{}, progress: progress}
	e = projectWalkBounded(ctx, root, limits.Entries, &c.entries, func(p string, de fs.DirEntry, walkErr error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if walkErr != nil {
			c.warn("Could not inspect " + p + ": " + walkErr.Error())
			return nil
		}
		if p != root && de.IsDir() && projectSkipDirectory(de.Name()) {
			c.skippedFolders++
			return fs.SkipDir
		}
		st, e := de.Info()
		if e != nil {
			c.warn("Could not inspect " + p + ": " + e.Error())
			return nil
		}
		if isLink(p, st) {
			c.skippedLinks++
			if de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if de.IsDir() {
			c.directories++
			if c.directories > limits.Directories {
				return errProjectBudget
			}
			return nil
		}
		if !st.Mode().IsRegular() {
			c.skipped++
			return nil
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if !projectSupportedPath(rel) {
			c.skipped++
			return nil
		}
		if e := c.checkInput(st.Size()); e != nil {
			if errors.Is(e, errProjectBudget) {
				return e
			}
			c.warn(rel + ": " + e.Error())
			return nil
		}
		c.report("Reading project file: " + rel)
		b, e := projectReadStable(ctx, p, limits.FileBytes)
		if e != nil {
			if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
				return e
			}
			if errors.Is(e, errBinary) {
				c.skipped++
				return nil
			}
			c.warn(rel + ": " + e.Error())
			return nil
		}
		c.inputBytes += int64(len(b))
		if projectContainsPrivateKey(b) {
			c.skipped++
			c.warn(rel + ": private-key material excluded from recovery export")
			return nil
		}
		return c.addText(rel, p, b, "Current project file; original left unchanged", false)
	})
	if errors.Is(e, errProjectBudget) {
		c.warn("The project scan reached a file, folder, input or output limit. This is a partial export; select a smaller project subfolder for another pass.")
	} else if e != nil {
		return c.result, e
	}
	if ctx.Err() != nil {
		return c.result, ctx.Err()
	}
	if options.IncludeGit && !errors.Is(e, errProjectBudget) {
		if e = c.collectGit(root, options); errors.Is(e, errProjectBudget) {
			c.warn("Git recovery reached an input or output limit. Already exported items are retained; fewer history commits or a smaller repository may help.")
		} else if e != nil {
			if ctx.Err() != nil {
				return c.result, ctx.Err()
			}
			c.warn("Git snapshots were not fully exported: " + e.Error())
		}
	}
	if ctx.Err() != nil {
		return c.result, ctx.Err()
	}
	c.result.Summary = []string{
		fmt.Sprintf("Inspected %d supported source/text or backup entries; %d available text snapshots and %d files with damaged or uncertain text.", c.checked, c.intact, c.damaged),
		fmt.Sprintf("Exported %d NUL-removal candidates and %d fragment reports. Candidates require review; no candidate was installed or executed.", c.candidates, c.fragments),
		fmt.Sprintf("Exported %d distinct Git file versions; skipped %d duplicate versions of the same relative file.", c.gitCopies, c.duplicateCopies),
		fmt.Sprintf("Excluded %d unsupported/binary/sensitive entries, %d dependency/cache/media folders and %d linked paths.", c.skipped, c.skippedFolders, c.skippedLinks),
		fmt.Sprintf("Limits: %d MiB per file; %d supported entries; %d folders; %d total directory entries; %d MiB total input and %d MiB exported content.", limits.FileBytes>>20, limits.Files, limits.Directories, limits.Entries, limits.InputBytes>>20, limits.OutputBytes>>20),
		"Exports are review copies, not verified working project code. Filenames are recorded as suggestions only. No project file or Git reference was changed.",
	}
	if options.IncludeGit {
		n := projectHistoryCount(options.HistoryCommits)
		c.result.Summary = append(c.result.Summary, fmt.Sprintf("Git scope: HEAD and up to %d recent reachable commits. Uncommitted deleted files, unreachable Git objects, other branches and disk undelete are outside this pass.", n))
	}
	if c.hiddenWarnings > 0 {
		c.result.Warnings = append(c.result.Warnings, fmt.Sprintf("%d further limitations were omitted from this report; choose a smaller folder to inspect them.", c.hiddenWarnings))
	}
	return finalizeSalvage(ctx, base, stage, c.result)
}

func (c *projectCollector) warn(s string) {
	c.result.Complete = false
	if len(c.result.Warnings) < 100 {
		c.result.Warnings = append(c.result.Warnings, s)
	} else {
		c.hiddenWarnings++
	}
}

func (c *projectCollector) report(s string) {
	if c.progress != nil {
		c.progress(s, c.checked, 0)
	}
}

func (c *projectCollector) checkInput(size int64) error {
	c.checked++
	if c.checked > c.limits.Files {
		return errProjectBudget
	}
	if size < 0 {
		return errors.New("file size is unavailable; it was not read")
	}
	if size > c.limits.FileBytes {
		return fmt.Errorf("file exceeds %d MiB per-file limit; it was not read", c.limits.FileBytes>>20)
	}
	if size > c.limits.InputBytes-c.inputBytes {
		return errProjectBudget
	}
	return nil
}

func (c *projectCollector) write(a SalvageArtifact, b []byte) error {
	if e := c.ctx.Err(); e != nil {
		return e
	}
	if len(c.result.Artifacts) >= c.limits.Artifacts || int64(len(b)) > c.limits.OutputBytes-c.outputBytes {
		return errProjectBudget
	}
	a, e := writeSalvageArtifact(c.ctx, c.stage, a, b)
	if e != nil {
		return e
	}
	c.outputBytes += a.Bytes
	c.result.Artifacts = append(c.result.Artifacts, a)
	return nil
}

// WalkDir sorts an entire directory before it can invoke a callback. For
// recovery, even unsupported filenames must count toward the traversal budget,
// so a giant directory cannot silently allocate an unbounded name list.
func projectWalkBounded(ctx context.Context, root string, maxEntries int, count *int, visit func(string, fs.DirEntry, error) error) error {
	st, e := safeExisting(root, true)
	if e != nil {
		return e
	}
	var walk func(string, fs.DirEntry) error
	walk = func(p string, de fs.DirEntry) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := visit(p, de, nil); e != nil {
			if e == fs.SkipDir {
				return nil
			}
			return e
		}
		if !de.IsDir() {
			return nil
		}
		entries, e := projectDirectoryEntries(ctx, p, maxEntries-*count)
		if e != nil {
			if errors.Is(e, errProjectBudget) || ctx.Err() != nil {
				return e
			}
			return visit(p, de, e)
		}
		*count += len(entries)
		for _, entry := range entries {
			if e := ctx.Err(); e != nil {
				return e
			}
			if e := walk(filepath.Join(p, entry.Name()), entry); e != nil {
				return e
			}
		}
		return nil
	}
	e = walk(root, fs.FileInfoToDirEntry(st))
	if e == fs.SkipAll {
		return nil
	}
	return e
}

func projectDirectoryEntries(ctx context.Context, p string, remaining int) ([]fs.DirEntry, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if remaining < 0 {
		return nil, errProjectBudget
	}
	st, e := safeExisting(p, true)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !os.SameFile(st, a) || !identityMatches(p, a) || !a.IsDir() {
		return nil, errors.New("Project directory changed before reading")
	}
	var entries []fs.DirEntry
	for {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		chunk := min(256, remaining-len(entries)+1)
		if chunk <= 0 {
			return nil, errProjectBudget
		}
		batch, readErr := f.ReadDir(chunk)
		if len(entries)+len(batch) > remaining {
			return nil, errProjectBudget
		}
		entries = append(entries, batch...)
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	after, e := f.Stat()
	final, fe := safeExisting(p, true)
	if e != nil || fe != nil || !os.SameFile(a, final) || !a.ModTime().Equal(after.ModTime()) || !a.ModTime().Equal(final.ModTime()) {
		return nil, errors.New("Project directory changed while listing; retry when it is idle")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func projectSkipDirectory(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, "codexrecovery-") || strings.HasPrefix(n, ".env") {
		return true
	}
	switch n {
	case ".git", ".hg", ".svn", ".bzr", ".codex", "node_modules", "vendor", ".venv", "venv", "__pycache__", ".cache", ".next", ".nuxt", ".gradle", ".m2", ".terraform", "dist", "build", "bin", "obj", "target", "coverage", ".svelte-kit", ".angular", "uploads", "attachments", "media", "images", "audio", "video", ".ssh", ".aws", ".azure", ".gcloud", ".secrets":
		return true
	}
	return false
}

func projectSecretName(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, ".env") || strings.HasPrefix(n, "id_rsa") || strings.HasPrefix(n, "id_ed25519") || strings.HasPrefix(n, "id_ecdsa") {
		return true
	}
	ext := path.Ext(n)
	configFile := false
	switch ext {
	case ".json", ".jsonl", ".toml", ".yaml", ".yml", ".ini", ".cfg", ".conf", ".config", ".txt", ".env", ".properties", ".xml":
		configFile = true
	}
	// Names such as auth.ts or src/auth/login.ts are ordinary source code.
	// Only obvious credential/config filenames get this name-based exclusion.
	if configFile {
		if strings.HasPrefix(n, "service-account") || strings.HasPrefix(n, "service_account") {
			return true
		}
		stem := strings.TrimSuffix(n, ext)
		switch stem {
		case "auth", "credential", "credentials", "secret", "secrets", "keyfile", "privatekey", "private-key", "private_key":
			return true
		}
	}
	switch n {
	case ".npmrc", ".pypirc", ".netrc", ".yarnrc", ".git-credentials", ".gitconfig", "credentials", "credentials.json":
		return true
	}
	switch path.Ext(n) {
	case ".pem", ".p12", ".pfx", ".key", ".keystore", ".jks":
		return true
	}
	return false
}

func projectBaseName(rel string) string {
	n := path.Base(rel)
	for i := 0; i < 4; i++ {
		if strings.HasSuffix(n, "~") {
			n = strings.TrimSuffix(n, "~")
			continue
		}
		switch strings.ToLower(path.Ext(n)) {
		case ".bak", ".old", ".orig", ".backup", ".tmp", ".save", ".swp", ".swo":
			n = strings.TrimSuffix(n, path.Ext(n))
			continue
		}
		break
	}
	return strings.TrimPrefix(n, ".")
}

func projectSupportedPath(rel string) bool {
	if rel == "" || !utf8.ValidString(rel) || strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, "\\:\x00") {
		return false
	}
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
		if projectSecretName(p) || projectSecretName(projectBaseName(p)) {
			return false
		}
		if i < len(parts)-1 && projectSkipDirectory(p) {
			return false
		}
	}
	n := strings.ToLower(projectBaseName(rel))
	switch n {
	case "makefile", "dockerfile", "readme", "license", "licence", "notice", "procfile", "justfile", "gitignore", "gitattributes", "dockerignore":
		return true
	}
	switch path.Ext(n) {
	case ".go", ".py", ".pyi", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".java", ".kt", ".kts", ".cs", ".fs", ".fsx", ".c", ".h", ".cpp", ".hpp", ".cc", ".rs", ".rb", ".php", ".swift", ".m", ".mm", ".dart", ".lua", ".sh", ".bash", ".zsh", ".fish", ".ps1", ".psm1", ".psd1", ".bat", ".cmd", ".html", ".htm", ".css", ".scss", ".sass", ".less", ".vue", ".svelte", ".sql", ".graphql", ".gql", ".proto", ".md", ".mdx", ".rst", ".txt", ".tex", ".json", ".jsonl", ".toml", ".yaml", ".yml", ".xml", ".ini", ".cfg", ".conf", ".csv", ".tsv", ".gradle", ".cmake", ".properties", ".sln", ".csproj", ".fsproj", ".vcxproj", ".vbproj", ".pbxproj", ".lock", ".patch", ".diff", ".r", ".rmd", ".pl", ".pm", ".ex", ".exs", ".erl", ".hrl", ".clj", ".cljs", ".cljc", ".edn", ".scala", ".sc", ".groovy", ".ipynb":
		return true
	}
	return false
}

func projectContainsPrivateKey(b []byte) bool {
	return bytes.Contains(b, []byte("-----BEGIN PRIVATE KEY-----")) || bytes.Contains(b, []byte("-----BEGIN RSA PRIVATE KEY-----")) || bytes.Contains(b, []byte("-----BEGIN OPENSSH PRIVATE KEY-----")) || bytes.Contains(b, []byte("-----BEGIN EC PRIVATE KEY-----")) || bytes.Contains(b, []byte("-----BEGIN DSA PRIVATE KEY-----"))
}

func projectBinaryHeader(b []byte) bool {
	return mediaHeader(b) || bytes.HasPrefix(b, []byte{0x7f, 'E', 'L', 'F'}) || bytes.HasPrefix(b, []byte{0x1f, 0x8b}) || bytes.HasPrefix(b, []byte("BZh")) || zstdMagic(b) || bytes.HasPrefix(b, []byte{0xfd, '7', 'z', 'X', 'Z', 0}) || bytes.HasPrefix(b, []byte("Rar!")) || bytes.HasPrefix(b, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c})
}

// Read once into bounded memory, then independently hash the same stable file.
// This does not follow linked paths or change source content.
func projectReadStable(ctx context.Context, p string, max int64) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	st, e := safeExisting(p, false)
	if e != nil {
		return nil, e
	}
	if st.Size() > max {
		return nil, errors.New("Project file exceeds bounded read limit")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !os.SameFile(a, st) || !identityMatches(p, a) || a.Size() != st.Size() || !a.ModTime().Equal(st.ModTime()) {
		return nil, errors.New("Project source changed before reading")
	}
	prefix, e := prefixOf(f)
	if e != nil {
		return nil, e
	}
	if projectBinaryHeader(prefix) {
		return nil, errBinary
	}
	b, e := io.ReadAll(io.LimitReader(&countedReader{ctx: ctx, r: f}, min(max, a.Size())+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > max || int64(len(b)) != a.Size() || !unchanged(f, a) {
		return nil, errors.New("Project source changed during reading")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(&countedReader{ctx: ctx, r: f}, a.Size()+1))
	if e != nil {
		return nil, e
	}
	if n != int64(len(b)) || hex.EncodeToString(h.Sum(nil)) != hash(b) || !unchanged(f, a) {
		return nil, errors.New("Project source changed between verification reads")
	}
	return b, nil
}

func projectArtifactName(kind, rel, sha, ext string) string {
	// The display path remains metadata. Output basenames never copy it.
	return kind + "/file-" + hash([]byte(rel))[:16] + "-" + sha[:20] + ext
}

func projectHasBadText(b []byte) bool {
	if !utf8.Valid(b) {
		return true
	}
	for _, r := range string(b) {
		if r == 0 || unicode.IsControl(r) && !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// A truncated wide-character source may have an odd number of bytes and no
// BOM. decode cannot decode it, but its regular encoding zeros must still not
// be treated as removable damage. The same applies to obvious BOM-less UTF-32.
func projectUncertainWideEncoding(b []byte) bool {
	if len(b) >= 8 {
		pairs := len(b) / 2
		even, odd := 0, 0
		for i := 0; i < pairs*2; i++ {
			if b[i] == 0 {
				if i%2 == 0 {
					even++
				} else {
					odd++
				}
			}
		}
		if odd*5 >= pairs*3 && even*10 <= pairs || even*5 >= pairs*3 && odd*10 <= pairs {
			return true
		}
	}
	if len(b) >= 16 {
		groups := len(b) / 4
		var zero [4]int
		for i := 0; i < groups*4; i++ {
			if b[i] == 0 {
				zero[i%4]++
			}
		}
		little := zero[0]*10 <= groups && zero[1]*5 >= groups*3 && zero[2]*5 >= groups*3 && zero[3]*5 >= groups*3
		big := zero[3]*10 <= groups && zero[0]*5 >= groups*3 && zero[1]*5 >= groups*3 && zero[2]*5 >= groups*3
		if little || big {
			return true
		}
	}
	return false
}

func (c *projectCollector) addText(rel, source string, raw []byte, note string, fromGit bool) error {
	if e := c.ctx.Err(); e != nil {
		return e
	}
	sha := hash(raw)
	key := rel + "\x00" + sha
	if c.seen[key] {
		c.duplicateCopies++
		return nil
	}
	if projectBinaryHeader(raw) {
		c.skipped++
		return nil
	}
	if projectContainsPrivateKey(raw) {
		c.skipped++
		c.warn(rel + ": private-key material excluded")
		return nil
	}
	c.seen[key] = true
	decoded, enc, decodeErr := decode(raw)
	if decodeErr == nil && projectContainsPrivateKey(decoded) {
		c.skipped++
		c.warn(rel + ": decoded private-key material excluded")
		return nil
	}
	a := SalvageArtifact{Source: source, SourceSHA256: sha, OriginalPath: rel, Note: note}
	before := len(c.result.Artifacts)
	defer func() {
		if fromGit && len(c.result.Artifacts) > before {
			c.gitCopies++
		}
	}()
	if enc == "UTF-8" && decodeErr == nil && !projectHasBadText(decoded) {
		a.Kind = "Available project text"
		a.Confidence = "Exact available snapshot"
		if fromGit {
			a.Kind = "Git file version"
			a.Confidence = "Exact historical Git blob"
		}
		if projectBaseName(rel) != path.Base(rel) {
			a.Note += ". Backup or editor-copy name; the version and intended destination require review."
		}
		a.Path = projectArtifactName("text", rel, sha, ".txt")
		if e := c.write(a, raw); e != nil {
			return e
		}
		c.intact++
		return nil
	}
	// An exact bounded original accompanies every decoding or repair attempt.
	original := a
	original.Kind = "Project original"
	original.Confidence = "Exact source bytes"
	original.Path = projectArtifactName("originals", rel, sha, ".bin")
	original.Note += ". Raw bytes preserved for comparison; .bin is a review extension, not the suggested original filename."
	if e := c.write(original, raw); e != nil {
		return e
	}
	if decodeErr == nil && !projectHasBadText(decoded) {
		a.Kind = "Decoded project text"
		a.Confidence = "Decoded text"
		a.Note += ". Decoded from " + enc + " into UTF-8. Normal encoding zeros were not treated as damage."
		if strings.HasPrefix(enc, "Possible ") {
			a.Confidence = "Encoding candidate"
			a.Note += " Encoding was inferred; compare the preserved original before using this candidate."
			c.damaged++
		}
		a.Path = projectArtifactName("decoded", rel, sha, ".txt")
		if e := c.write(a, decoded); e != nil {
			return e
		}
		if !strings.HasPrefix(enc, "Possible ") {
			c.intact++
		}
		return nil
	}
	c.damaged++
	if decodeErr != nil {
		c.warn(rel + ": " + enc + " could not be decoded (" + decodeErr.Error() + "). Exact raw bytes were preserved; no zero-removal attempt was made.")
		return nil
	}
	if enc != "UTF-8" && enc != "UTF-8 BOM" {
		c.warn(rel + ": " + enc + " contains uncertain text. Original preserved; encoding-related zero bytes were not stripped.")
		return nil
	}
	if projectUncertainWideEncoding(decoded) {
		c.warn(rel + ": regular zero-byte positions suggest an uncertain or truncated UTF-16/UTF-32 encoding. Exact original preserved; no NUL-removal candidate or UTF-8 fragment interpretation was made.")
		return nil
	}
	byteBase := int64(0)
	if enc == "UTF-8 BOM" {
		byteBase = 3
	}
	fragmentText, count, clipped, e := projectFragments(c.ctx, decoded, byteBase, c.limits.Fragments)
	if e != nil {
		return e
	}
	if count > 0 {
		f := a
		f.Kind = "Project fragments"
		f.Confidence = "Surviving text fragments"
		f.Path = projectArtifactName("fragments", rel, sha, ".txt")
		f.Note += ". Each span is copied from the original UTF-8 byte range shown inside the report. Gaps are explicit; spans were not joined into a replacement file."
		if e = c.write(f, fragmentText); e != nil {
			return e
		}
		c.fragments++
	}
	if clipped {
		c.warn(rel + ": fragment count exceeded the per-file limit; raw original remains preserved")
	}
	if bytes.IndexByte(decoded, 0) >= 0 && utf8.Valid(decoded) {
		candidate := bytes.ReplaceAll(decoded, []byte{0}, nil)
		if len(bytes.TrimSpace(candidate)) > 0 {
			n := a
			n.Kind = "Project NUL candidate"
			n.Confidence = "Unverified reconstruction"
			n.Path = projectArtifactName("candidates", rel, sha, ".txt")
			n.Note += fmt.Sprintf(". Removed %d raw NUL bytes from a separate copy. Deleting zeros can join unrelated tokens or conceal missing content. This is not a validated project file and is never installed automatically.", bytes.Count(decoded, []byte{0}))
			if e = c.write(n, candidate); e != nil {
				return e
			}
			c.candidates++
		}
	}
	if count == 0 {
		c.warn(rel + ": no readable text survived this pass; an earlier file version is needed. Original bytes are preserved.")
	}
	return nil
}

// Fragments use original UTF-8 byte offsets, not line numbers after deletion.
// The markers deliberately prevent separated spans becoming apparent code.
func projectFragments(ctx context.Context, b []byte, base int64, max int) ([]byte, int, bool, error) {
	var out bytes.Buffer
	out.WriteString("SURVIVING TEXT FRAGMENTS — NOT A COMPLETE PROJECT FILE\nOffsets below are zero-based byte positions in the preserved source. End offsets are exclusive. Missing ranges have not been reconstructed.\n")
	start := -1
	count := 0
	previous := 0
	flush := func(end int) bool {
		if start < 0 {
			return true
		}
		span := b[start:end]
		if len(bytes.TrimSpace(span)) == 0 {
			start = -1
			return true
		}
		if count >= max {
			return false
		}
		if start > previous {
			fmt.Fprintf(&out, "\n[UNRECOVERED RANGE %d..%d; inspect original bytes]\n", base+int64(previous), base+int64(start))
		}
		fmt.Fprintf(&out, "\n[SPAN %d | original bytes %d..%d]\n", count+1, base+int64(start), base+int64(end))
		out.Write(span)
		out.WriteString("\n[END SPAN]\n")
		previous = end
		count++
		start = -1
		return true
	}
	nextCheck := 0
	for i := 0; i < len(b); {
		if i >= nextCheck {
			if e := ctx.Err(); e != nil {
				return nil, count, false, e
			}
			nextCheck = i + 4096
		}
		r, n := utf8.DecodeRune(b[i:])
		bad := r == 0 || r == utf8.RuneError && n == 1 || unicode.IsControl(r) && !unicode.IsSpace(r)
		if bad {
			if !flush(i) {
				return out.Bytes(), count, true, nil
			}
		} else if start < 0 {
			start = i
		}
		i += n
	}
	if !flush(len(b)) {
		return out.Bytes(), count, true, nil
	}
	if previous < len(b) {
		fmt.Fprintf(&out, "\n[UNRECOVERED RANGE %d..%d; inspect original bytes]\n", base+int64(previous), base+int64(len(b)))
	}
	return out.Bytes(), count, false, nil
}

func projectHistoryCount(n int) int {
	if n <= 0 {
		return 10
	}
	if n > 20 {
		return 20
	}
	return n
}
