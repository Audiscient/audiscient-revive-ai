package main

import "testing"

func TestUndoAccountProtection(t *testing.T) {
	b, e := protectHistory([]byte("demo"), true)
	if e != nil {
		t.Fatal(e)
	}
	s, e := protectHistory(b, false)
	if e != nil || string(s) != "demo" {
		t.Fatal(e)
	}
}
