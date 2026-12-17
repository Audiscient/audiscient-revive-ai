package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRealTOMLComplexSyntax(t *testing.T) {
	b := []byte(`model = "gpt-test"
model_reasoning_effort = "high"
paths = [
  "C:\\Users\\Test",
  'D:\Projects', # comment
]
"quoted.key" = { enabled = true, limits = [1, 2.5, 3] }
hex = 0xAB_CD
when = 2026-12-06T10:47:02Z
note = """multiline
with # literal and escapes
"""
[projects.'C:\Users\Test\Project']
trust_level = "trusted"
[mcp_servers.example]
command = "example"
args = ["--test", "#not a comment"]
[[profiles.example.rules]]
name = 'first'
[[profiles.example.rules]]
name = 'second'
`)
	f := inspectBytes("config.toml", b)
	if parseTOML(b).State != "valid" || f.Status != review || f.Compatibility == "" || f.VerifiedIssue || f.CanIsolate || f.CanInstall || trustedBackup("config.toml", b) {
		t.Fatalf("%+v", f)
	}
}
func TestRealTOMLRejectsInvalidDocuments(t *testing.T) {
	cases := []string{"x = 01\n", "x = nope\n", "x = 1\nx = 2\n", "x = [1,\n", "x = { a = 1, a = 2 }\n", "x = 1\n[x]\ny = 2\n", "[a]\n[a]\n", "x = \"\\q\"\n", "d = 2026-02-30\n"}
	for _, b := range cases {
		f := inspectBytes("config.toml", []byte(b))
		if f.Status != review || !strings.Contains(f.Detail, "TOML syntax error") || f.CanInstall || f.CanIsolate || trustedBackup("config.toml", []byte(b)) {
			t.Fatalf("%q: %+v", b, f)
		}
	}
}
func TestRealTOMLErrorLocationAndPrivacy(t *testing.T) {
	secret := "SECRET_SENTINEL_DO_NOT_LOG"
	f := inspectBytes("config.toml", []byte("token = \""+secret+"\"\nwrong = nonsense\n"))
	if !strings.Contains(f.Detail, "line 2") || strings.Contains(f.Detail, secret) {
		t.Fatal(f.Detail)
	}
}
func TestRealTOMLComplexBackupGuard(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := "config.toml"
	old := []byte("[projects.'C:\\Test']\ntrust_level = 'trusted'\n[mcp_servers.demo]\nargs = ['a','b']\ncommand = 'test'\n")
	put(t, root, rel, old)
	p := runPreserve(t, root, out)
	backup := p.Entries[0].Backup
	if backup == "" {
		t.Fatal(p)
	}
	next := append(bytes.Clone(old), []byte("enabled = true\n")...)
	put(t, root, rel, next)
	runPreserve(t, root, out)
	if !bytes.Equal(read(t, backup), next) {
		t.Fatal("valid complex config failed promotion")
	}
	for _, bad := range [][]byte{
		append(bytes.Clone(next), []byte("enabled = false\n")...),
		bytes.ReplaceAll(next, []byte("['a','b']"), []byte("['much-longer-but-only-one-element']")),
		bytes.ReplaceAll(next, []byte("command = 'test'"), []byte("different_command = 'much-longer-value'")),
		bytes.ReplaceAll(next, []byte("command = 'test'"), []byte("command = ['much-longer-array']")),
	} {
		put(t, root, rel, bad)
		runPreserve(t, root, out)
		if !bytes.Equal(read(t, backup), next) {
			t.Fatal("unsafe promotion")
		}
	}
}
func TestRealTOMLBlankAndEncoding(t *testing.T) {
	for _, b := range [][]byte{[]byte("# only a comment\n"), []byte(" \t\n"), utf16Bytes("x = true\n", true, false)} {
		f := inspectBytes("config.toml", b)
		if f.Status != review || f.CanIsolate || trustedBackup("config.toml", b) {
			t.Fatal(f)
		}
	}
	if parseTOML(bytes.Repeat([]byte(" "), maxTOML+1)).State != "unavailable" {
		t.Fatal("oversize parser input accepted")
	}
}
