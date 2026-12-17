package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"codexrecovery.local/app/internal/zstd"
)

// Only structured local rollouts are searchable. Do not scrape arbitrary JSON,
// agent reasoning, system messages, attachments, shell output or tool arguments.
const (
	chatLineMax    = 8 << 20
	chatTextMax    = 8 << 20
	chatEntryMax   = 20000
	chatDecodedMax = int64(2) << 30
	chatIndexMax   = 16 << 20
)

type ChatHit struct {
	Health   string `json:"file_check,omitempty"`
	Evidence string `json:"check_details,omitempty"`
	Relative string `json:"file,omitempty"`
	ID       string `json:"session_id,omitempty"`
	Title    string `json:"title"`
	Project  string `json:"project,omitempty"`
	Source   string `json:"source"`
	Modified string `json:"modified_utc,omitempty"`
	Messages int    `json:"messages"`
	Matches  int    `json:"matching_messages"`
	Gaps     int    `json:"unreadable_records"`
	Mirrors  int    `json:"paired_copies"`
	Snippet  string `json:"preview,omitempty"`
	Issue    string `json:"issue,omitempty"`
	SHA256   string `json:"source_sha256,omitempty"`
}
type ChatLine struct {
	Line int    `json:"line"`
	Time string `json:"timestamp,omitempty"`
	Role string `json:"role"`
	Text string `json:"text"`
}
type chatRecord struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}
type chatFields struct {
	Type, Role, ID, Cwd string
	Message, Content    json.RawMessage
}

func chatShort(s string, n int) string {
	if len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return strings.Clone(strings.Join(strings.Fields(strings.ReplaceAll(s, "\x00", "␀")), " "))
}
func chatDate(s string) string {
	if len(s) > 64 {
		return ""
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	if e != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// A skipped line must not consume the next one. Limit allocations even for
// single-line data URLs and allow cancellation while discarding their tails.
func readChatLine(ctx context.Context, r *bufio.Reader, limit int) ([]byte, bool, error) {
	var line []byte
	over := false
	for {
		if e := ctx.Err(); e != nil {
			return nil, false, e
		}
		part, e := r.ReadSlice('\n')
		if !over {
			if len(line)+len(part) > limit {
				over = true
				line = nil
			} else if len(line) == 0 && e != bufio.ErrBufferFull {
				return part, false, e
			} else {
				line = append(line, part...)
			}
		}
		if e != bufio.ErrBufferFull {
			return line, over, e
		}
	}
}

func chatBody(data json.RawMessage) (string, error) {
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return "", nil
	}
	if data[0] == '"' {
		var s string
		e := json.Unmarshal(data, &s)
		return s, e
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, e := dec.Token()
	if e != nil || tok != json.Delim('[') {
		return "", errors.New("unsupported message content")
	}
	var b strings.Builder
	for i := 0; dec.More(); i++ {
		if i >= 4096 {
			return "", errors.New("message has too many parts")
		}
		var part struct{ Type, Text string }
		if e = dec.Decode(&part); e != nil {
			return "", e
		}
		switch part.Type {
		case "input_text", "output_text", "text":
			if part.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(part.Text)
			}
		}
	}
	return b.String(), nil
}

func chatContextOnly(s string) bool {
	s = strings.TrimSpace(s)
	if s == "# AGENTS.md instructions" || strings.HasPrefix(s, "# AGENTS.md instructions\n") || strings.HasPrefix(s, "# AGENTS.md instructions\r\n") {
		return true
	}
	for _, prefix := range []string{"<environment_context>", "<permissions instructions>", "<turn_aborted>", "<collaboration_mode>", "<subagent_notification>", "# AGENTS.md instructions for ", "<INSTRUCTIONS>", "<heartbeat>"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// Return only explicit user/assistant message fields. Metadata is descriptive,
// never used to resolve a source path or construct an output path.
func chatDecode(body []byte, hit *ChatHit) (m ChatLine, kind string, err error) {
	if len(body) == 0 || body[0] != '{' || !strictJSON(body) {
		return m, "", errors.New("invalid UTF-8 or JSON object")
	}
	var rec chatRecord
	if err = json.Unmarshal(body, &rec); err != nil {
		return
	}
	switch rec.Type {
	case "event_msg", "response_item", "session_meta":
	case "message":
		rec.Payload = body
	default:
		return
	}
	var f chatFields
	if len(rec.Payload) == 0 || json.Unmarshal(rec.Payload, &f) != nil {
		return m, "", errors.New("unrecognized message payload")
	}
	if rec.Type == "session_meta" {
		if hit.ID == "" {
			hit.ID = chatShort(f.ID, 128)
		}
		if hit.Project == "" {
			hit.Project = chatShort(f.Cwd, 900)
		}
		return
	}
	if rec.Type == "event_msg" {
		switch f.Type {
		case "user_message":
			m.Role = "user"
		case "agent_message":
			m.Role = "assistant"
		default:
			return
		}
		if len(f.Message) == 0 {
			return m, "", errors.New("missing message")
		}
		err = json.Unmarshal(f.Message, &m.Text)
		kind = "event"
	} else {
		if f.Type != "message" || (f.Role != "user" && f.Role != "assistant") {
			return
		}
		m.Role = f.Role
		m.Text, err = chatBody(f.Content)
		kind = "item"
	}
	if err != nil {
		return
	}
	if strings.TrimSpace(m.Text) == "" || m.Role == "user" && chatContextOnly(m.Text) {
		return ChatLine{}, "", nil
	}
	m.Time = chatDate(rec.Timestamp)
	return
}

func chatExcerpt(s, query string) (string, bool) {
	if query == "" {
		return chatShort(s, 420), true
	}
	lower := strings.ToLower(s)
	at := strings.Index(lower, query)
	if at < 0 {
		return "", false
	}
	// Lowercasing can change the number of UTF-8 bytes, so convert the offset.
	if at > 0 {
		n := utf8.RuneCountInString(lower[:at])
		for pos := range s {
			if n == 0 {
				at = pos
				break
			}
			n--
		}
	}
	start := max(0, at-100)
	for start > 0 && !utf8.RuneStart(s[start]) {
		start--
	}
	excerpt := chatShort(s[start:], max(420, len(query)+180))
	if start > 0 {
		excerpt = "…" + excerpt
	}
	return excerpt, true
}

type chatRead struct {
	hit       ChatHit
	lines     []ChatLine
	bytesRead int64
	matched   bool
}

func readLocalChat(ctx context.Context, root, rel, query string, collect bool, limit int64) (chatRead, error) {
	return walkChat(ctx, root, rel, query, collect, limit, nil)
}
func walkChat(ctx context.Context, root, rel, query string, collect bool, limit int64, visit func(ChatLine) error) (chatRead, error) {
	var result chatRead
	h := &result.hit
	h.Relative = rel
	if e := ctx.Err(); e != nil {
		return result, e
	}
	if classify(rel) != "ROLLOUT" || strings.ContainsAny(rel, "\x00:") {
		return result, errors.New("Choose a dated or archived Codex rollout")
	}
	h.Source = "Active"
	if strings.HasPrefix(strings.ToLower(filepath.ToSlash(rel)), "archived_sessions/") {
		h.Source = "Archive"
	}
	h.ID = sessionID(filepath.Base(rel))
	f, st, e := openChecked(root, rel)
	if e != nil {
		return result, e
	}
	defer f.Close()
	h.Modified = st.ModTime().UTC().Format(time.RFC3339Nano)
	if st.Size() > deepSourceLimit {
		return result, errors.New("stored file exceeds 4 GiB")
	}
	prefix, e := prefixOf(f)
	if e != nil {
		return result, e
	}
	if mediaHeader(prefix) || compressed(rel) != zstdMagic(prefix) {
		return result, errors.New("media header or mismatched compression")
	}
	sha := sha256.New()
	raw := &countedReader{ctx: ctx, r: io.TeeReader(io.LimitReader(f, st.Size()+1), sha)}
	var input io.Reader = raw
	if compressed(rel) {
		input = zstd.NewReader(raw)
	}
	limit = min(limit, chatDecodedMax)
	decoded := &countedReader{ctx: ctx, r: io.LimitReader(input, limit+1)}
	r := bufio.NewReaderSize(decoded, 128<<10)
	checking := !collect && visit == nil
	evidence := chatEvidence{shape: newLogShape(rel)}
	var prevKind, prevRole, prevText, firstUser string
	total := 0
	for i := 1; ; i++ {
		b, over, re := readChatLine(ctx, r, chatLineMax)
		result.bytesRead = decoded.n
		if err := ctx.Err(); err != nil {
			return result, err
		}
		// Buffered reads can pull bytes from the next record, and oversized
		// rows are drained without accumulating a slice. Count only consumed bytes.
		if decoded.n-int64(r.Buffered()) > limit {
			h.Issue = "Decoded byte limit reached. Only an earlier portion was read."
			break
		}
		if len(b) == 0 && !over && re == io.EOF {
			break
		}
		if re != nil && re != io.EOF {
			h.Issue = "Decoding stopped early. Only complete earlier lines were read."
			break
		}
		if i == 1 {
			if deepNonUTF8(b) {
				return result, errors.New("possible wide encoding, use File > Extract readable text")
			}
			b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
		}
		body := bytes.Trim(b, " \t\r\n")
		if !over && len(body) == 0 {
			if checking {
				evidence.note(i, "Blank line. Check for extra spacing between records.")
			}
			if re == io.EOF {
				break
			}
			continue
		}
		var m ChatLine
		var kind string
		var err error
		if over {
			err = errors.New("record over 8 MiB")
		} else {
			m, kind, err = chatDecode(body, h)
		}
		if checking {
			if err != nil {
				evidence.rejected(b, i, over)
			} else {
				evidence.shape.read(body, int64(i))
			}
		}
		if err != nil {
			prevKind, prevText = "", ""
			h.Gaps++
			m = ChatLine{Role: "gap", Text: "Unreadable or unsupported record. No text inferred."}
			if over {
				m.Text = "Record larger than 8 MiB. Not interpreted."
			}
		} else if kind == "" {
			if re == io.EOF {
				break
			}
			continue
		} else {
			// Pair one event with its adjacent response-item mirror. Never collapse
			// repeated sends in the same representation or combine across a gap.
			if prevKind != "" && kind != prevKind && prevRole == m.Role && prevText == m.Text {
				h.Mirrors++
				prevKind, prevText = "", ""
				continue
			}
			prevKind, prevRole, prevText = kind, m.Role, m.Text
			h.Messages++
			if m.Role == "user" && h.Title == "" {
				h.Title = chatShort(m.Text, 130)
				firstUser = h.Title
			}
			if snippet, ok := chatExcerpt(m.Text, query); ok {
				if query != "" {
					h.Matches++
				}
				if h.Snippet == "" {
					h.Snippet = fmt.Sprintf("%s  •  line %d  |  %s", m.Role, i, snippet)
				}
			}
		}
		if visit != nil {
			m.Line = i
			if e := visit(m); e != nil {
				return result, e
			}
		}
		if collect {
			total += len(m.Text)
			if total > chatTextMax || len(result.lines) >= chatEntryMax {
				return result, errors.New("transcript exceeds 8 MiB of text or 20,000 rows, use File > Extract readable text for the original")
			}
			m.Line = i
			result.lines = append(result.lines, m)
		}
		if re == io.EOF {
			break
		}
	}
	if _, e = io.Copy(io.Discard, raw); e != nil {
		return result, e
	}
	if raw.n != st.Size() || !unchanged(f, st) {
		return result, errors.New("file changed during search, retry when idle")
	}
	h.SHA256 = hex.EncodeToString(sha.Sum(nil))
	if checking {
		if e := evidence.finish(ctx, root, h); e != nil {
			return result, e
		}
	}
	if h.Title == "" {
		h.Title = filepath.Base(rel)
	}
	if h.Gaps > 0 {
		noun := "records"
		if h.Gaps == 1 {
			noun = "record"
		}
		h.Issue = strings.TrimSpace(fmt.Sprintf("%d skipped %s. %s", h.Gaps, noun, h.Issue))
	}
	if query != "" && h.Snippet == "" && firstUser != "" {
		h.Snippet = "First prompt  |  " + firstUser
	}
	result.matched = query == "" || h.Matches > 0 || chatMetaMatch(*h, query)
	return result, nil
}

func chatMetaMatch(h ChatHit, q string) bool {
	for _, v := range []string{h.ID, h.Relative, h.Title, h.Project, h.Modified} {
		if strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}

func chatIndex(ctx context.Context, root string) (map[string]string, error) {
	titles := map[string]string{}
	f, st, e := openChecked(root, "session_index.jsonl")
	if os.IsNotExist(e) {
		return titles, nil
	}
	if e != nil {
		return titles, e
	}
	defer f.Close()
	if st.Size() > chatIndexMax {
		return titles, errors.New("title index exceeds 16 MiB")
	}
	reader := bufio.NewReader(&countedReader{ctx: ctx, r: io.LimitReader(f, st.Size()+1)})
	bad := 0
	for {
		line, big, err := readChatLine(ctx, reader, 64<<10)
		if err != nil && err != io.EOF {
			return nil, err
		}
		line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf}))
		if big || len(line) > 0 {
			var row struct {
				ID   string
				Name string `json:"thread_name"`
			}
			if big || !strictJSON(line) || json.Unmarshal(line, &row) != nil || row.ID == "" || len(row.ID) > 128 || row.Name == "" {
				bad++
			} else {
				titles[strings.ToLower(row.ID)] = chatShort(row.Name, 220)
			}
		}
		if err == io.EOF {
			break
		}
	}
	if !unchanged(f, st) {
		return nil, errors.New("title index changed while reading")
	}
	if bad > 0 {
		return titles, fmt.Errorf("%d unreadable title entries", bad)
	}
	return titles, nil
}
