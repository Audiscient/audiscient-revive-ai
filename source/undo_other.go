//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func protectHistory(_ []byte, _ bool) ([]byte, error) {
	return nil, errors.New("Windows account protection unavailable")
}

func storeLock(dir string) (func(), error) {
	p := filepath.Join(dir, ".lock")
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, fmt.Errorf("Backup store locked (close other instances; stale lock must be removed manually): %w", e)
	}
	f.Close()
	return func() { os.Remove(p) }, nil
}
