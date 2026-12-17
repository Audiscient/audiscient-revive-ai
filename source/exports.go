package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	saveReportMode = "save"
	allChatMode    = "export-chats"
	fullMode       = "export-all"
	checkCSV       = "export-checks"
	repairCSV      = "export-repairs"
)

type exportRequest struct {
	BackupReport    bool
	Mode, Root, Out string
	Scan            ScanResult
	Batch           repairBatch
	Additional      []SalvageResult
	GPT             *gptLibrary
}
type exportReceipt struct {
	Folder                            string
	Created                           time.Time
	Sessions, Messages, Gaps, Skipped int
	Notes                             []string
	SHA256                            map[string]string
}

func (r *exportReceipt) note(msg string) {
	if len(r.Notes) < 100 {
		r.Notes = append(r.Notes, msg)
	}
}
func csvSafe(s string) string {
	// Spreadsheet programs may execute formulas even in quoted CSV fields.
	// The reading copies are unchanged. Only CSV cells get this prefix.
	s = strings.ReplaceAll(s, "\x00", "␀")
	t := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf) })
	if len(t) > 0 && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + s
	}
	return s
}

type csvRow func(...string) error

func createCSV(ctx context.Context, dir, name string, write func(csvRow) error) error {
	p := filepath.Join(dir, name)
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write([]byte{0xef, 0xbb, 0xbf}); e != nil {
		f.Close()
		return e
	}
	w := csv.NewWriter(f)
	row := func(s ...string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for i := range s {
			s[i] = csvSafe(s[i])
		}
		return w.Write(s)
	}
	e = write(row)
	w.Flush()
	if e == nil {
		e = w.Error()
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	return e
}

func chatHeader(write csvRow) error {
	return write("Session ID", "Title", "Location", "File", "Project", "Modified UTC", "Source SHA-256", "Read status", "Line", "Timestamp UTC", "Role", "Text")
}
func chatRows(ctx context.Context, root string, r *exportReceipt, write csvRow, progress func(string, int, int)) error {
	if e := chatHeader(write); e != nil {
		return e
	}
	titles, e := chatIndex(ctx, root)
	if e != nil {
		r.note("Title index: " + e.Error())
	}
	files, warnings := enumerateContext(ctx, root)
	for _, msg := range warnings {
		r.note(msg)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	logs := files[:0]
	for _, rel := range files {
		if classify(rel) == "ROLLOUT" {
			logs = append(logs, rel)
		}
	}
	if len(logs) == 0 {
		r.note("No local chat files found.")
	}
	// Read the session summary first for per-row metadata. The second pass
	// streams messages rather than accumulating an unbounded transcript.
	for i, rel := range logs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if progress != nil {
			progress(filepath.Base(rel), i+1, len(logs))
		}
		first, err := readLocalChat(ctx, root, rel, "", false, chatDecodedMax)
		h := first.hit
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.Skipped++
			r.note(rel + " - " + err.Error())
			if e = write(sessionID(filepath.Base(rel)), filepath.Base(rel), h.Source, rel, "", "", "", "Skipped", "", "", "notice", err.Error()); e != nil {
				return e
			}
			continue
		}
		if t := titles[strings.ToLower(h.ID)]; t != "" {
			h.Title = t
		}
		status := "Read"
		if h.Issue != "" {
			status = "Partial"
			r.note(rel + " - " + h.Issue)
		}
		send := func(line, ts, role, body string) error {
			return write(h.ID, h.Title, h.Source, h.Relative, h.Project, h.Modified, h.SHA256, status, line, ts, role, body)
		}
		next, err := walkChat(ctx, root, rel, "", false, chatDecodedMax, func(m ChatLine) error {
			if m.Role == "gap" {
				r.Gaps++
			} else {
				r.Messages++
			}
			return send(strconv.Itoa(m.Line), m.Time, m.Role, m.Text)
		})
		if err != nil {
			return fmt.Errorf("Could not finish %s: %w", rel, err)
		}
		if h.SHA256 != next.hit.SHA256 || h.Modified != next.hit.Modified || h.Issue != next.hit.Issue || h.Messages != next.hit.Messages || h.Gaps != next.hit.Gaps {
			return fmt.Errorf("%s changed during export. Retry when it is idle", rel)
		}
		if h.Issue != "" {
			if e = send("", "", "notice", h.Issue); e != nil {
				return e
			}
		} else if h.Messages == 0 {
			if e = send("", "", "notice", "No recognized messages"); e != nil {
				return e
			}
		}
		r.Sessions++
	}
	return ctx.Err()
}

func scanRows(s ScanResult, write csvRow) error {
	if e := write("File", "Format", "Status", "Size in bytes", "Modified UTC", "Parsed records", "Rejected records", "Zero bytes", "SHA-256", "Details"); e != nil {
		return e
	}
	for _, f := range s.Findings {
		modified := ""
		if !f.Modified.IsZero() {
			modified = f.Modified.UTC().Format(time.RFC3339Nano)
		}
		detail := f.Detail
		if f.JSON != nil {
			detail += "\r\n" + f.JSON.summary()
		}
		if e := write(f.Relative, f.Kind, fileLabel(f), strconv.FormatInt(f.Size, 10), modified, strconv.Itoa(f.Valid), strconv.Itoa(f.Invalid), strconv.Itoa(f.ZeroBytes), f.SHA256, detail); e != nil {
			return e
		}
	}
	for _, warning := range s.Warnings {
		if e := write("", "", "Not checked", "", "", "", "", "", "", warning); e != nil {
			return e
		}
	}
	return nil
}
func repairRows(b repairBatch, write csvRow) error {
	if e := write("File", "Format", "Status", "Selected", "Omitted records", "Original SHA-256", "Repair SHA-256", "Earlier copy", "Saved original", "Duplicates cleaned", "Details", "Outside Codex", "Safety folder", "Decoded repair SHA-256"); e != nil {
		return e
	}
	for _, f := range b.Items {
		original := ""
		if f.OriginalSaved {
			original = b.original(f)
		}
		if e := write(f.Name, f.Kind, f.State, strconv.FormatBool(f.Selected), strconv.Itoa(f.Lost), f.OldHash, f.NewHash, f.FromBackup, original, strconv.FormatBool(f.Cleaned), f.Note, strconv.FormatBool(f.Held), b.Safety, f.DecodedSHA256); e != nil {
			return e
		}
	}
	return nil
}

func mergedChats(ctx context.Context, a exportRequest, root string, r *exportReceipt, write csvRow, progress func(string, int, int)) error {
	if root == "" {
		if err := chatHeader(write); err != nil {
			return err
		}
	} else if err := chatRows(ctx, root, r, write, progress); err != nil {
		return err
	}
	if b := a.Batch; b.heldCount() > 0 && b.Safety != "" {
		// Add originals still outside Codex, restricted to this batch.
		held := map[string]string{}
		for _, item := range b.Items {
			if item.Held && item.Kind == "ROLLOUT" {
				held[item.Name] = item.OldHash
			}
		}
		if len(held) > 0 {
			var extra exportReceipt
			err := chatRows(ctx, b.Safety, &extra, func(row ...string) error {
				if len(row) != 12 || row[0] == "Session ID" && row[1] == "Title" {
					return nil
				}
				digest, ok := held[row[3]]
				if !ok {
					return nil
				}
				if digest != row[6] {
					return errors.New("A session in Safety changed. Check the original")
				}
				row[2] = "In Safety"
				row[3] = filepath.Join(b.Safety, row[3])
				return write(row...)
			}, progress)
			if err != nil {
				return err
			}
			r.Sessions += extra.Sessions
			r.Messages += extra.Messages
			r.Gaps += extra.Gaps
			r.Skipped += extra.Skipped
			r.note("Includes sessions held in Safety for the active recovery.")
		}
	}
	if g := a.GPT; g != nil {
		path := filepath.Join(g.Chats.Root, "All-chats.csv")
		d, _, e := digestSalvagePath(ctx, path)
		if e != nil || d != g.CSVHash {
			return errors.New("ChatGPT CSV changed. Open the export again")
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		input := csv.NewReader(f)
		input.FieldsPerRecord = 12
		if _, e = input.Read(); e != nil {
			return e
		}
		for {
			row, e := input.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
			row[3] = filepath.Join(g.Chats.Root, row[3])
			if e = write(row...); e != nil {
				return e
			}
		}
		d, _, e = digestSalvagePath(ctx, path)
		if e != nil || d != g.CSVHash {
			return errors.New("ChatGPT CSV changed while being read")
		}
		r.Sessions += len(g.Chats.Rows)
		r.Messages += g.Messages
		r.Skipped += g.Chats.Skipped
		for _, h := range g.Chats.Rows {
			r.Gaps += h.Gaps
		}
		r.note("Includes the last ChatGPT export opened in this window. See ChatGPT-report.json for gaps and skipped records.")
	}
	return nil
}
func exportResults(ctx context.Context, a exportRequest, progress func(string, int, int)) (exportReceipt, error) {
	r := exportReceipt{Created: time.Now(), SHA256: map[string]string{}}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	source := a.Root
	if a.BackupReport {
		cp := protectedCopy.Load()
		if cp == nil || *cp != a.Scan.Root || (a.Mode != saveReportMode && a.Mode != checkCSV) || a.Batch.Root != "" || len(a.Additional) > 0 {
			return r, errors.New("Choose the backup again before exporting this check")
		}
		source = a.Scan.Root
	}
	root, e := safeRoot(source)
	guard := root
	if a.BackupReport {
		if e != nil {
			return r, e
		}
		guard = a.Root
		if err := checkSeparation(guard, a.Out, root); err != nil {
			return r, err
		}
	}
	if e != nil {
		// ChatGPT users may have no local Codex installation. A missing
		// optional folder is different from a blocked or reparse path.
		if (!os.IsNotExist(e) && a.Root != "") || a.Scan.Root != "" || a.Batch.Root != "" || (a.GPT == nil && len(a.Additional) == 0) {
			return r, e
		}
		root = ""
		if a.Root != "" {
			guard, e = canonical(a.Root)
		} else if a.GPT != nil {
			guard, e = safeRoot(a.GPT.Chats.Root)
		} else {
			guard, e = safeRoot(a.Additional[0].Source)
		}
		if e != nil {
			return r, e
		}
		r.note("No Codex folder was available. Only the other selected local sources are included.")
	}
	dest, e := safeOutput(a.Out, guard)
	if e != nil {
		return r, e
	}
	if a.Scan.Root != "" && rootKey(a.Scan.Root) != rootKey(root) || a.Batch.Root != "" && rootKey(a.Batch.Root) != rootKey(root) {
		return r, errors.New("The results are for another folder. Run a new check")
	}
	if a.Mode == checkCSV && a.Scan.Root == "" {
		return r, errors.New("Check files before exporting scan results")
	}
	if a.Mode == repairCSV && len(a.Batch.Items) == 0 {
		return r, errors.New("Prepare repairs before exporting repair results")
	}
	if a.Mode == saveReportMode && a.Scan.Root == "" && len(a.Batch.Items) == 0 && len(a.Additional) == 0 {
		return r, errors.New("No completed reports to save")
	}
	for _, extra := range a.Additional {
		if extra.Mode == "project-files" && extra.Source != "" && within(dest, extra.Source) {
			return r, errors.New("Choose a save folder outside the project")
		}
	}
	stage, e := os.MkdirTemp(dest, ".codex-export-")
	if e != nil {
		return r, e
	}
	defer os.RemoveAll(stage)
	label := "Reports"
	if a.Mode == allChatMode || a.Mode == fullMode {
		label = "Chats"
		if a.Mode == fullMode {
			label = "Full"
		}
		e = createCSV(ctx, stage, "All-chats.csv", func(write csvRow) error { return mergedChats(ctx, a, root, &r, write, progress) })
		if e != nil {
			return r, e
		}
		if r.Sessions+r.Skipped == 0 && a.Mode == allChatMode {
			return r, errors.New("No local sessions found. Choose the folder containing sessions or archived_sessions")
		}
	}
	if (a.Mode == checkCSV || a.Mode == fullMode) && a.Scan.Root != "" {
		if e = createCSV(ctx, stage, "File-checks.csv", func(w csvRow) error { return scanRows(a.Scan, w) }); e != nil {
			return r, e
		}
	}
	if (a.Mode == repairCSV || a.Mode == fullMode) && len(a.Batch.Items) > 0 {
		if e = createCSV(ctx, stage, "Repairs.csv", func(w csvRow) error { return repairRows(a.Batch, w) }); e != nil {
			return r, e
		}
	}
	if a.Mode == fullMode || a.Mode == saveReportMode {
		report := struct {
			Version      string
			Created      time.Time
			Scan         ScanResult
			Recovery     repairBatch
			OtherReports []SalvageResult
		}{version, r.Created, a.Scan, a.Batch, a.Additional}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return r, err
		}
		if e = verifiedWrite(filepath.Join(stage, "Report.json"), append(data, '\n')); e != nil {
			return r, e
		}
		if a.Mode == fullMode && len(a.Additional) > 0 {
			e = createCSV(ctx, stage, "Salvage-and-projects.csv", func(w csvRow) error {
				if err := w("Tool", "Source", "Export folder", "File", "Type", "Original path", "Size", "SHA-256"); err != nil {
					return err
				}
				for _, result := range a.Additional {
					for _, item := range result.Artifacts {
						if err := w(result.Mode, result.Source, result.Folder, item.Path, item.Kind, item.OriginalPath, strconv.FormatInt(item.Bytes, 10), item.SHA256); err != nil {
							return err
						}
					}
				}
				return nil
			})
			if e != nil {
				return r, e
			}
		}
	}
	files, e := os.ReadDir(stage)
	if e != nil {
		return r, e
	}
	if len(files) == 0 {
		return r, errors.New("No export selected")
	}
	for _, file := range files {
		digest, _, err := digestSalvagePath(ctx, filepath.Join(stage, file.Name()))
		if err != nil {
			return r, err
		}
		r.SHA256[file.Name()] = digest
	}
	r.Folder = filepath.Join(dest, "CodexRecovery-"+label+"-"+r.Created.Format("20060102-150405")+"-"+strings.TrimPrefix(filepath.Base(stage), ".codex-export-"))
	if e = jsonNew(filepath.Join(stage, "Export-summary.json"), r); e != nil {
		return r, e
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if _, err := os.Lstat(r.Folder); !os.IsNotExist(err) {
		return r, errors.New("Choose a fresh export destination")
	}
	if e = os.Rename(stage, r.Folder); e != nil {
		return r, e
	}
	return r, nil
}
