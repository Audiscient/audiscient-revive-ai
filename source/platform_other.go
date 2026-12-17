//go:build !windows

package main

import (
	"errors"
	"os"
)

func isLink(_ string, st os.FileInfo) bool { return st.Mode()&os.ModeSymlink != 0 }
func checkCodexClosed() error              { return errors.New("Live operations are Windows-only") }
func platformLive(_ string, _, _ []byte, _ string) (string, error) {
	return "", errors.New("Windows-only")
}
func main()                                       { os.Exit(runCLI(os.Args[1:])) }
func removeDuplicate(string, string, int64) error { return errors.New("Cleanup requires Windows") }

func identityMatches(p string, a os.FileInfo) bool {
	st, e := os.Lstat(p)
	return e == nil && os.SameFile(st, a)
}
func replaceStored(stage, dst string, exists bool) error {
	if !exists {
		if e := os.Link(stage, dst); e != nil {
			return e
		}
		return os.Remove(stage)
	}
	return os.Rename(stage, dst)
}

func moveVerifiedOriginal(string, string, repairItem) error {
	return errors.New("Live operations are Windows-only")
}
