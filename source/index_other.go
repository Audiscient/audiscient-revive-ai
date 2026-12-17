//go:build !windows

package main

// The console always checks content. No weak metadata-only fallback.
func indexIdentity(path string) (fileStamp, bool) { return fileStamp{}, false }
