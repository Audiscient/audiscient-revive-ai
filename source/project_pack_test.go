package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Build a real loose object store without invoking Git or Python.
func sampleObject(t *testing.T, root, kind string, data []byte, width int) string {
	t.Helper()
	raw := append([]byte(fmt.Sprintf("%s %d\x00", kind, len(data))), data...)
	id := hex.EncodeToString(gitHash(width, raw))
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	if _, e := z.Write(raw); e != nil {
		t.Fatal(e)
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	projectPut(t, root, ".git/objects/"+id[:2]+"/"+id[2:], compressed.Bytes())
	return id
}

func TestHistoryWithoutTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, width := range []int{20, 32} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			root, out := projectFixture(t)
			blob := sampleObject(t, root, "blob", []byte("saved text\n"), width)
			raw, _ := hex.DecodeString(blob)
			tree := sampleObject(t, root, "tree", append([]byte("100644 missing.txt\x00"), raw...), width)
			tip := sampleObject(t, root, "commit", []byte("tree "+tree+"\n\nSynthetic snapshot\n"), width)
			projectPut(t, root, ".git/HEAD", []byte("ref: refs/heads/main\n"))
			projectPut(t, root, ".git/refs/heads/main", []byte(tip+"\n"))
			r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true}, nil)
			versions := projectFindArtifacts(r, "missing.txt", "Git file version")
			if e != nil || !r.Complete || len(versions) != 1 || string(projectArtifactBytes(t, r, versions[0])) != "saved text\n" {
				t.Fatal(e, r.Warnings)
			}
			// Valid decompression, wrong object ID. Never accept or export it.
			changed := sampleObject(t, root, "blob", []byte("changed\n"), width)
			replacement := read(t, filepath.Join(root, ".git", "objects", changed[:2], changed[2:]))
			projectPut(t, root, ".git/objects/"+blob[:2]+"/"+blob[2:], replacement)
			r, e = projectSalvage(context.Background(), root, t.TempDir(), ProjectSalvageOptions{IncludeGit: true}, nil)
			if e != nil || r.Complete || len(r.Warnings) == 0 || len(projectFindArtifacts(r, "missing.txt", "")) != 0 {
				t.Fatal("incorrect object accepted", e, r.Warnings)
			}
		})
	}
}

func TestHistoryPackedDeltas(t *testing.T) {
	for _, mode := range []string{"true", "false"} {
		t.Run("offset-"+mode, func(t *testing.T) {
			root, out := projectFixture(t)
			projectTestGit(t, root, "init", "--quiet")
			want := map[string]string{}
			for i := 0; i < 6; i++ {
				text := strings.Repeat("a synthetic shared sentence\n", 1000) + fmt.Sprint(i) + "\n" + strings.Repeat("end of sequence\n", 500)
				name := fmt.Sprintf("scene-%d.txt", i)
				want[name] = text
				projectPut(t, root, name, []byte(text))
			}
			projectTestGit(t, root, "add", "--all")
			projectTestGit(t, root, "commit", "--quiet", "-m", "Synthetic versions")
			projectTestGit(t, root, "-c", "repack.useDeltaBaseOffset="+mode, "repack", "-a", "-d", "-f", "-q")
			for name := range want {
				if e := os.Remove(filepath.Join(root, name)); e != nil {
					t.Fatal(e)
				}
			}
			t.Setenv("PATH", t.TempDir())
			g, e := openProjectHistory(context.Background(), root)
			if e != nil || len(g.packs) != 1 {
				t.Fatal("pack missing", e)
			}
			seen := map[byte]int{}
			for i := range g.packs[0].ordered {
				raw, _, e := g.packs[0].entry(i)
				if e != nil {
					t.Fatal(e)
				}
				seen[(raw[0]>>4)&7]++
			}
			if (mode == "true" && seen[6] == 0) || (mode == "false" && seen[7] == 0) {
				t.Fatal("fixture did not exercise deltas")
			}
			t.Logf("offset deltas %d, reference deltas %d", seen[6], seen[7])
			r, e := projectSalvage(context.Background(), root, out, ProjectSalvageOptions{IncludeGit: true}, nil)
			if e != nil || !r.Complete {
				t.Fatal(e, r.Warnings)
			}
			for name, text := range want {
				hits := projectFindArtifacts(r, name, "Git file version")
				if len(hits) != 1 || string(projectArtifactBytes(t, r, hits[0])) != text {
					t.Fatal("wrong packed version", name)
				}
			}
		})
	}
}

func TestHistoryRejectsInvalidDeltas(t *testing.T) {
	g := projectHistory{ctx: context.Background(), remaining: 1 << 20}
	for _, b := range [][]byte{nil, {2, 0}, {3, 1, 0}, {3, 1, 1}, {3, 2, 0x91, 3, 2}, {3, 1, 0x80}, {3, 3, 1, 'a'}, {3, 2, 3, 'x', 'y', 'z'}} {
		if _, e := g.applyDelta([]byte("abc"), b); e == nil {
			t.Fatal("invalid delta accepted", b)
		}
	}
	good, e := g.applyDelta([]byte("abc"), []byte{3, 4, 0x90, 3, 1, '!'})
	if e != nil || !bytes.Equal(good, []byte("abc!")) {
		t.Fatal("copy plus literal", e)
	}
	for _, raw := range [][]byte{nil, []byte("truncated"), make([]byte, 1500)} {
		if _, e := parseHistoryIndex(raw, 20); e == nil {
			t.Fatal("invalid index accepted")
		}
	}
}

func TestHistoryRejectsDamagedPack(t *testing.T) {
	seed, _ := projectFixture(t)
	projectTestGit(t, seed, "init", "--quiet")
	projectPut(t, seed, "version.txt", []byte("old version\n"))
	projectTestGit(t, seed, "add", "version.txt")
	projectTestGit(t, seed, "commit", "--quiet", "-m", "Synthetic commit")
	projectTestGit(t, seed, "repack", "-a", "-d", "-q")
	root := filepath.Join(t.TempDir(), "test copy")
	if e := os.CopyFS(root, os.DirFS(seed)); e != nil {
		t.Fatal(e)
	}
	projectPut(t, root, "version.txt", []byte("current version\n"))
	t.Setenv("PATH", t.TempDir())
	g, e := openProjectHistory(context.Background(), root)
	if e != nil || len(g.packs) != 1 {
		t.Fatal(e)
	}
	pack := g.packs[0]
	b, e := os.ReadFile(pack.path)
	if e != nil || len(b) < 35 {
		t.Fatal("synthetic pack", e)
	}
	// Change the disposable copy only. The index and trailer are intact.
	for _, entry := range pack.ordered {
		b[entry.start+1] ^= 1
	}
	if e = os.WriteFile(pack.path, b, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := projectSalvage(context.Background(), root, t.TempDir(), ProjectSalvageOptions{IncludeGit: true}, nil)
	if e != nil || r.Complete || len(r.Warnings) == 0 || len(projectFindArtifacts(r, "version.txt", "Git file version")) != 0 || len(projectFindArtifacts(r, "version.txt", "Available project text")) != 1 {
		t.Fatal("invalid pack accepted or current text lost", e, r.Warnings)
	}
	after, e := os.ReadFile(pack.path)
	if e != nil || !bytes.Equal(after, b) {
		t.Fatal("damaged original was changed")
	}
}
