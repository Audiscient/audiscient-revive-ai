package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type gptLibrary struct {
	Chats                               ChatResults
	Input, Backup, InputSHA256, CSVHash string
	Messages                            int
}
type gptNode struct {
	Parent  string
	Message *struct {
		Author    struct{ Role string }
		Timestamp float64 `json:"create_time"`
		Content   struct {
			Parts []json.RawMessage
			Text  string
			Kind  string `json:"content_type"`
		}
		Metadata struct {
			Hidden bool `json:"is_visually_hidden_from_conversation"`
		}
	}
}
type gptConversation struct {
	ID, Title      string
	ConversationID string  `json:"conversation_id"`
	Current        string  `json:"current_node"`
	Updated        float64 `json:"update_time"`
	Created        float64 `json:"create_time"`
	Archived       bool    `json:"is_archived"`
	Mapping        map[string]gptNode
}

var gptJSONName = regexp.MustCompile(`(?i)^conversations?([_-][0-9]+)?\.json$`)

func gptTime(n float64) string {
	if n <= 0 || n > 253402300799 {
		return ""
	}
	return time.Unix(int64(n), 0).UTC().Format(time.RFC3339)
}
func gptText(n gptNode) (string, bool) {
	m := n.Message
	if m == nil || m.Metadata.Hidden || m.Author.Role != "user" && m.Author.Role != "assistant" {
		return "", false
	}
	if m.Content.Kind != "" && m.Content.Kind != "text" && m.Content.Kind != "multimodal_text" && m.Content.Kind != "code" {
		return "", true
	}
	parts := []string{}
	missing := false
	for _, b := range m.Content.Parts {
		var t string
		if len(b) > 0 && b[0] == '"' && json.Unmarshal(b, &t) == nil {
			parts = append(parts, t)
			continue
		}
		var p struct{ Text string }
		if json.Unmarshal(b, &p) == nil && p.Text != "" {
			parts = append(parts, p.Text)
		} else {
			missing = true
		}
	}
	if len(parts) == 0 && m.Content.Text != "" {
		parts = append(parts, m.Content.Text)
	}
	return strings.Join(parts, "\n"), missing
}

// Follow the exported branch first. Other branches are labeled separately,
// never interleaved with the current conversation.
func (g *gptLibrary) storeConversation(ctx context.Context, c gptConversation, w csvRow) error {
	if len(c.Mapping) == 0 {
		g.Chats.Skipped++
		g.Chats.warn("A record had no conversation mapping.")
		return nil
	}
	if len(g.Chats.Rows) >= 100000 {
		return errors.New("Conversation limit reached. Load smaller JSON parts individually")
	}
	title := strings.TrimSpace(c.Title)
	if title == "" {
		title = "Untitled conversation"
	}
	id := c.ConversationID
	if id == "" {
		id = c.ID
	}
	stamp := gptTime(c.Updated)
	if stamp == "" {
		stamp = gptTime(c.Created)
	}
	h := ChatHit{ID: id, Title: chatShort(title, 240), Modified: stamp, Source: "ChatGPT", Relative: filepath.Join("Transcripts", fmt.Sprintf("Chat-%06d.txt", len(g.Chats.Rows)+1))}
	if c.Archived {
		h.Source = "Archived GPT"
	}
	var main, other []string
	seen := map[string]bool{}
	for p := c.Current; p != ""; {
		n, ok := c.Mapping[p]
		if !ok || seen[p] {
			h.Gaps++
			break
		}
		main = append(main, p)
		seen[p] = true
		p = n.Parent
	}
	for i, j := 0, len(main)-1; i < j; i, j = i+1, j-1 {
		main[i], main[j] = main[j], main[i]
	}
	for p, n := range c.Mapping {
		if !seen[p] && n.Message != nil {
			other = append(other, p)
		}
	}
	sort.Slice(other, func(i, j int) bool {
		a, b := c.Mapping[other[i]].Message.Timestamp, c.Mapping[other[j]].Message.Timestamp
		if a == b {
			return other[i] < other[j]
		}
		return a < b
	})
	fallback := len(main) == 0
	if fallback {
		main = other
		other = nil
		h.Gaps++
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s\r\nChatGPT    %s    %s\r\n\r\n", title, id, stamp)
	if fallback {
		text.WriteString("[Current branch unavailable. Entries follow their timestamps and may be alternatives.]\r\n\r\n")
	}
	for k, list := range [][]string{main, other} {
		started := false
		for _, p := range list {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n := c.Mapping[p]
			s, miss := gptText(n)
			if miss {
				h.Gaps++
			}
			if s == "" {
				continue
			}
			if k == 1 && !started {
				text.WriteString("\r\n--- Other branches, ordered by date ---\r\n\r\n")
				started = true
			}
			tag := "Current"
			if k == 1 {
				tag = "Other branch"
			} else if fallback {
				tag = "Unknown branch"
			}
			if miss {
				tag += " / partial"
			}
			ts, role := gptTime(n.Message.Timestamp), n.Message.Author.Role
			if h.Snippet == "" {
				h.Snippet = chatShort(s, 240)
			}
			h.Messages++
			fmt.Fprintf(&text, "%s    %s\r\n%s\r\n\r\n", role, ts, s)
			if e := w(id, title, h.Source, h.Relative, "", stamp, g.InputSHA256, tag, strconv.Itoa(h.Messages), ts, role, s); e != nil {
				return e
			}
		}
	}
	if h.Messages == 0 {
		g.Chats.Skipped++
		g.Chats.warn("No supported visible text in " + h.Title)
		return nil
	}
	if h.Gaps > 0 {
		g.Chats.Partial++
		h.Issue = "Some non-text parts or branch information could not be read."
		text.WriteString("[" + h.Issue + "]\r\n")
	}
	data := []byte(text.String())
	if e := verifiedWrite(filepath.Join(g.Chats.Root, h.Relative), data); e != nil {
		return e
	}
	h.SHA256 = hash(data)
	g.Messages += h.Messages
	g.Chats.Rows = append(g.Chats.Rows, h)
	return nil
}

// Isolate complete top-level objects. A truncated tail or malformed record
// cannot invalidate already recovered chats. Never infer text by stripping
// zeros inside strings, or treat nested metadata as a new conversation.
func (g *gptLibrary) readConversations(ctx context.Context, r io.Reader, name string, write csvRow, progress func(string, int, int)) error {
	br := bufio.NewReaderSize(&countedReader{ctx: ctx, r: r}, 128*1024)
	if h, _ := br.Peek(3); bytes.Equal(h, []byte{0xef, 0xbb, 0xbf}) {
		br.Discard(3)
	}
	depth := 0
	quote, escape, large, array, ended, noise := false, false, false, false, false, false
	var obj []byte
	for {
		ch, err := br.ReadByte()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != io.EOF || depth > 0 || array && !ended {
				g.Chats.Skipped++
				g.Chats.warn(name + " ends early or failed an integrity check. Only complete objects were read.")
			}
			if noise {
				g.Chats.warn(name + " contains unexpected bytes outside conversation records.")
			}
			return nil
		}
		if depth == 0 {
			switch ch {
			case ' ', '\t', '\r', '\n', ',':
				continue
			case '[':
				array = true
				continue
			case ']':
				ended = true
				continue
			case '{':
				obj = obj[:0]
				large = false
			default:
				noise = true
				continue
			}
		}
		if len(obj) < 64<<20 {
			obj = append(obj, ch)
		} else {
			large = true
		}
		if quote {
			if escape {
				escape = false
			} else if ch == '\\' {
				escape = true
			} else if ch == '"' {
				quote = false
			}
			continue
		}
		switch ch {
		case '"':
			quote = true
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth != 0 {
			continue
		}
		g.Chats.Scanned++
		if progress != nil {
			progress(name, g.Chats.Scanned, g.Chats.Scanned)
		}
		var c gptConversation
		if large || !strictJSON(obj) || json.Unmarshal(obj, &c) != nil {
			g.Chats.Skipped++
			g.Chats.warn(fmt.Sprintf("%s record %d is ambiguous, invalid or exceeds 64 MiB.", name, g.Chats.Scanned))
			continue
		}
		if e := g.storeConversation(ctx, c, write); e != nil {
			return e
		}
	}
}
func recoverChatGPT(ctx context.Context, path, out, codexRoot string, progress func(string, int, int)) (gptLibrary, error) {
	var g gptLibrary
	path, e := canonical(path)
	if e != nil {
		return g, e
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".json" && ext != ".zip" {
		return g, errors.New("Choose a downloaded ChatGPT ZIP or conversation JSON")
	}
	if codexRoot == "" {
		codexRoot = path
	}
	root, e := canonical(codexRoot)
	if e != nil {
		return g, e
	}
	dir, e := newWork(out, root, "ChatGPT")
	if e != nil {
		return g, e
	}
	g.Input = path
	g.Backup = filepath.Join(dir, "Originals", "ChatGPT-export"+ext)
	g.Chats = ChatResults{Root: dir, Complete: true}
	if progress != nil {
		progress("Verifying the export backup", 1, 1)
	}
	g.InputSHA256, _, e = snapshotSalvageSource(ctx, path, g.Backup, 32<<30)
	if e != nil {
		return g, e
	}
	e = createCSV(ctx, dir, "All-chats.csv", func(write csvRow) error {
		if err := chatHeader(write); err != nil {
			return err
		}
		if ext == ".json" {
			f, err := os.Open(g.Backup)
			if err != nil {
				return err
			}
			defer f.Close()
			return g.readConversations(ctx, io.LimitReader(f, (2<<30)+1), filepath.Base(path), write, progress)
		}
		z, err := zip.OpenReader(g.Backup)
		if err != nil {
			return errors.New("Could not read the ZIP directory. Your backup is preserved. Try an extracted conversations JSON file")
		}
		defer z.Close()
		var used uint64
		parts := 0
		for _, part := range z.File {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := filepath.Base(part.Name)
			if !gptJSONName.MatchString(name) || !part.Mode().IsRegular() {
				continue
			}
			parts++
			if parts > 2048 || part.UncompressedSize64 > (2<<30)-used {
				g.Chats.Skipped++
				g.Chats.warn(name + " exceeds the archive limits.")
				continue
			}
			used += part.UncompressedSize64
			f, err := part.Open()
			if err != nil {
				g.Chats.Skipped++
				g.Chats.warn("Unable to read " + name)
				continue
			}
			err = g.readConversations(ctx, io.LimitReader(f, int64(part.UncompressedSize64)+1), name, write, progress)
			f.Close()
			if err != nil {
				return err
			}
		}
		if parts == 0 {
			return errors.New("No conversations JSON found in the ZIP. Choose an exported conversations JSON directly")
		}
		return nil
	})
	if e != nil {
		return g, e
	}
	if g.Messages == 0 {
		return g, errors.New("No readable conversation text found. The verified export is in Originals")
	}
	if g.Chats.Partial > 0 {
		g.Chats.warn("Some chats have missing parts or unknown branches. See each transcript for details.")
	}
	if ext == ".json" {
		if st, err := os.Stat(g.Backup); err == nil && st.Size() > 2<<30 {
			g.Chats.warn("Only the first 2 GiB of JSON were read.")
		}
	}
	if sha, _, err := digestSalvagePath(ctx, g.Backup); err != nil || sha != g.InputSHA256 {
		return g, errors.New("The export backup changed while being read")
	}
	g.CSVHash, _, e = digestSalvagePath(ctx, filepath.Join(dir, "All-chats.csv"))
	if e != nil {
		return g, e
	}
	sort.SliceStable(g.Chats.Rows, func(i, j int) bool { return g.Chats.Rows[i].Modified > g.Chats.Rows[j].Modified })
	return g, jsonNew(filepath.Join(dir, "ChatGPT-report.json"), g)
}
func (g *gptLibrary) search(ctx context.Context, q string, includeArchived bool) (ChatResults, error) {
	res := g.Chats
	res.Rows = nil
	q = strings.ToLower(strings.TrimSpace(q))
	for _, h := range g.Chats.Rows {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if !includeArchived && h.Source == "Archived GPT" {
			continue
		}
		if q != "" {
			b, e := readBoundedPath(filepath.Join(res.Root, h.Relative))
			if e != nil || hash(b) != h.SHA256 {
				res.warn("A saved transcript changed or is missing.")
				res.Skipped++
				continue
			}
			h.Matches = strings.Count(strings.ToLower(string(b)), q)
			if h.Matches == 0 {
				continue
			}
		}
		res.Rows = append(res.Rows, h)
	}
	return res, nil
}
