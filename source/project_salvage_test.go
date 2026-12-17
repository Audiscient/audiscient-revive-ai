package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
)

func projectFixture(t *testing.T) (string, string) {
	t.Helper()
	top := t.TempDir()
	root, out := filepath.Join(top, "project"), filepath.Join(top, "output")
	for _, p := range []string{root, out} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	return root, out
}

func projectPut(t *testing.T, root, rel string, b []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
}

func projectArtifactBytes(t *testing.T, r SalvageResult, a SalvageArtifact) []byte {
	t.Helper()
	p, e := salvageArtifactPath(r.Folder, a.Path)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if hash(b) != a.SHA256 || int64(len(b)) != a.Bytes {
		t.Fatal("Artifact hash or length mismatch")
	}
	return b
}

func projectFindArtifacts(r SalvageResult, original, kind string) []SalvageArtifact {
	var a []SalvageArtifact
	for _, v := range r.Artifacts {
		if v.OriginalPath == original && (kind == "" || v.Kind == kind) {
			a = append(a, v)
		}
	}
	return a
}

func TestProjectSalvageOriginalFragmentsAndCandidates(t *testing.T) {
	root, out := projectFixture(t)
	good := []byte("export const available = 1;\n")
	damaged := []byte("const value = \"hel\x00lo\";\n")
	zero := append(bytes.Repeat([]byte{0}, 396), '\n')
	projectPut(t, root, "good.ts", good)
	projectPut(t, root, "damaged.js", damaged)
	projectPut(t, root, "zero.py", zero)
	projectPut(t, root, "older.js.bak", []byte("const previous = 7;\n"))
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(projectFindArtifacts(r, "good.ts", "Available project text")) != 1 {
		t.Fatal("Current text snapshot missing")
	}
	candidate := projectFindArtifacts(r, "damaged.js", "Project NUL candidate")
	if len(candidate) != 1 {
		t.Fatal("Expected one separate untrusted NUL candidate")
	}
	if candidate[0].Confidence != "Unverified reconstruction" {
		t.Fatal("Candidate trust elevated")
	}
	if got := projectArtifactBytes(t, r, candidate[0]); !bytes.Equal(got, []byte("const value = \"hello\";\n")) {
		t.Fatalf("Wrong candidate: %q", got)
	}
	original := projectFindArtifacts(r, "damaged.js", "Project original")
	if len(original) != 1 || !bytes.Equal(projectArtifactBytes(t, r, original[0]), damaged) {
		t.Fatal("Raw damaged original not preserved")
	}
	fragments := projectFindArtifacts(r, "damaged.js", "Project fragments")
	if len(fragments) != 1 {
		t.Fatal("Readable fragment report missing")
	}
	f := projectArtifactBytes(t, r, fragments[0])
	if !bytes.Contains(f, []byte("UNRECOVERED RANGE")) || !bytes.Contains(f, []byte("[SPAN 2")) || bytes.Contains(f, []byte("\"hello\"")) {
		t.Fatal("Fragments were joined or provenance lost")
	}
	zeroArts := projectFindArtifacts(r, "zero.py", "")
	if len(zeroArts) != 1 || zeroArts[0].Kind != "Project original" {
		t.Fatal("Zero-only source invented recovery")
	}
	if len(projectFindArtifacts(r, "older.js.bak", "Available project text")) != 1 {
		t.Fatal("Associated backup suffix not recognized")
	}
	for rel, want := range map[string][]byte{"good.ts": good, "damaged.js": damaged, "zero.py": zero} {
		got, e := os.ReadFile(filepath.Join(root, rel))
		if e != nil || !bytes.Equal(got, want) {
			t.Fatalf("Source changed: %s", rel)
		}
	}
}

func projectUTF16(s string, bom bool) []byte {
	var b []byte
	if bom {
		b = []byte{0xff, 0xfe}
	}
	for _, r := range utf16.Encode([]rune(s)) {
		var p [2]byte
		binary.LittleEndian.PutUint16(p[:], r)
		b = append(b, p[:]...)
	}
	return b
}

func TestProjectSalvageEncodingFalsePositives(t *testing.T) {
	root, out := projectFixture(t)
	tamil := "const வாழ்த்து = \"வணக்கம் 🌿\";\r\n"
	encoded := projectUTF16(tamil, true)
	plain := []byte("{\"text\":\"\\u0000\u2028\u2029\u0085\"}\n")
	projectPut(t, root, "unicode.json", plain)
	projectPut(t, root, "tamil.js", encoded)
	projectPut(t, root, "no-bom.js", projectUTF16("const hello = \"world\";\n", false))
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(projectFindArtifacts(r, "unicode.json", "Available project text")) != 1 {
		t.Fatal("Legal escapes or Unicode incorrectly treated as damage")
	}
	a := projectFindArtifacts(r, "tamil.js", "Decoded project text")
	if len(a) != 1 || string(projectArtifactBytes(t, r, a[0])) != tamil {
		t.Fatal("BOM UTF-16 text lost")
	}
	a = projectFindArtifacts(r, "tamil.js", "Project original")
	if len(a) != 1 || !bytes.Equal(projectArtifactBytes(t, r, a[0]), encoded) {
		t.Fatal("UTF-16 original missing")
	}
	for _, a := range r.Artifacts {
		if a.Kind == "Project NUL candidate" {
			t.Fatal("Encoding zeros were stripped")
		}
	}
	a = projectFindArtifacts(r, "no-bom.js", "Decoded project text")
	if len(a) != 1 || a[0].Confidence != "Encoding candidate" {
		t.Fatal("Inferred encoding not clearly labelled")
	}
}

func TestProjectSalvageTruncatedAndBOMlessWideEncoding(t *testing.T) {
	root, out := projectFixture(t)
	wide := projectUTF16("const answer = 42;\n", false)
	projectPut(t, root, "truncated.js", wide[:len(wide)-1])
	var utf32 []byte
	for _, r := range "const answer = 42;\n" {
		var p [4]byte
		binary.LittleEndian.PutUint32(p[:], uint32(r))
		utf32 = append(utf32, p[:]...)
	}
	projectPut(t, root, "wide32.js", utf32)
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, rel := range []string{"truncated.js", "wide32.js"} {
		a := projectFindArtifacts(r, rel, "")
		if len(a) != 1 || a[0].Kind != "Project original" {
			t.Fatalf("Encoding bytes stripped or misinterpreted for %s: %+v", rel, a)
		}
	}
	if r.Complete || len(r.Warnings) < 2 {
		t.Fatal("Uncertain wide encodings were not disclosed")
	}
}

func TestProjectSalvageExclusionsAndSafeNames(t *testing.T) {
	root, out := projectFixture(t)
	for _, rel := range []string{".env", "auth.json", "credentials.json.bak", "secrets.txt", "node_modules/package/code.js", "media/code.js", ".git/pretend.txt"} {
		projectPut(t, root, rel, []byte("DO NOT EXPORT THIS FIXTURE"))
	}
	projectPut(t, root, "mislabeled.py", []byte("%PDF-1.7\nDO NOT EXPORT"))
	projectPut(t, root, "embedded-key.txt", []byte("-----BEGIN PRIVATE KEY-----\nnot-real\n"))
	projectPut(t, root, "unicode-key.txt", projectUTF16("-----BEGIN PRIVATE KEY-----\nnot-real\n", true))
	projectPut(t, root, "good.py", []byte("print('available')\n"))
	linked := filepath.Join(root, "link.py")
	if e := os.Symlink(filepath.Join(root, "good.py"), linked); e != nil {
		t.Log("Symlink unavailable on this test host:", e)
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Artifacts) != 1 || r.Artifacts[0].OriginalPath != "good.py" {
		t.Fatalf("Unexpected excluded files exported: %+v", r.Artifacts)
	}
	for _, rel := range []string{"../../escape.py", "/absolute.py", "C:/outside.py", "folder\\file.py", ".env.example", "src/auth.json", "src/.secrets/data.py", "x.py\x00.txt"} {
		if projectSupportedPath(rel) {
			t.Errorf("Unsafe/sensitive path accepted: %q", rel)
		}
	}
}

func TestProjectSalvageSourceNamesAreNotSecrets(t *testing.T) {
	root, out := projectFixture(t)
	for _, rel := range []string{"auth.ts", "src/auth/login.ts", "src/secrets/index.ts", "secret.go"} {
		projectPut(t, root, rel, []byte("ordinary authentication or secret-handling source code\n"))
	}
	for _, rel := range []string{"auth.json", ".env.bak", "credentials.toml", "src/auth/auth.json"} {
		projectPut(t, root, rel, []byte("excluded credential configuration fixture\n"))
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Artifacts) != 4 {
		t.Fatalf("Source filenames were falsely excluded or credential files included: %+v", r.Artifacts)
	}
	for _, rel := range []string{"auth.ts", "src/auth/login.ts", "src/secrets/index.ts", "secret.go"} {
		if len(projectFindArtifacts(r, rel, "Available project text")) != 1 {
			t.Fatalf("Ordinary source was excluded: %s", rel)
		}
	}
}

func TestProjectSalvageRejectsUnrepresentableFilenames(t *testing.T) {
	for _, rel := range []string{"invalid-\xff.py", "invalid-\xfe.py", "src/\xc0\xaf.py"} {
		if projectSupportedPath(rel) {
			t.Fatalf("Invalid UTF-8 filename accepted: %q", rel)
		}
	}
	if !projectSupportedPath("src/résumé.py") {
		t.Fatal("Valid Unicode source name was rejected")
	}
	root, out := projectFixture(t)
	projectPut(t, root, "valid.py", []byte("print('valid name')\n"))
	if runtime.GOOS != "windows" {
		projectPut(t, root, "invalid-\xff.py", []byte("first distinct invalid name"))
		projectPut(t, root, "invalid-\xfe.py", []byte("second distinct invalid name"))
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Artifacts) != 1 || r.Artifacts[0].OriginalPath != "valid.py" {
		t.Fatal("Filename bytes were silently normalized into manifest paths")
	}
	if runtime.GOOS != "windows" {
		invalidRoot := filepath.Join(filepath.Dir(root), "project-\xff")
		if e := os.Mkdir(invalidRoot, 0700); e != nil {
			t.Fatal(e)
		}
		if _, e = projectSalvage(context.Background(), invalidRoot, out, ProjectSalvageOptions{}, nil); e == nil {
			t.Fatal("Invalid-UTF-8 root identity was accepted")
		}
	}
}

func TestProjectSalvageHTMLIsDataAndRepeatReusesExport(t *testing.T) {
	root, out := projectFixture(t)
	payload := []byte("</pre><script>alert('source')</script>\n")
	projectPut(t, root, "page.html", payload)
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Artifacts) != 1 || !strings.HasSuffix(r.Artifacts[0].Path, ".txt") {
		t.Fatal("Project HTML not exported as text review")
	}
	html, e := os.ReadFile(r.ReportPath)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(html, payload) || !bytes.Contains(html, []byte("&lt;script&gt;")) {
		t.Fatal("Untrusted project content was not escaped")
	}
	again, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Folder != again.Folder {
		t.Fatal("Identical project export proliferated folders")
	}
	b, e := os.ReadFile(filepath.Join(root, "page.html"))
	if e != nil || !bytes.Equal(b, payload) {
		t.Fatal("Original project content changed")
	}
}

func TestProjectSalvageLimitsAndCancellation(t *testing.T) {
	root, out := projectFixture(t)
	projectPut(t, root, "a.py", []byte("print('a')\n"))
	projectPut(t, root, "b.py", []byte("print('b')\n"))
	limits := defaultProjectSalvageLimits
	limits.Files = 1
	r, e := projectSalvageWithLimits(context.Background(), root, out, ProjectSalvageOptions{}, nil, limits)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(r.Warnings) == 0 || len(r.Artifacts) != 1 {
		t.Fatal("Truncated project traversal did not report partial output")
	}
	ctx, cancel := context.WithCancel(context.Background())
	progress := func(_ string, _, _ int) { cancel() }
	_, e = projectSalvage(ctx, root, out, ProjectSalvageOptions{}, progress)
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("Cancellation ignored: %v", e)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if _, e = projectSalvage(ctx2, root, out, ProjectSalvageOptions{}, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("Pre-cancelled operation was not rejected")
	}
	if _, e = projectSalvage(context.Background(), root, root, ProjectSalvageOptions{}, nil); e == nil {
		t.Fatal("Output inside source was allowed")
	}
}

func TestProjectSalvageFileAndFragmentCaps(t *testing.T) {
	root, out := projectFixture(t)
	projectPut(t, root, "a.py", []byte("print('small')\n"))
	projectPut(t, root, "large.py", bytes.Repeat([]byte("a"), 100))
	limits := defaultProjectSalvageLimits
	limits.FileBytes = 32
	r, e := projectSalvageWithLimits(context.Background(), root, out, ProjectSalvageOptions{}, nil, limits)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(projectFindArtifacts(r, "large.py", "")) != 0 {
		t.Fatal("Per-file budget not enforced")
	}
	b, n, clipped, e := projectFragments(context.Background(), []byte("first\x00second\x00third"), 3, 2)
	if e != nil || n != 2 || !clipped || !bytes.Contains(b, []byte("original bytes 3..8")) || bytes.Contains(b, []byte("third")) {
		t.Fatalf("Fragment cap/offset error: %s %d %v %v", b, n, clipped, e)
	}
}

func TestProjectSalvageUnsupportedEntriesAreBounded(t *testing.T) {
	root, out := projectFixture(t)
	for i := 0; i < 8; i++ {
		projectPut(t, root, fmt.Sprintf("unsupported-%d.dat", i), []byte("not read"))
	}
	projectPut(t, root, "source.py", []byte("print('available')\n"))
	limits := defaultProjectSalvageLimits
	limits.Entries = 5
	r, e := projectSalvageWithLimits(context.Background(), root, out, ProjectSalvageOptions{}, nil, limits)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(r.Warnings) == 0 || len(r.Artifacts) != 0 {
		t.Fatal("Unsupported entries escaped the traversal budget")
	}
}

func TestProjectSalvageInvalidUTF8RetainsSeparateSpans(t *testing.T) {
	root, out := projectFixture(t)
	raw := []byte("before தமிழில்\xffafter 日本語\n")
	projectPut(t, root, "partial.txt", raw)
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	a := projectFindArtifacts(r, "partial.txt", "Project fragments")
	if len(a) != 1 {
		t.Fatal("Invalid UTF-8 obscured all surviving text")
	}
	b := projectArtifactBytes(t, r, a[0])
	if !bytes.Contains(b, []byte("before தமிழில்")) || !bytes.Contains(b, []byte("after 日本語")) || !bytes.Contains(b, []byte("UNRECOVERED RANGE")) {
		t.Fatal("Fragments/provenance were not retained")
	}
	if len(projectFindArtifacts(r, "partial.txt", "Project NUL candidate")) != 0 {
		t.Fatal("Invalid UTF-8 was silently normalized into a candidate")
	}
}

func projectTestGit(t *testing.T, root string, args ...string) []byte {
	t.Helper()
	return projectTestGitInput(t, root, nil, args...)
}

func projectTestGitInput(t *testing.T, root string, input []byte, args ...string) []byte {
	t.Helper()
	// Windows Git creates read-only objects. Only change attributes on this
	// test's own disposable repository, after all verification has finished.
	if runtime.GOOS == "windows" && len(args) > 0 && args[0] == "init" {
		t.Cleanup(func() {
			objects := filepath.Join(root, ".git", "objects")
			if _, err := safeExisting(objects, true); err != nil {
				return
			}
			_ = filepath.WalkDir(objects, func(p string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				if isLink(p, info) {
					if info.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if info.Mode().IsRegular() && info.Mode().Perm()&0200 == 0 {
					return os.Chmod(p, 0600)
				}
				return nil
			})
		})
	}
	exe, e := exec.LookPath("git")
	if e != nil {
		t.Skip("Git not installed for isolated repository test")
	}
	cmd := exec.Command(exe, append([]string{"-C", root, "-c", "user.name=Recovery Test", "-c", "user.email=recovery@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "core.longpaths=true", "-c", "log.showSignature=false"}, args...)...)
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(strings.ToUpper(k), "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = bytes.NewReader(input)
	b, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("Synthetic Git %v: %v: %s", args, e, b)
	}
	return b
}

func TestProjectSalvageGitMissingFilesHistoryAndDedup(t *testing.T) {
	root, out := projectFixture(t)
	projectTestGit(t, root, "init", "--quiet")
	projectPut(t, root, "main.py", []byte("print('first version')\n"))
	projectPut(t, root, "removed.py", []byte("print('only in older commit')\n"))
	projectPut(t, root, "stable.py", []byte("print('unchanged')\n"))
	projectPut(t, root, ".env", []byte("FAKE_TEST_SECRET=excluded\n"))
	projectPut(t, root, "auth.json", []byte("{\"fake_test_key\":\"excluded\"}"))
	projectPut(t, root, "node_modules/demo/index.js", []byte("excluded dependency"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "First synthetic version")
	projectPut(t, root, "main.py", []byte("print('latest committed version')\n"))
	if e := os.Remove(filepath.Join(root, "removed.py")); e != nil {
		t.Fatal(e)
	}
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Second synthetic version")
	if e := os.Remove(filepath.Join(root, "main.py")); e != nil {
		t.Fatal(e)
	}
	indexBefore, e := os.ReadFile(filepath.Join(root, ".git", "index"))
	if e != nil {
		t.Fatal(e)
	}
	headBefore := projectTestGit(t, root, "rev-parse", "HEAD")
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true, HistoryCommits: 10}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !r.Complete {
		t.Fatalf("Unexpected Git warning: %v", r.Warnings)
	}
	main := projectFindArtifacts(r, "main.py", "Git file version")
	if len(main) != 2 {
		t.Fatalf("Expected both committed versions of missing file, got %d: %+v", len(main), r.Artifacts)
	}
	contents := map[string]bool{}
	for _, a := range main {
		contents[string(projectArtifactBytes(t, r, a))] = true
		if !strings.Contains(a.Note, "missing from the current project") || a.Confidence != "Exact historical Git blob" {
			t.Fatal("Git provenance/confidence lost")
		}
	}
	if !contents["print('first version')\n"] || !contents["print('latest committed version')\n"] {
		t.Fatal("Git versions not preserved exactly")
	}
	if len(projectFindArtifacts(r, "removed.py", "Git file version")) != 1 {
		t.Fatal("File deleted in latest commit was not recovered from history")
	}
	if len(projectFindArtifacts(r, "stable.py", "")) != 1 {
		t.Fatal("Identical working/Git versions were duplicated")
	}
	for _, a := range r.Artifacts {
		if a.OriginalPath == ".env" || a.OriginalPath == "auth.json" || strings.HasPrefix(a.OriginalPath, "node_modules/") {
			t.Fatal("Excluded Git blob was exported")
		}
	}
	if _, e = os.Lstat(filepath.Join(root, "main.py")); !os.IsNotExist(e) {
		t.Fatal("Deleted source path was written")
	}
	if _, e = os.Lstat(filepath.Join(root, "removed.py")); !os.IsNotExist(e) {
		t.Fatal("Historical source path was written")
	}
	indexAfter, e := os.ReadFile(filepath.Join(root, ".git", "index"))
	if e != nil || !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("Git index changed")
	}
	if !bytes.Equal(headBefore, projectTestGit(t, root, "rev-parse", "HEAD")) {
		t.Fatal("Git reference changed")
	}
	again, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true, HistoryCommits: 10}, nil)
	if e != nil || again.Folder != r.Folder {
		t.Fatalf("Repeated Git recovery did not reuse export: %v", e)
	}
}

func TestProjectSalvageGitDoesNotRunProjectPrograms(t *testing.T) {
	root, out := projectFixture(t)
	projectTestGit(t, root, "init", "--quiet")
	projectPut(t, root, "main.py", []byte("print('raw source')\n"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Synthetic raw source")
	marker := filepath.Join(root, "PROGRAM_EXECUTED")
	program := filepath.Join(root, "untrusted-helper.sh")
	if runtime.GOOS != "windows" {
		programText := "#!/bin/sh\nprintf 'should never run' > '" + strings.ReplaceAll(marker, "'", "'\\''") + "'\n"
		if e := os.WriteFile(program, []byte(programText), 0700); e != nil {
			t.Fatal(e)
		}
		projectTestGit(t, root, "config", "core.fsmonitor", program)
		projectTestGit(t, root, "config", "filter.untrusted.smudge", program)
		projectTestGit(t, root, "config", "diff.untrusted.textconv", program)
		projectPut(t, root, ".gitattributes", []byte("*.py filter=untrusted diff=untrusted\n"))
	}
	if e := os.Remove(filepath.Join(root, "main.py")); e != nil {
		t.Fatal(e)
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true, HistoryCommits: 1}, nil)
	if e != nil || !r.Complete {
		t.Fatalf("Git raw snapshot failed: %v %v", e, r.Warnings)
	}
	if len(projectFindArtifacts(r, "main.py", "Git file version")) != 1 {
		t.Fatal("Raw Git file export missing")
	}
	if _, e = os.Lstat(marker); !os.IsNotExist(e) {
		t.Fatal("Git recovery executed a project program")
	}
}

const verifierFixture = "synthetic-git-verifier.test.exe"

// This branch exists only in the test binary. A child called by Git
// creates one exclusive marker beside the temporary test copy and exits.
func TestMain(m *testing.M) {
	if exe, err := os.Executable(); err == nil && filepath.Base(exe) == verifierFixture {
		marker, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "VERIFIER_EXECUTED"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			_, _ = marker.WriteString("should never run")
			_ = marker.Close()
		}
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestProjectSalvageGitSignatureVerifierDisabled(t *testing.T) {
	root, out := projectFixture(t)
	projectTestGit(t, root, "init", "--quiet")
	projectPut(t, root, "main.py", []byte("print('source in signed commit')\n"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Synthetic raw source")
	tree := strings.TrimSpace(string(projectTestGit(t, root, "rev-parse", "HEAD^{tree}")))
	body := fmt.Sprintf("tree %s\nauthor Recovery Test <recovery@example.invalid> 1700000000 +0000\ncommitter Recovery Test <recovery@example.invalid> 1700000000 +0000\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n aW52YWxpZA==\n -----END PGP SIGNATURE-----\n\nSynthetic signature-header fixture\n", tree)
	commit := strings.TrimSpace(string(projectTestGitInput(t, root, []byte(body), "hash-object", "-t", "commit", "-w", "--stdin")))
	projectTestGit(t, root, "update-ref", "HEAD", commit)
	// Use a native, test-only marker in an isolated directory. This also
	// works on Windows without a POSIX shell, gpg, or a signing key.
	program := filepath.Join(t.TempDir(), verifierFixture)
	marker := filepath.Join(filepath.Dir(program), "VERIFIER_EXECUTED")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(program, binary, 0700); err != nil {
		t.Fatal(err)
	}
	projectTestGit(t, root, "config", "log.showSignature", "true")
	projectTestGit(t, root, "config", "gpg.program", filepath.ToSlash(program))
	// Positive control in this disposable fixture only. Check that the
	// synthetic marker can actually be observed on this Git installation.
	projectTestGit(t, root, "log", "--show-signature", "-1", "--format=%G? %GG")
	if data, e := os.ReadFile(marker); e != nil || string(data) != "should never run" {
		t.Fatal("signature verifier control did not run", e)
	}
	if e := os.Remove(marker); e != nil {
		t.Fatal(e)
	}

	if e := os.Remove(filepath.Join(root, "main.py")); e != nil {
		t.Fatal(e)
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true, HistoryCommits: 1}, nil)
	if e != nil || !r.Complete {
		t.Fatalf("Signature-disabled Git snapshot failed: %v %v", e, r.Warnings)
	}
	if len(projectFindArtifacts(r, "main.py", "Git file version")) != 1 {
		t.Fatal("Git signature fixture did not export historical source")
	}
	if _, e = os.Lstat(marker); !os.IsNotExist(e) {
		t.Fatal("Git log invoked a project-configured signature verifier")
	}
}

func TestProjectSalvageMissingGitIsPartialNotFatal(t *testing.T) {
	root, out := projectFixture(t)
	projectPut(t, root, "main.py", []byte("print('current text remains available')\n"))
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(r.Warnings) == 0 || len(projectFindArtifacts(r, "main.py", "Available project text")) != 1 {
		t.Fatal("Non-repository lacked useful partial result")
	}
}

func TestProjectSalvageShallowHistoryIsDisclosed(t *testing.T) {
	root, out := projectFixture(t)
	projectTestGit(t, root, "init", "--quiet")
	projectPut(t, root, "main.py", []byte("print('older version')\n"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Older synthetic commit")
	projectPut(t, root, "main.py", []byte("print('shallow head')\n"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Synthetic shallow head")
	head := projectTestGit(t, root, "rev-parse", "HEAD")
	shallowPath := filepath.Join(root, ".git", "shallow")
	if e := os.WriteFile(shallowPath, head, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(root, "main.py")); e != nil {
		t.Fatal(e)
	}
	r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true, HistoryCommits: 10}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || !strings.Contains(strings.Join(r.Warnings, "\n"), "shallow history") {
		t.Fatal("Shallow history silently looked complete")
	}
	a := projectFindArtifacts(r, "main.py", "Git file version")
	if len(a) != 1 || string(projectArtifactBytes(t, r, a[0])) != "print('shallow head')\n" {
		t.Fatal("Available shallow snapshot was not retained")
	}
	got, e := os.ReadFile(shallowPath)
	if e != nil || !bytes.Equal(got, head) {
		t.Fatal("Shallow metadata changed")
	}
}

func TestProjectSalvageGitScopeAndObjectVerification(t *testing.T) {
	root, out := projectFixture(t)
	projectTestGit(t, root, "init", "--quiet")
	projectPut(t, root, "sub/main.py", []byte("print('subfolder')\n"))
	projectPut(t, root, "outside.py", []byte("outside selected scope"))
	projectTestGit(t, root, "add", "--all")
	projectTestGit(t, root, "commit", "--quiet", "-m", "Synthetic scoped repository")
	r, e := projectSalvage(context.Background(), filepath.Join(root, "sub"), out, ProjectSalvageOptions{IncludeGit: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Complete || len(r.Artifacts) != 1 || r.Artifacts[0].OriginalPath != "main.py" {
		t.Fatal("Git expanded selected source scope")
	}
	for _, b := range [][]byte{[]byte("hello"), nil, []byte("Tamil வணக்கம்")} {
		for _, format := range []string{"sha1", "sha256"} {
			header := []byte(fmt.Sprintf("blob %d\x00", len(b)))
			var oid string
			if format == "sha1" {
				h := sha1.New()
				h.Write(header)
				h.Write(b)
				oid = hex.EncodeToString(h.Sum(nil))
			} else {
				oid = hash(append(header, b...))
			}
			if !projectVerifyGitBlob(oid, b) || projectVerifyGitBlob(oid, append(append([]byte{}, b...), 'x')) {
				t.Fatal("Git object identity check failed")
			}
		}
	}
}
