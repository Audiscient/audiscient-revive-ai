//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func discoveryVolumes() []string {
	mask, _, _ := kernel.NewProc("GetLogicalDrives").Call()
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		p := fmt.Sprintf("%c:\\", 'A'+i)
		typ, _, _ := kernel.NewProc("GetDriveTypeW").Call(ptr(u16(p)))
		if typ == 2 || typ == 3 {
			out = append(out, p)
		}
	}
	return out
}
func profileParents() []string {
	var out []string
	if h, e := os.UserHomeDir(); e == nil {
		out = append(out, filepath.Dir(h))
	}
	for _, d := range discoveryVolumes() {
		out = append(out, filepath.Join(d, "Users"))
	}
	return out
}
