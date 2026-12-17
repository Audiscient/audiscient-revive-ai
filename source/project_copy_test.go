package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type projectCopyFixtureEntry struct {
	rel, kind, confidence, body string
}

func projectCopyFull(rel, body string) projectCopyFixtureEntry {
	return projectCopyFixtureEntry{rel, "Available project text", "Exact available snapshot", body}
}

func projectCopyFixture(t *testing.T, entries ...projectCopyFixtureEntry) SalvageResult {
	t.Helper()
	source, out := t.TempDir(), t.TempDir()
	if e := os.WriteFile(filepath.Join(source, "source-sentinel.txt"), []byte("Original source must remain unchanged\n"), 0600); e != nil {
		t.Fatal(e)
	}
	base, stage, e := newSalvageStage(out, source, "project-files")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(stage)
	r := SalvageResult{Mode: "Project files", Source: source, Complete: true}
	for i, entry := range entries {
		a, e := writeSalvageArtifact(context.Background(), stage, SalvageArtifact{
			Path: fmt.Sprintf("text/%03d.txt", i+1), Kind: entry.kind,
			Confidence: entry.confidence, OriginalPath: entry.rel,
			Source: filepath.Join(source, filepath.FromSlash(entry.rel)),
			Note:   fmt.Sprintf("Source item %d; entire file bytes.", i+1),
		}, []byte(entry.body))
		if e != nil {
			t.Fatal(e)
		}
		r.Artifacts = append(r.Artifacts, a)
	}
	r, e = finalizeSalvage(context.Background(), base, stage, r)
	if e != nil {
		t.Fatal(e)
	}
	return r
}

func assertProjectCopyOriginalUntouched(t *testing.T, r SalvageResult) {
	t.Helper()
	entries, e := os.ReadDir(r.Source)
	if e != nil || len(entries) != 1 || entries[0].Name() != "source-sentinel.txt" {
		t.Fatal("Original project was changed", entries, e)
	}
	b, e := os.ReadFile(filepath.Join(r.Source, "source-sentinel.txt"))
	if e != nil || string(b) != "Original source must remain unchanged\n" {
		t.Fatal("Original source bytes changed", e)
	}
}

func assertNoProjectCopyStages(t *testing.T, r SalvageResult) {
	t.Helper()
	entries, e := os.ReadDir(r.Folder)
	if e != nil {
		t.Fatal(e)
	}
	for _, de := range entries {
		if strings.HasPrefix(de.Name(), ".project-copy-") {
			t.Fatalf("Temporary project-copy stage remained: %s", de.Name())
		}
	}
}

func TestProjectCopyApprovalAndWholeVersionSelection(t *testing.T) {
	r := projectCopyFixture(t,
		projectCopyFull("src/main.py", "print('current')\n"),
		projectCopyFixtureEntry{"src/main.py", "Git file version", "Exact historical Git blob", "print('older')\n"},
		projectCopyFixtureEntry{"lost.py", "Project NUL candidate", "Unverified reconstruction", "never assemble this"},
		projectCopyFixtureEntry{"lost.py", "Git file version", "Exact historical Git blob", "print('historical whole file')\n"},
		projectCopyFull("src/main.py.bak", "print('backup suffix retained')\n"),
		projectCopyFixtureEntry{"fragment.py", "Project fragments", "Surviving text fragments", "partial("},
	)
	manifestBefore, _ := os.ReadFile(r.ManifestPath)
	p, e := planProjectCopyContext(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Entries) != 3 || p.Entries[0].Relative != "src/main.py" || p.Entries[1].Relative != "lost.py" || p.Entries[2].Relative != "src/main.py.bak" {
		t.Fatalf("Wrong eligible file selection: %#v", p.Entries)
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "not proof of the newest intended content") || !strings.Contains(strings.Join(p.Warnings, "\n"), "have not been verified") {
		t.Fatal("Plan omitted historical/build uncertainty")
	}
	if !within(p.Destination, r.Folder) || within(p.Destination, r.Source) {
		t.Fatal("Destination must be external, inside saved export")
	}
	if _, e = createProjectCopy(context.Background(), p, false); e == nil {
		t.Fatal("Missing explicit plan approval was accepted")
	}
	if _, e = os.Lstat(filepath.Dir(p.Destination)); !os.IsNotExist(e) {
		t.Fatal("Unapproved operation created its destination")
	}
	got, e := createProjectCopy(context.Background(), p, true)
	if e != nil || got != p.Destination {
		t.Fatal(got, e)
	}
	for name, want := range map[string]string{
		"src/main.py":     "print('current')\n",
		"lost.py":         "print('historical whole file')\n",
		"src/main.py.bak": "print('backup suffix retained')\n",
	} {
		b, e := os.ReadFile(filepath.Join(got, filepath.FromSlash(name)))
		if e != nil || string(b) != want {
			t.Fatalf("Wrong whole file %s: %q %v", name, b, e)
		}
	}
	if _, e = os.Stat(filepath.Join(got, "fragment.py")); !os.IsNotExist(e) {
		t.Fatal("A fragment was installed as a project file")
	}
	if _, e = os.Stat(filepath.Join(got, "copy-manifest.json")); !os.IsNotExist(e) {
		t.Fatal("Receipt should be outside the assembled project tree")
	}
	if _, e = os.Stat(filepath.Join(filepath.Dir(got), "copy-manifest.json")); e != nil {
		t.Fatal(e)
	}
	again, e := createProjectCopy(context.Background(), p, true)
	if e != nil || again != got {
		t.Fatal("Exact duplicate was not verified and reused", again, e)
	}
	manifestAfter, _ := os.ReadFile(r.ManifestPath)
	if !bytes.Equal(manifestBefore, manifestAfter) {
		t.Fatal("Saved export manifest changed")
	}
	assertProjectCopyOriginalUntouched(t, r)
	assertNoProjectCopyStages(t, r)
}

func TestProjectCopyRejectsUnsafeAndCollidingPaths(t *testing.T) {
	if e := projectCopyRelative("src/\xff.py"); e == nil {
		t.Fatal("Invalid UTF-8 filename would be normalized in JSON provenance")
	}
	cases := [][]string{
		{"../outside.py"}, {"/absolute.py"}, {"C:\\outside.py"}, {"a.py/../b.py"},
		{"NUL.py"}, {"COM1.py"}, {"COM¹.py"}, {"LPT².py"}, {"COM1 .py"}, {"src/thing.py:stream"},
		{"src/a.py "}, {"src/a.py."}, {".git/config.py"}, {"node_modules/pkg/a.py"},
		{"src/A.py", "src/a.py"}, {"Src/a.py", "src/b.py"}, {"thing.py", "thing.py/nested.py"},
		{"thing.py/nested.py", "thing.py"}, {"src/S.py", "src/ſ.py"}, {"src/σ.py", "src/ς.py"},
	}
	for _, names := range cases {
		t.Run(strings.Join(names, "_"), func(t *testing.T) {
			var entries []projectCopyFixtureEntry
			for _, name := range names {
				entries = append(entries, projectCopyFull(name, "whole text\n"))
			}
			r := projectCopyFixture(t, entries...)
			if _, e := planProjectCopy(r); e == nil {
				t.Fatalf("Unsafe paths accepted: %#v", names)
			}
			assertProjectCopyOriginalUntouched(t, r)
			assertNoProjectCopyStages(t, r)
		})
	}
}

func TestProjectCopyNeverReplacesExistingEmptyOrIncompleteDirectory(t *testing.T) {
	t.Run("existing-empty", func(t *testing.T) {
		r := projectCopyFixture(t, projectCopyFull("a.py", "whole text\n"))
		p, e := planProjectCopy(r)
		if e != nil {
			t.Fatal(e)
		}
		wrapper := filepath.Dir(p.Destination)
		if e = os.Mkdir(wrapper, 0700); e != nil {
			t.Fatal(e)
		}
		before, e := os.Stat(wrapper)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = createProjectCopy(context.Background(), p, true); e == nil {
			t.Fatal("An existing empty directory was replaced")
		}
		after, e := os.Stat(wrapper)
		if e != nil || !os.SameFile(before, after) {
			t.Fatal("Existing empty directory identity changed", e)
		}
		items, e := os.ReadDir(wrapper)
		if e != nil || len(items) != 0 {
			t.Fatal("Existing empty directory was written", e)
		}
		assertProjectCopyOriginalUntouched(t, r)
	})
	t.Run("failed-publication", func(t *testing.T) {
		r := projectCopyFixture(t, projectCopyFull("a.py", "whole text\n"))
		p, e := planProjectCopy(r)
		if e != nil {
			t.Fatal(e)
		}
		wrapper := filepath.Dir(p.Destination)
		// The missing staged tree forces failure after exclusive reservation.
		// Its marker and contents must remain, and normal creation must refuse it.
		if _, e = publishProjectCopy(context.Background(), t.TempDir(), wrapper, p, []byte("{}\n")); e == nil || !strings.Contains(e.Error(), "incomplete") {
			t.Fatal("Failed publication was not clearly reported as incomplete", e)
		}
		marker := filepath.Join(wrapper, projectCopyIncomplete)
		b, e := os.ReadFile(marker)
		if e != nil || string(b) != projectCopyIncompleteNotice {
			t.Fatal("Incomplete reservation lost its marker", e)
		}
		if _, e = createProjectCopy(context.Background(), p, true); e == nil {
			t.Fatal("An incomplete reservation was silently reused or merged")
		}
		if _, e = os.Stat(marker); e != nil {
			t.Fatal("Incomplete marker was removed by rejected retry", e)
		}
		assertProjectCopyOriginalUntouched(t, r)
		assertNoProjectCopyStages(t, r)
	})
}

func TestProjectCopyEligibilityAndDeclaredEncoding(t *testing.T) {
	for _, entry := range []projectCopyFixtureEntry{
		{"one.py", "Project NUL candidate", "Unverified reconstruction", "candidate"},
		{"one.py", "Decoded project text", "Encoding candidate", "inferred"},
		{"one.py", "Project fragments", "Surviving text fragments", "survived"},
		{"one.py", "Code block", "Exact string extraction", "recorded"},
		{"one.py", "Available project text", "Unverified reconstruction", "kind alone insufficient"},
		{"one.py", "Git file version", "Exact available snapshot", "wrong confidence"},
	} {
		r := projectCopyFixture(t, entry)
		if _, e := planProjectCopy(r); e == nil {
			t.Fatal("Ineligible artifact planned", entry)
		}
	}
	r := projectCopyFixture(t, projectCopyFixtureEntry{"one.py", "Decoded project text", "Decoded text", "print('converted')\n"})
	p, e := planProjectCopy(r)
	if e != nil || len(p.Entries) != 1 || !strings.Contains(strings.Join(p.Warnings, "\n"), "converted to UTF-8") || !strings.Contains(p.Entries[0].Note, "original file encoding") {
		t.Fatal("Declared encoding conversion missing qualification", p, e)
	}
	if _, e = createProjectCopy(context.Background(), p, true); e != nil {
		t.Fatal(e)
	}
	assertProjectCopyOriginalUntouched(t, r)
}

func TestProjectCopyRefusesChangedCopiesWithoutOverwrite(t *testing.T) {
	for _, mutation := range []string{"file", "missing", "extra-file", "extra-dir", "receipt", "wrapper-file"} {
		t.Run(mutation, func(t *testing.T) {
			r := projectCopyFixture(t, projectCopyFull("src/a.py", "print('original')\n"))
			p, e := planProjectCopy(r)
			if e != nil {
				t.Fatal(e)
			}
			folder, e := createProjectCopy(context.Background(), p, true)
			if e != nil {
				t.Fatal(e)
			}
			file := filepath.Join(folder, "src", "a.py")
			switch mutation {
			case "file":
				e = os.WriteFile(file, []byte("user edits must survive"), 0600)
			case "missing":
				e = os.Remove(file)
			case "extra-file":
				e = os.WriteFile(filepath.Join(folder, "user.txt"), []byte("keep"), 0600)
			case "extra-dir":
				e = os.Mkdir(filepath.Join(folder, "new"), 0700)
			case "receipt":
				e = os.WriteFile(filepath.Join(filepath.Dir(folder), "copy-manifest.json"), []byte("changed"), 0600)
			case "wrapper-file":
				e = os.WriteFile(filepath.Join(filepath.Dir(folder), "user.txt"), []byte("keep"), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = createProjectCopy(context.Background(), p, true); e == nil {
				t.Fatal("Changed project copy accepted")
			}
			if mutation == "file" {
				b, _ := os.ReadFile(file)
				if string(b) != "user edits must survive" {
					t.Fatal("Changed file overwritten")
				}
			}
			assertProjectCopyOriginalUntouched(t, r)
			assertNoProjectCopyStages(t, r)
		})
	}
}

func TestProjectCopyBindsPlanManifestAndArtifactBytes(t *testing.T) {
	for _, mutation := range []string{"plan-destination", "plan-entry", "plan-hash", "artifact", "manifest-json-equivalent", "manifest-source", "review-selection"} {
		t.Run(mutation, func(t *testing.T) {
			r := projectCopyFixture(t, projectCopyFull("a.py", "print('approved')\n"))
			p, e := planProjectCopy(r)
			if e != nil {
				t.Fatal(e)
			}
			originalDestination := p.Destination
			switch mutation {
			case "plan-destination":
				p.Destination = filepath.Join(r.Source, "files")
			case "plan-entry":
				p.Entries[0].Relative = "different.py"
			case "plan-hash":
				p.PlanHash = strings.Repeat("0", 64)
			case "artifact":
				e = os.WriteFile(filepath.Join(r.Folder, filepath.FromSlash(r.Artifacts[0].Path)), []byte("tampered"), 0600)
			case "manifest-json-equivalent":
				b, err := os.ReadFile(r.ManifestPath)
				if err != nil {
					t.Fatal(err)
				}
				e = os.WriteFile(r.ManifestPath, append(b, '\n'), 0600)
			case "manifest-source":
				b, err := os.ReadFile(r.ManifestPath)
				if err != nil {
					t.Fatal(err)
				}
				e = os.WriteFile(r.ManifestPath, bytes.ReplaceAll(b, []byte("Exact available snapshot"), []byte("Unverified reconstruction")), 0600)
			case "review-selection":
				r.Artifacts[0].OriginalPath = "different.py"
				if _, e = planProjectCopy(r); e == nil {
					t.Fatal("Saved export no longer matches review, but plan was accepted")
				}
				assertProjectCopyOriginalUntouched(t, r)
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = createProjectCopy(context.Background(), p, true); e == nil {
				t.Fatal("Changed input or plan accepted")
			}
			if _, e = os.Lstat(filepath.Dir(originalDestination)); !os.IsNotExist(e) {
				t.Fatal("Changed input created a permanent project copy")
			}
			assertProjectCopyOriginalUntouched(t, r)
			assertNoProjectCopyStages(t, r)
		})
	}
}

func TestProjectCopyCancellationAndDeletedOriginal(t *testing.T) {
	r := projectCopyFixture(t, projectCopyFull("a.py", "whole text\n"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := planProjectCopyContext(ctx, r); !errors.Is(e, context.Canceled) {
		t.Fatal("Plan cancellation lost", e)
	}
	p, e := planProjectCopy(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = createProjectCopy(ctx, p, true); !errors.Is(e, context.Canceled) {
		t.Fatal("Copy cancellation lost", e)
	}
	if _, e = os.Lstat(filepath.Dir(p.Destination)); !os.IsNotExist(e) {
		t.Fatal("Cancelled operation created output")
	}
	assertProjectCopyOriginalUntouched(t, r)
	if e = os.RemoveAll(r.Source); e != nil {
		t.Fatal(e)
	}
	if _, e = createProjectCopy(context.Background(), p, true); e != nil {
		t.Fatal("A verified saved export should remain usable after original project is gone", e)
	}
	if _, e = os.Stat(r.Source); !os.IsNotExist(e) {
		t.Fatal("Original source was recreated")
	}
	assertNoProjectCopyStages(t, r)
}

func TestProjectCopyRefusesLinkedArtifactsManifestsAndDestinations(t *testing.T) {
	for _, which := range []string{"artifact", "manifest", "destination", "copied-file"} {
		t.Run(which, func(t *testing.T) {
			r := projectCopyFixture(t, projectCopyFull("a.py", "whole text\n"))
			p, e := planProjectCopy(r)
			if e != nil {
				t.Fatal(e)
			}
			target := t.TempDir()
			targetFile := filepath.Join(target, "target.txt")
			if e = os.WriteFile(targetFile, []byte("whole text\n"), 0600); e != nil {
				t.Fatal(e)
			}
			link, linkTarget := "", targetFile
			switch which {
			case "artifact":
				link = filepath.Join(r.Folder, filepath.FromSlash(r.Artifacts[0].Path))
			case "manifest":
				link = r.ManifestPath
				b, _ := os.ReadFile(link)
				if e = os.WriteFile(targetFile, b, 0600); e != nil {
					t.Fatal(e)
				}
			case "destination":
				link, linkTarget = filepath.Dir(p.Destination), target
			case "copied-file":
				folder, e := createProjectCopy(context.Background(), p, true)
				if e != nil {
					t.Fatal(e)
				}
				link = filepath.Join(folder, "a.py")
			}
			if which != "destination" {
				if e = os.Remove(link); e != nil {
					t.Fatal(e)
				}
			}
			if e = os.Symlink(linkTarget, link); e != nil {
				t.Skip("Symlink not available", e)
			}
			if _, e = createProjectCopy(context.Background(), p, true); e == nil {
				t.Fatal("Linked path accepted", which)
			}
			if which == "destination" {
				list, _ := os.ReadDir(target)
				if len(list) != 1 || list[0].Name() != "target.txt" {
					t.Fatal("Linked destination was written")
				}
			}
			assertProjectCopyOriginalUntouched(t, r)
			assertNoProjectCopyStages(t, r)
		})
	}
}

func TestProjectCopyFromRealProjectExport(t *testing.T) {
	source, out := t.TempDir(), t.TempDir()
	files := map[string][]byte{
		"main.py":            []byte("print('available')\n"),
		"copy-manifest.json": []byte("{\"projectOwned\":true}\n"),
		"main.py.bak":        []byte("print('backup')\n"),
		"broken.py":          []byte("pri\x00nt('candidate is not a whole source')\n"),
	}
	for rel, data := range files {
		if e := os.WriteFile(filepath.Join(source, rel), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	r, e := projectSalvage(context.Background(), source, out, ProjectSalvageOptions{IncludeGit: false}, nil)
	if e != nil {
		t.Fatal(e)
	}
	p, e := planProjectCopy(r)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Entries) != 3 {
		t.Fatalf("Expected 3 intact source files, got %#v", p.Entries)
	}
	tree, e := createProjectCopy(context.Background(), p, true)
	if e != nil {
		t.Fatal(e)
	}
	for rel, want := range files {
		original, e := os.ReadFile(filepath.Join(source, rel))
		if e != nil || !bytes.Equal(original, want) {
			t.Fatal("Project export or assembly changed source bytes", rel, e)
		}
		if rel == "broken.py" {
			if _, e = os.Stat(filepath.Join(tree, rel)); !os.IsNotExist(e) {
				t.Fatal("NUL-removal candidate became a project file")
			}
			continue
		}
		got, e := os.ReadFile(filepath.Join(tree, rel))
		if e != nil || !bytes.Equal(got, want) {
			t.Fatal("Whole project file did not survive assembly", rel, e)
		}
	}
	receipt, e := os.ReadFile(filepath.Join(filepath.Dir(tree), "copy-manifest.json"))
	if e != nil || bytes.Equal(receipt, files["copy-manifest.json"]) {
		t.Fatal("App receipt collided with a project-owned filename")
	}
}
