package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEasyFreshDemo(t *testing.T) {
	dir := t.TempDir()
	data := []byte("x = 1\n\x00")
	p := put(t, dir, filepath.Join("Demo-Recovery", "config.toml"), data)
	src, out, e := newDemo(dir, false)
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(filepath.Dir(src))
	if within(src, dir) || within(out, src) {
		t.Fatal("demo paths overlap")
	}
	put(t, src, "config.toml", []byte("touched"))
	other, _, e := newDemo(dir, false)
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(filepath.Dir(other))
	if src == other || string(read(t, p)) != string(data) || string(read(t, filepath.Join(other, "config.toml"))) != string(data) {
		t.Fatal("demo source modified")
	}
}
func TestEasyTerminalZeroPadding(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	last := roll("last")
	put(t, root, last, []byte(verifiedMsg+strings.TrimSuffix(verifiedReply, "\n")+"\x00\x00"))
	put(t, root, roll("zeros"), []byte(verifiedMsg+"\x00\x00"))
	put(t, root, roll("inprogress"), []byte(verifiedMsg+"{\"unfinished\":"))
	put(t, root, roll("inside"), []byte(verifiedMsg+"{\"n\":1\x002}"))
	b := testPrepare(t, root, out)
	if len(b.Items) != 2 || b.selected() != 1 || !repairByName(t, &b, last).Selected {
		t.Fatal(b.Items)
	}
	if r := repairByName(t, &b, roll("zeros")); r.Selected || r.Lost != 1 {
		t.Fatal(r)
	}
}
