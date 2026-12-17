//go:build windows

package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Git for Windows can expand an 8.3 path to its long spelling. Require
// two existing, unlinked directories on the same volume and compare their
// file identities. A parent repository must never widen the user's scope.
func sameProjectGitRoot(selected, reported string) bool {
	if !filepath.IsAbs(selected) || !filepath.IsAbs(reported) ||
		rootKey(filepath.VolumeName(selected)) != rootKey(filepath.VolumeName(reported)) {
		return false
	}
	a, err := safeExisting(selected, true)
	if err != nil {
		return false
	}
	b, err := safeExisting(reported, true)
	return err == nil && os.SameFile(a, b)
}

func TestProjectGitRootIdentity(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Synthetic project with spaces")
	child := filepath.Join(root, "folder")
	sibling := filepath.Join(parent, "Synthetic project with spaces 2")
	for _, dir := range []string{child, sibling} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "example.txt")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	if !sameProjectGitRoot(root, root) {
		t.Fatal("refused the chosen directory")
	}
	for _, other := range []string{parent, child, sibling, file, filepath.Join(parent, "missing"), ".", ""} {
		if sameProjectGitRoot(root, other) || sameProjectGitRoot(other, root) {
			t.Fatal("accepted a different, relative or missing Git root")
		}
	}
	if sameProjectGitRoot(file, file) {
		t.Fatal("accepted a file as a Git directory")
	}
	link := filepath.Join(parent, "linked")
	if os.Symlink(root, link) == nil && (sameProjectGitRoot(link, root) || sameProjectGitRoot(root, link)) {
		t.Fatal("accepted a linked project root")
	}

	// Windows can disable 8.3 names per volume. When available, test the
	// actual two spellings returned by Windows instead of inventing an alias.
	buf := make([]uint16, 32768)
	n, err := syscall.GetShortPathName(u16(root), &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("short path lookup failed: %v", err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if short == root {
		t.Log("this volume returned the long path unchanged")
	}
	if !sameProjectGitRoot(short, root) || !sameProjectGitRoot(root, short) || sameProjectGitRoot(short, sibling) {
		t.Fatal("short path did not preserve project scope")
	}
}

func longGitFolder(t *testing.T, length int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "music; mix")
	for len(p)+44 < length {
		p = filepath.Join(p, "sample project")
	}
	if len(p)+2 > length {
		length = len(p) + 12
	}
	return filepath.Join(p, strings.Repeat("x", length-len(p)-1))
}

func TestLongGitHistory(t *testing.T) {
	seed, _ := projectFixture(t)
	projectTestGit(t, seed, "init", "--quiet")
	projectPut(t, seed, "track.py", []byte("first recording\n"))
	projectTestGit(t, seed, "add", "track.py")
	projectTestGit(t, seed, "commit", "--quiet", "-m", "Original")
	projectPut(t, seed, "track.py", []byte("second recording\n"))
	projectTestGit(t, seed, "add", "track.py")
	projectTestGit(t, seed, "commit", "--quiet", "-m", "Revision")
	if e := os.Remove(filepath.Join(seed, "track.py")); e != nil {
		t.Fatal(e)
	}
	projectPut(t, seed, "keep.txt", []byte("existing file"))
	for _, size := range []int{227, 249, 289, 501} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			if size == 289 {
				projectTestGit(t, seed, "pack-refs", "--all")
				projectTestGit(t, seed, "repack", "-a", "-d", "-q")
			}
			if size == 501 {
				projectTestGit(t, seed, "update-ref", "--no-deref", "HEAD", strings.TrimSpace(string(projectTestGit(t, seed, "rev-parse", "HEAD"))))
			}
			root := longGitFolder(t, size)
			if e := os.CopyFS(root, os.DirFS(seed)); e != nil {
				t.Fatal(e)
			}
			before := projectFixtureHashes(t, root)
			t.Setenv("PATH", t.TempDir())
			r, e := projectSalvage(context.Background(), root, t.TempDir(), ProjectSalvageOptions{IncludeGit: true}, nil)
			if e != nil || !r.Complete {
				t.Fatalf("long project %d: %v %v", len(root), e, r.Warnings)
			}
			versions := projectFindArtifacts(r, "track.py", "Git file version")
			have := map[string]bool{}
			for _, v := range versions {
				have[string(projectArtifactBytes(t, r, v))] = true
			}
			if len(versions) != 2 || !have["first recording\n"] || !have["second recording\n"] {
				t.Fatalf("incorrect recovery at length %d", len(root))
			}
			if size == 227 {
				buf := make([]uint16, 32768)
				n, err := syscall.GetShortPathName(u16(root), &buf[0], uint32(len(buf)))
				if err == nil && n > 0 && n < uint32(len(buf)) {
					alias := syscall.UTF16ToString(buf[:n])
					if !sameProjectGitRoot(root, alias) {
						t.Fatal("Git project alias changed scope")
					}
					short, e := projectSalvage(context.Background(), alias, t.TempDir(), ProjectSalvageOptions{IncludeGit: true}, nil)
					if e != nil || !short.Complete || len(projectFindArtifacts(short, "track.py", "Git file version")) != 2 {
						t.Fatal("short path history", e, short.Warnings)
					}
				}
			}
			if !maps.Equal(before, projectFixtureHashes(t, root)) {
				t.Fatal("source, references or index changed")
			}
		})
	}
}

func projectFixtureHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		result[p] = hash(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestLongGitBoundaries(t *testing.T) {
	seed, _ := projectFixture(t)
	projectTestGit(t, seed, "init", "--quiet")
	projectPut(t, seed, "saved.py", []byte("first\n"))
	projectTestGit(t, seed, "add", "saved.py")
	projectTestGit(t, seed, "commit", "--quiet", "-m", "First")
	projectPut(t, seed, "saved.py", []byte("second\n"))
	projectTestGit(t, seed, "add", "saved.py")
	projectTestGit(t, seed, "commit", "--quiet", "-m", "Second")
	head := projectTestGit(t, seed, "rev-parse", "HEAD")
	for _, tc := range []struct {
		name, file string
		body       []byte
	}{
		{"escape", "HEAD", []byte("ref: refs/heads/../../config\n")},
		{"invalid", "HEAD", []byte("ref: refs/heads/branch:stream\n")},
		{"external objects", "objects/info/alternates", []byte("not-local\n")},
		{"shallow boundary", "shallow", head},
		{"invalid boundary", "shallow", []byte("truncated\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := longGitFolder(t, 289)
			if e := os.CopyFS(root, os.DirFS(seed)); e != nil {
				t.Fatal(e)
			}
			projectPut(t, root, ".git/"+tc.file, tc.body)
			before := projectFixtureHashes(t, root)
			r, e := projectSalvage(context.Background(), root, t.TempDir(), ProjectSalvageOptions{IncludeGit: true}, nil)
			if e != nil || r.Complete || len(r.Warnings) == 0 || len(projectFindArtifacts(r, "saved.py", "")) != 1 {
				t.Fatalf("must retain current file and warn: %v %v", e, r.Warnings)
			}
			if tc.name == "shallow boundary" && !strings.Contains(strings.ToLower(strings.Join(r.Warnings, " ")), "shallow") {
				t.Fatal("lost shallow warning", r.Warnings)
			}
			if !maps.Equal(before, projectFixtureHashes(t, root)) {
				t.Fatal("source files changed")
			}
		})
	}
}

func TestLongGitViewLifetime(t *testing.T) {
	root := longGitFolder(t, 289)
	dir := filepath.Join(root, ".git")
	if err := os.MkdirAll(filepath.Join(dir, "objects"), 0700); err != nil {
		t.Fatal(err)
	}
	projectPut(t, dir, "HEAD", []byte(strings.Repeat("a", 40)+"\n"))
	g, e := openProjectHistory(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(g.objects, filepath.Join(dir, "previous")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(g.objects, 0700); e != nil {
		t.Fatal(e)
	}
	if g.current() == nil {
		t.Fatal("accepted replaced object store")
	}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		t.Fatal("source removed")
	}
}
