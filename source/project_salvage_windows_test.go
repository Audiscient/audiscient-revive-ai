//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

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
