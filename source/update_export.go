package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

// Limit ChatGPT checks to the export the user opened in this window and the
// local copies already produced from it. No account or browser data is read.
type exportCheck struct {
	PathKey                                string
	IndexMark                              *indexMark
	Reused                                 bool `json:"-"`
	Name, Status, Reason, Expected, Actual string
	Size                                   int64
}

func (p *updatePlan) exportSummary() string {
	if p == nil || len(p.Export) == 0 {
		return ""
	}
	review, reused := 0, 0
	for _, x := range p.Export {
		if x.Reused {
			reused++
		}
		if x.Status != "Verified" {
			review++
		}
	}
	return fmt.Sprintf("ChatGPT export    %d checked, %d indexed, %d to review.", len(p.Export)-reused, reused, review)
}
func (p *updatePlan) checkExport(ctx context.Context, g *gptLibrary, progress func(string, int, int), caches ...*scanIndex) error {
	ix := firstIndex(caches)
	if g == nil {
		p.Export = nil
		return nil
	}
	type target struct {
		name, path, expected string
		incomplete           bool
	}
	paths := []target{
		{"Original download", g.Input, g.InputSHA256, !g.Chats.Complete},
		{"Saved export", g.Backup, g.InputSHA256, !g.Chats.Complete},
		{"All-chats.csv", filepath.Join(g.Chats.Root, "All-chats.csv"), g.CSVHash, !g.Chats.Complete},
	}
	for _, h := range g.Chats.Rows {
		if filepath.IsLocal(h.Relative) && filepath.Ext(h.Relative) == ".txt" {
			paths = append(paths, target{h.Relative, filepath.Join(g.Chats.Root, h.Relative), h.SHA256, h.Gaps > 0})
		}
	}
	p.Export = nil
	for i, item := range paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if progress != nil {
			progress("Checking local ChatGPT export", i+1, len(paths))
		}
		// Only use files named by this open import. The index contains no
		// paths to follow and cannot supply a replacement source.
		key := hash([]byte(rootKey(item.path) + "\n" + item.name))
		stamp, can := exportStamp(item.path)
		if ix != nil && !ix.force && can && !item.incomplete {
			stored := ix.exports[key]
			if stored.Name == item.name && stored.IndexMark != nil && !stored.IndexMark.CheckedUTC.IsZero() && stored.IndexMark.Stamp == stamp && stored.Status == "Verified" && stored.Actual != "" && stored.Actual == item.expected && stored.Expected == item.expected && stored.Size == stamp.Bytes {
				stored.Reused = true
				p.Export = append(p.Export, stored)
				continue
			}
		}
		sha, n, e := digestSalvagePath(ctx, item.path)
		r := exportCheck{PathKey: key, IndexMark: &indexMark{CheckedUTC: time.Now().UTC()}, Name: item.name, Size: n, Actual: sha, Expected: item.expected, Status: "Verified", Reason: "Matches the saved import digest. Checked separately from Codex."}
		if can {
			if after, stable := exportStamp(item.path); stable && after == stamp && n == stamp.Bytes {
				r.IndexMark.Stamp = stamp
			} else {
				r.Status = skipCheck
				r.Reason = "Changed while checking. Reopen the export."
			}
		}
		if e != nil || sha == "" || sha != item.expected {
			r.Status = skipCheck
			r.Reason = "Unavailable or changed since import. Reopen the export to verify."
		} else if item.incomplete {
			r.Status = skipCheck
			r.Reason = "Bytes match but the import contained gaps or unsupported content."
		}
		p.Export = append(p.Export, r)
	}
	return ctx.Err()
}
func exportStamp(path string) (fileStamp, bool) {
	if _, e := safeExisting(path, false); e != nil {
		return fileStamp{}, false
	}
	return indexIdentity(path)
}

// Refresh metadata for an already open ChatGPT export during a backup.
// The export itself stays separate and never enters the Current folder.
func (p *updatePlan) exportIndex() *scanIndex {
	ix := &scanIndex{exports: make(map[string]exportCheck)}
	for _, g := range p.Export {
		ix.exports[g.PathKey] = g
	}
	return ix
}
func scanDesktop(ctx context.Context, s ScanResult, out, cp string, auto bool, g *gptLibrary, progress func(string, int, int), caches ...*scanIndex) (earlierResults, error) {
	ix := firstIndex(caches)
	result, err := scanBoth(ctx, s, out, cp, auto, progress, ix)
	if err == nil && result.Plan != nil && result.Checked == 0 && (auto || cp != "") && result.Plan.Backup.Root == "" {
		more, e := bestBackups(ctx, s.Root, out, cp, s, repairBatch{}, progress)
		if e != nil {
			return earlierResults{}, e
		}
		result.Items, result.Checked, result.Found = more.Items, more.Checked, more.Found
	}
	if err == nil {
		err = verifySuspects(ctx, s, &result, progress)
	}
	if err == nil && result.Plan != nil {
		err = result.Plan.checkExport(ctx, g, progress, ix)
	}
	if err == nil && result.Plan != nil {
		p := result.Plan
		// The offline check can downgrade a tentative result. Do not leave
		// the comparison or saved index advertising the old status.
		for _, f := range s.Findings {
			k := rootKey(f.Relative)
			if i, ok := p.Index[k]; ok && p.Entries[i].Live.Status != f.Status {
				r := &p.Entries[i]
				r.Live = f
				r.Decision, r.Why = decideUpdate(ctx, s.Root, p.Backup.Root, *r, r.Conflict)
				delete(result.Items, f.Relative)
			}
		}
		p.recount()
		result.Found = countMatches(result.Items)
		ix.save(ctx, p)
		err = ctx.Err()
	}
	return result, err
}
