//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func discoveryVolumes() []string {
	out := []string{"/"}
	for _, p := range []string{"/run/media", "/Volumes"} {
		if st, e := os.Stat(p); e == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}
func profileParents() []string {
	out := []string{"/home", "/Users", "/root"}
	if h, e := os.UserHomeDir(); e == nil {
		out = append(out, filepath.Dir(h))
	}
	return out
}
