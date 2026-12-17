package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSalvageExportDeduplicatesAndEscapesReport(t *testing.T) {
	source, out := t.TempDir(), t.TempDir()
	data := []byte("</pre><script>window.untrustedExecuted=true</script>\nA\x00B")
	var first SalvageResult
	for i := 0; i < 2; i++ {
		base, stage, e := newSalvageStage(out, source, "deep-salvage")
		if e != nil {
			t.Fatal(e)
		}
		defer os.RemoveAll(stage)
		a, e := writeSalvageArtifact(context.Background(), stage, SalvageArtifact{Path: "candidates/001.txt", Kind: "candidate", Source: "untrusted <source>", Confidence: "Unverified reconstruction", OriginalPath: "../../NEVER-WRITE.js"}, data)
		if e != nil {
			t.Fatal(e)
		}
		r, e := finalizeSalvage(context.Background(), base, stage, SalvageResult{Mode: "deep-salvage", Source: source, Complete: true, Artifacts: []SalvageArtifact{a}})
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			first = r
		} else if r.Folder != first.Folder {
			t.Fatal("Identical export created another permanent folder")
		}
		report, e := os.ReadFile(r.ReportPath)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(report, []byte("<script>window.untrustedExecuted")) {
			t.Fatal("Untrusted content became HTML")
		}
		if !bytes.Contains(report, []byte("&lt;/pre&gt;&lt;script&gt;")) {
			t.Fatal("Expected escaped evidence missing")
		}
		if !bytes.Contains(report, []byte("../../NEVER-WRITE.js")) {
			t.Fatal("Suggested path should remain visible metadata")
		}
		got, e := os.ReadFile(filepath.Join(r.Folder, "candidates", "001.txt"))
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("Evidence bytes changed", e)
		}
	}
}

func TestSalvageRefusesTamperedExistingExport(t *testing.T) {
	source, out := t.TempDir(), t.TempDir()
	build := func() (SalvageResult, error) {
		base, stage, e := newSalvageStage(out, source, "project-files")
		if e != nil {
			return SalvageResult{}, e
		}
		defer os.RemoveAll(stage)
		a, e := writeSalvageArtifact(context.Background(), stage, SalvageArtifact{Path: "files/example.txt", Kind: "intact", Source: source}, []byte("kept"))
		if e != nil {
			return SalvageResult{}, e
		}
		return finalizeSalvage(context.Background(), base, stage, SalvageResult{Mode: "project-files", Source: source, Complete: true, Artifacts: []SalvageArtifact{a}})
	}
	r, e := build()
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(r.Folder, "files", "example.txt")
	if e = os.WriteFile(p, []byte("user modification"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = build(); e == nil {
		t.Fatal("Changed old export must not be overwritten")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "user modification" {
		t.Fatal("Old export overwritten")
	}
}

func TestSalvageArtifactPathsRejectTraversalAndDevices(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"../escape.txt", "/absolute.txt", `C:\\outside.txt`, "x/../../escape", "x/./file", "x//file", "NUL.txt", "x/COM1.log", "x/CON", "evil.txt:stream", "x/file.", "x/file ", "x/\x00"} {
		if _, e := salvageArtifactPath(dir, name); e == nil {
			t.Fatalf("Unsafe name allowed: %q", name)
		}
	}
	if _, e := salvageArtifactPath(dir, "safe/candidate-001.txt"); e != nil {
		t.Fatal(e)
	}
}

func TestSalvageSnapshotExactAndCancellation(t *testing.T) {
	source, out := t.TempDir(), t.TempDir()
	p := filepath.Join(source, "example.jsonl")
	b := append([]byte("{\"text\":\"keep\"}\n"), bytes.Repeat([]byte{0}, 396)...)
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	dst := filepath.Join(out, "original.bin")
	h, n, e := snapshotSalvageSource(context.Background(), p, dst, 1024*1024)
	if e != nil || h != hash(b) || n != int64(len(b)) {
		t.Fatal(h, n, e)
	}
	got, _ := os.ReadFile(p)
	copy, _ := os.ReadFile(dst)
	if !bytes.Equal(got, b) || !bytes.Equal(copy, b) {
		t.Fatal("Snapshot altered bytes")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	second := filepath.Join(out, "cancelled.bin")
	if _, _, e = snapshotSalvageSource(ctx, p, second, 1024); e != context.Canceled {
		t.Fatal(e)
	}
	if _, e = os.Stat(second); !os.IsNotExist(e) {
		t.Fatal("Cancelled operation wrote output")
	}
	if _, _, e = snapshotSalvageSource(context.Background(), p, filepath.Join(out, "oversize.bin"), 8); e == nil {
		t.Fatal("Source budget ignored")
	}
}

func TestSalvageOutputCannotOverlapSourceOrFollowLinks(t *testing.T) {
	source := t.TempDir()
	inside := filepath.Join(source, "output")
	os.Mkdir(inside, 0700)
	if _, _, e := newSalvageStage(inside, source, "project-files"); e == nil {
		t.Fatal("Output inside source allowed")
	}
	stage := t.TempDir()
	target := t.TempDir()
	if e := os.Symlink(target, filepath.Join(stage, "redirect")); e != nil {
		t.Skip("Symlink unavailable")
	}
	_, e := writeSalvageArtifact(context.Background(), stage, SalvageArtifact{Path: "redirect/escaped.txt"}, []byte("never"))
	if e == nil {
		t.Fatal("Output symlink followed")
	}
	if _, e = os.Stat(filepath.Join(target, "escaped.txt")); !os.IsNotExist(e) {
		t.Fatal("Escaped write occurred")
	}
}

func TestSalvagePreviewPreservesLiteralEscapesAndShowsRawControls(t *testing.T) {
	v := salvagePreview([]byte("raw:\x00 literal:\\u0000 separator:\u2028 end"))
	if !strings.Contains(v, `raw:\x00`) || !strings.Contains(v, `literal:\u0000`) || !strings.Contains(v, "\u2028") {
		t.Fatal(v)
	}
}
