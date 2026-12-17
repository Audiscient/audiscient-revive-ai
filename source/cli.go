package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
)

func runCLI(args []string) int {
	fs := flag.NewFlagSet(productName, flag.ContinueOnError)
	root := fs.String("root", "", "Explicit Codex data directory")
	deep := fs.Bool("deep", false, "Discover on accessible volumes (directory metadata only)")
	search := fs.String("search", "", "Search under this directory")
	out := fs.String("backup", "", "Existing external destination for rolling backups")
	issues := fs.Bool("issues-only", false, "Preserve only damaged state and recover intact records")
	yes := fs.Bool("confirm-backup", false, "Explicitly authorize external backup writes")
	list := fs.Bool("discover", false, "List discovered candidates only")
	jsonOut := fs.Bool("json", false, "Emit JSON")
	mode := fs.String("mode", "scan", "check-files, backup-chats, backup-files, repair-copy, prepare-repairs, export-all, export-chats, scan, find-chats, transcript, deep-salvage, or project-files")
	query := fs.String("query", "", "Find a phrase in messages, project path, session ID, title or filename")
	activeOnly := fs.Bool("active-only", false, "Skip archived sessions in find-chats")
	expect := fs.String("expect-sha256", "", "Require an exact source SHA-256 for transcript or repair-copy")
	file := fs.String("file", "", "Absolute input for repair-copy, or relative session filename for other modes")
	project := fs.String("project", "", "Explicit project directory for external file recovery")
	export := fs.String("output", "", "Existing external folder for salvage exports")
	confirmExport := fs.Bool("confirm-export", false, "Authorize external salvage exports; never live changes")
	gitHistory := fs.Bool("git-history", true, "Include local Git source versions in project mode")
	historyCommits := fs.Int("history-commits", 10, "Recent local Git commits to inspect (1-20)")
	makeProjectCopy := fs.Bool("create-project-copy", false, "Explicitly approve a new separate whole-file project copy after project export; never overwrites the source")
	if fs.Parse(args) != nil {
		return 2
	}
	if *makeProjectCopy && *mode != "project-files" {
		fmt.Fprintln(os.Stderr, "-create-project-copy is available only with -mode project-files.")
		return 2
	}
	if (*query != "" || *activeOnly) && *mode != "find-chats" || *expect != "" && *mode != "transcript" && *mode != "repair-copy" {
		fmt.Fprintln(os.Stderr, "Use -query and -active-only with find-chats, and -expect-sha256 with transcript or repair-copy.")
		return 2
	}
	switch *mode {
	case "repair-copy":
		if *file == "" || !filepath.IsAbs(*file) || *export == "" || !*confirmExport || *root != "" || *out != "" || *yes || *list || *deep || *project != "" || *issues || *search != "" {
			fmt.Fprintln(os.Stderr, "Use -mode repair-copy -file ABSOLUTE_PATH -output FOLDER -confirm-export. No live target is used.")
			return 2
		}
		input, err := pickedCopy(*file, *expect)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		c, err := repairCopies(ctx, "", *export, []copyInput{input}, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if *jsonOut {
			if err = json.NewEncoder(os.Stdout).Encode(c); err != nil {
				return 1
			}
		} else {
			for _, item := range c.Files {
				fmt.Println(item.State + "    " + item.Note)
			}
			fmt.Println("Report and copies    " + c.Folder)
		}
		if len(c.Files) != 1 || c.Files[0].State == "Skipped" {
			return 1
		}
		return 0
	case "check-files", "backup-chats", "backup-files", "prepare-repairs", allChatMode, fullMode:
		if *root == "" || *file != "" || *out != "" || *yes || (*mode == "check-files" && (*confirmExport || *export != "")) || (*mode != "check-files" && (!*confirmExport || *export == "")) {
			fmt.Fprintln(os.Stderr, "Choose -root. For backups or preparation only, supply -output and -confirm-export.")
			return 2
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		var result any
		var err error
		if *mode == allChatMode {
			result, err = exportResults(ctx, exportRequest{Mode: *mode, Root: *root, Out: *export}, nil)
		} else if *mode == "backup-chats" {
			result, err = saveAllChats(ctx, *root, *export, nil)
		} else {
			var s ScanResult
			s, err = checkFiles(ctx, *root, nil)
			if err == nil {
				switch *mode {
				case fullMode:
					result, err = exportResults(ctx, exportRequest{Mode: *mode, Root: *root, Out: *export, Scan: s}, nil)
				case "check-files":
					if !*jsonOut {
						for _, f := range s.Findings {
							fmt.Printf("[%s] %s  %s\n  %s\n", fileLabel(f), f.Kind, f.Relative, f.Detail)
						}
						for _, w := range s.Warnings {
							fmt.Fprintln(os.Stderr, w)
						}
						return 0
					}
					result = s
				case "backup-files":
					result, err = saveSnapshot(ctx, s, *export, false, nil)
				case "prepare-repairs":
					result, err = prepareBatch(ctx, s, *export, nil)
				}
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		enc := json.NewEncoder(os.Stdout)
		if !*jsonOut {
			enc.SetIndent("", "  ")
		}
		if err = enc.Encode(result); err != nil {
			return 1
		}
		return 0
	}
	if *mode == "find-chats" {
		if *root == "" || *file != "" || *out != "" || *export != "" || *confirmExport || *yes {
			fmt.Fprintln(os.Stderr, "find-chats is read-only. Select a -root folder and optionally use -query and -active-only.")
			return 2
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		r, e := findChats(ctx, *root, *query, !*activeOnly, nil)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
		if *jsonOut {
			if e = json.NewEncoder(os.Stdout).Encode(r); e != nil {
				return 1
			}
		} else {
			fmt.Println(r.summaryFor(false))
			for _, h := range r.Rows {
				fmt.Printf("[%s] %s | %d messages | %s\n  %s\n  %s\n", h.Source, h.Title, h.Messages, h.Relative, h.Snippet, h.SHA256)
				if h.Health != "" {
					fmt.Println("  " + h.Health + "   " + h.Evidence)
				}
				if h.Issue != "" {
					fmt.Println("  Review:", h.Issue)
				}
			}
			for _, n := range r.Notes {
				fmt.Fprintln(os.Stderr, "Review:", n)
			}
		}
		return 0
	}
	if *mode != "scan" {
		if *mode != "deep-salvage" && *mode != "project-files" && *mode != "transcript" {
			fmt.Fprintln(os.Stderr, "Unknown mode. Choose scan, find-chats, transcript, deep-salvage, or project-files.")
			return 2
		}
		if !*confirmExport || *export == "" {
			fmt.Fprintln(os.Stderr, "Salvage exports require an existing -output folder and -confirm-export. No source files are modified.")
			return 2
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		var r SalvageResult
		var err error
		if *mode == "transcript" {
			if *root == "" || *file == "" {
				fmt.Fprintln(os.Stderr, "Transcript requires -root and a relative rollout -file.")
				return 2
			}
			r, err = exportTranscript(ctx, *root, filepath.FromSlash(*file), *export, *expect, nil)
		} else if *mode == "deep-salvage" {
			if *root == "" || *file == "" {
				fmt.Fprintln(os.Stderr, "Deep salvage requires -root and an allowlisted relative -file path.")
				return 2
			}
			r, err = deepSalvage(ctx, *root, filepath.FromSlash(*file), *export, nil)
		} else {
			if *project == "" {
				fmt.Fprintln(os.Stderr, "Project Files mode requires an explicitly chosen -project directory.")
				return 2
			}
			r, err = projectSalvage(ctx, *project, *export, ProjectSalvageOptions{IncludeGit: *gitHistory, HistoryCommits: *historyCommits}, nil)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
		copyFolder := ""
		if *makeProjectCopy {
			plan, e := planProjectCopyContext(ctx, r)
			if e == nil {
				copyFolder, e = createProjectCopy(ctx, plan, true)
			}
			if e != nil {
				fmt.Fprintln(os.Stderr, "Export saved at", r.Folder, "but project copy was not created:", e)
				return 1
			}
		}
		if *jsonOut && *makeProjectCopy {
			b, _ := json.MarshalIndent(struct {
				Export      SalvageResult `json:"export"`
				ProjectCopy string        `json:"project_copy"`
			}{r, copyFolder}, "", "  ")
			fmt.Println(string(b))
		} else if *jsonOut {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Println(string(b))
		} else {
			fmt.Println(productName, version, "|", r.Mode)
			for _, s := range r.Summary {
				fmt.Println(s)
			}
			for _, s := range r.Warnings {
				fmt.Println("Review:", s)
			}
			fmt.Println("Review report:", r.ReportPath)
			fmt.Println("Exports:", r.Folder)
			if copyFolder != "" {
				fmt.Println("Separate project copy:", copyFolder)
			}
			fmt.Println("Original source unchanged. Salvage exports are not automatically installed.")
		}
		return 0
	}
	if *out != "" && !*yes {
		fmt.Fprintln(os.Stderr, "Backup writes require -confirm-backup. No writes made.")
		return 2
	}
	var roots []string
	if *root != "" {
		roots = []string{*root}
	} else {
		var extra []string
		if *search != "" {
			extra = []string{*search}
		}
		d := discover(*deep, extra, nil)
		roots = d.Roots
		if *list || len(roots) != 1 {
			b, _ := json.MarshalIndent(d, "", "  ")
			fmt.Println(string(b))
			if *list {
				return 0
			}
			fmt.Fprintln(os.Stderr, "Select one candidate with -root, or use -deep for a full-drive search; no live files touched.")
			return 2
		}
	}
	if *list {
		for _, r := range roots {
			fmt.Println(r)
		}
		return 0
	}
	s, e := scan(roots[0], nil)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	if *jsonOut {
		b, _ := json.MarshalIndent(s, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Printf("%s %s | %s\n", productName, version, s.Root)
		for _, f := range s.Findings {
			fmt.Printf("%-14s %s | %s | %s | zero bytes %d | decoded NUL %d | whitespace %d | valid %d / invalid %d\n", f.Status, filepath.Join(s.Root, f.Relative), f.Encoding, f.Pattern, f.ZeroBytes, f.Diagnostics.TextNUL, f.Diagnostics.Whitespace, f.Valid, f.Invalid)
			if f.Status != healthy {
				fmt.Println("  " + f.Detail)
			}
		}
		for _, w := range s.Warnings {
			fmt.Fprintln(os.Stderr, w)
		}
	}
	if *out != "" {
		p, e := preserve(s, *out, !*issues, nil)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			return 1
		}
		if *jsonOut {
			b, _ := json.MarshalIndent(p, "", "  ")
			fmt.Fprintln(os.Stderr, string(b))
		} else {
			for _, ent := range p.Entries {
				fmt.Printf("%s: %s %s\n", ent.Relative, ent.Note, ent.Error)
			}
			fmt.Println("Store:", p.Folder)
		}
		if p.Errors > 0 {
			return 1
		}
	}
	return 0
}
