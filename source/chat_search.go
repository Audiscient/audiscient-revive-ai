package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ChatResults struct {
	Root     string    `json:"root"`
	Scanned  int       `json:"files_checked"`
	Partial  int       `json:"files_with_gaps"`
	Skipped  int       `json:"skipped"`
	Complete bool      `json:"scan_complete"`
	Notes    []string  `json:"notes,omitempty"`
	Rows     []ChatHit `json:"results"`
}

func (s *ChatResults) warn(msg string) {
	s.Complete = false
	if len(s.Notes) < 20 {
		s.Notes = append(s.Notes, chatShort(msg, 370))
	}
}

type chatCandidate struct {
	rel string
	mod time.Time
}

const chatMaxFiles = 12000
const chatMaxResults = 5000
const chatScanBytes = int64(32) << 30

func findChats(ctx context.Context, root, query string, includeArchive bool, progress func(string, int, int)) (ChatResults, error) {
	res := ChatResults{Complete: true, Rows: []ChatHit{}}
	query = strings.ToLower(strings.TrimSpace(query))
	if len(query) > 512 {
		return res, errors.New("Use a shorter search phrase (512 UTF-8 bytes maximum)")
	}
	if e := ctx.Err(); e != nil {
		return res, e
	}
	root, e := safeRoot(root)
	if e != nil {
		return res, e
	}
	res.Root = root
	files, warnings := enumerateContext(ctx, root)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	for _, w := range warnings {
		res.warn(w)
	}
	titles, err := chatIndex(ctx, root)
	if err != nil {
		res.warn("Session titles: " + err.Error())
	}
	var todo []chatCandidate
	for _, rel := range files {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if classify(rel) != "ROLLOUT" {
			continue
		}
		archived := strings.HasPrefix(strings.ToLower(filepath.ToSlash(rel)), "archived_sessions/")
		if !includeArchive && archived {
			continue
		}
		info, e := os.Lstat(filepath.Join(root, rel))
		if e != nil {
			res.Skipped++
			res.warn(rel + ": " + e.Error())
			continue
		}
		todo = append(todo, chatCandidate{rel, info.ModTime()})
	}
	sort.SliceStable(todo, func(i, j int) bool { return todo[i].mod.After(todo[j].mod) })
	left := chatScanBytes
	for i, c := range todo {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if i >= chatMaxFiles || left <= 0 || len(res.Rows) >= chatMaxResults {
			res.Skipped += len(todo) - i
			res.warn("Search limit reached. Some older files were not checked. Use a narrower phrase or a smaller backup folder.")
			break
		}
		if progress != nil {
			progress(filepath.Base(c.rel), i+1, len(todo))
		}
		read, err := readLocalChat(ctx, root, c.rel, query, false, left)
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		left -= read.bytesRead
		res.Scanned++
		h := read.hit
		if err != nil {
			res.Skipped++
			res.warn(c.rel + " — " + err.Error())
			// A blocked path can still be identified by filename. Discard previews
			// from unstable reads, never treating them as a successful snapshot.
			h = ChatHit{Health: chatUnavailable, Evidence: "The reader could not verify this rollout. Damage is unknown.", Relative: c.rel, Source: h.Source, ID: sessionID(filepath.Base(c.rel)), Title: filepath.Base(c.rel), Issue: err.Error(), Modified: c.mod.UTC().Format(time.RFC3339Nano)}
			read.matched = query == "" || chatMetaMatch(h, query)
		} else if h.Issue != "" {
			res.Partial++
			res.warn(c.rel + " — " + h.Issue)
		}
		if t := titles[strings.ToLower(h.ID)]; t != "" {
			h.Title = t
		}
		if read.matched || chatMetaMatch(h, query) {
			res.Rows = append(res.Rows, h)
		}
	}
	if len(todo) == 0 {
		res.warn("No local rollout files here. Select the folder containing sessions or archived_sessions, or a saved backup with that structure.")
	}
	return res, ctx.Err()
}

func (s ChatResults) summaryFor(issuesOnly bool) string {
	word := "results"
	if len(s.Rows) == 1 {
		word = "result"
	}
	damaged, review := 0, 0
	for _, h := range s.Rows {
		if h.Health == chatDamaged {
			damaged++
		} else if h.needsChatReview() {
			review++
		}
	}
	shown := fmt.Sprintf("%d %s", len(s.Rows), word)
	if issuesOnly {
		shown = fmt.Sprintf("%d of %d shown", damaged+review, len(s.Rows))
	}
	msg := fmt.Sprintf("%s    /    %d damaged    /    %d to review", shown, damaged, review)
	if s.Skipped > 0 {
		msg += fmt.Sprintf("    /    %d skipped", s.Skipped)
	}
	if !s.Complete {
		msg += "   /   Partial search"
	}
	return msg
}
