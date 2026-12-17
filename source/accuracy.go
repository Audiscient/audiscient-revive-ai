package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const compatibleConfig = "TOML syntax and the bundled Codex configuration rules passed. Installed versions and model availability can differ."

// A compatibility mismatch never establishes corruption. Keep the digest
// for Save original only, but remove eligibility for any automatic action.
func (f *Finding) hold(why string) {
	f.Status = review
	f.VerifiedIssue, f.CanInstall, f.CanIsolate, f.CanBackup = false, false, false, false
	f.Detail = why
	f.Compatibility = why
	f.Verification = "Review only. Original retained. No repair or automatic replacement."
}

func validateConfig(f *Finding, b []byte) {
	if f.Status != healthy || !strings.EqualFold(f.Relative, configName) {
		return
	}
	if why := configMismatch(b); why != "" {
		f.reviewable = true
		f.hold("Valid TOML. " + why + " This can reflect a different Codex version or a settings mistake. No damage established.")
		return
	}
	f.Detail = compatibleConfig
}

// Keep only the first issue and session identity in memory. Never persist
// message contents, paths from the payload, or application-specific values.
type logShape struct {
	identityIssue                   bool
	name, kind, expected, id, issue string
	parent, variant                 string
	chain                           map[string]bool
	found                           bool
}

func newLogShape(rel string) logShape {
	s := logShape{name: rel, kind: classify(rel)}
	if s.kind == "ROLLOUT" || rolloutName(filepath.Base(rel)) {
		s.kind = "ROLLOUT"
		s.expected = sessionID(filepath.Base(rel))
	}
	return s
}
func stampOK(s string) bool {
	if len(s) > 80 {
		return false
	}
	_, e := time.Parse(time.RFC3339Nano, s)
	return e == nil
}

// A fork may carry metadata for its parent. Only follow an explicit
// lineage from the filename-matched child. A common session_id alone is
// insufficient. Never adopt a later ID as the identity of this file.
func (s *logShape) acceptID(id, fork, parent string) bool {
	id, fork, parent = strings.ToLower(id), strings.ToLower(fork), strings.ToLower(parent)
	if !s.found {
		if s.expected != "" && !strings.EqualFold(s.expected, id) {
			return false
		}
		s.id = id
		s.chain = map[string]bool{id: true}
	} else if id != s.id {
		if s.expected == "" || id != s.parent || s.chain[id] || len(s.chain) >= 64 || sessionID("rollout-"+id+".jsonl") != id {
			return false
		}
		s.chain[id] = true
	} else {
		// A repeated child must not be able to declare a new ancestor.
		return true
	}
	s.parent = ""
	if fork != "" && (parent == "" || fork == parent) {
		s.parent = fork
	}
	s.found = true
	return true
}
func (s *logShape) read(row []byte, line int64) {
	if s.issue != "" || s.kind == "" {
		return
	}
	fail := func(msg string) { s.issue = fmt.Sprintf("Line %d. %s", line, msg) }
	different := func(msg string) {
		if s.variant == "" {
			s.variant = fmt.Sprintf("Line %d. %s", line, msg)
		}
	}
	// These lookups are case sensitive. A misspelling is not an alias.
	var obj map[string]json.RawMessage
	if json.Unmarshal(row, &obj) != nil || obj == nil {
		fail("A second JSON reader could not verify an object.")
		return
	}
	str := func(v json.RawMessage) string {
		var x string
		if json.Unmarshal(v, &x) != nil {
			return ""
		}
		return x
	}
	present := func(v json.RawMessage) bool { return strings.TrimSpace(str(v)) != "" }
	if s.kind == "JSONL" {
		if strings.EqualFold(s.name, "history.jsonl") {
			var ts int64
			if !present(obj["session_id"]) || !present(obj["text"]) || bytes.Equal(obj["ts"], []byte("null")) || json.Unmarshal(obj["ts"], &ts) != nil || ts < 0 {
				fail("The history entry does not have the expected session ID, text and numeric timestamp.")
			}
		} else if strings.EqualFold(s.name, "session_index.jsonl") {
			if !present(obj["id"]) || !present(obj["thread_name"]) || !stampOK(str(obj["updated_at"])) {
				fail("The session index entry has an unfamiliar ID, title or update time.")
			}
		}
		return
	}
	if s.kind != "ROLLOUT" {
		return
	}
	var p map[string]json.RawMessage
	t := str(obj["type"])
	if t == "" || json.Unmarshal(obj["payload"], &p) != nil || p == nil {
		if t == "" {
			fail("This JSON object has no rollout record type.")
		} else if t == "session_meta" {
			s.identityIssue = true
			fail("The session metadata has no usable payload.")
		} else {
			different("This record uses a different layout.")
		}
		return
	}
	if raw, ok := obj["timestamp"]; ok && !stampOK(str(raw)) {
		different("The rollout timestamp has an unfamiliar format.")
	} else if !ok && t != "session_meta" {
		different("The rollout record has no timestamp.")
	}
	object := func(v json.RawMessage) bool { return bytes.HasPrefix(bytes.TrimSpace(v), []byte("{")) }
	boolean := func(v json.RawMessage) bool { return bytes.Equal(v, []byte("true")) || bytes.Equal(v, []byte("false")) }
	switch t {
	case "session_meta":
		id := str(p["id"])
		if strings.TrimSpace(id) == "" || len(id) > 256 {
			s.identityIssue = true
			fail("Session metadata has no usable ID.")
			return
		}
		if !s.acceptID(id, str(p["forked_from_id"]), str(p["parent_thread_id"])) {
			s.identityIssue = true
			fail("Session identity differs from the filename or another metadata record.")
			return
		}
		if raw, ok := p["timestamp"]; ok && !stampOK(str(raw)) {
			different("The session metadata timestamp has an unfamiliar format.")
			return
		}
	case "token_usage_record":
		if !present(p["thread_id"]) || !present(p["turn_id"]) || !object(p["usage"]) {
			different("This token usage record has an unfamiliar layout.")
		}
	case "inter_agent_communication_metadata":
		if !boolean(p["trigger_turn"]) {
			different("This agent metadata has an unfamiliar layout.")
		}
	case "world_state":
		if !boolean(p["full"]) || !object(p["state"]) {
			different("This state record has an unfamiliar layout.")
		}
	case "event_msg", "response_item":
		if !present(p["type"]) {
			different("The event or response payload has no type.")
			return
		}
		switch str(p["type"]) {
		case "message":
			if t == "response_item" && (!present(p["role"]) || !bytes.HasPrefix(bytes.TrimSpace(p["content"]), []byte("["))) {
				different("The message role or content has a different layout.")
			}
		case "user_message", "agent_message":
			if t == "event_msg" && !present(p["message"]) {
				different("The message uses an unfamiliar layout.")
			}
		}
	case "turn_context":
		if !present(p["cwd"]) && !present(p["model"]) && !present(p["turn_id"]) {
			different("The turn context has no recognizable fields.")
		}
	case "compacted":
		if !present(p["message"]) && !bytes.HasPrefix(p["replacement_history"], []byte("[")) {
			different("The compaction record has an unfamiliar format.")
		}
	default:
		different("This rollout record type is outside the supported set.")
	}
}

func (s logShape) reason() string {
	if s.issue != "" {
		return s.issue
	}
	if s.kind == "ROLLOUT" && !s.found {
		return "No recognizable session metadata was found."
	}
	return s.variant
}
func (s logShape) apply(f *Finding) {
	if f.Status != healthy {
		// A raw NUL does not authorize dropping unrelated or unrecognized
		// records. Keep the diagnostic counts, even when writes are blocked.
		if s.kind == "ROLLOUT" && f.ZeroBytes > 0 && (s.issue != "" || s.variant != "" || !s.found && f.Valid > 0) {
			f.RepairBlock = s.reason() + " No safe replacement established."
			f.CanInstall, f.CanIsolate = false, false
			f.Detail += " " + f.RepairBlock
		}
		return
	}
	if s.kind == "ROLLOUT" && s.found && s.issue == "" && s.variant != "" {
		f.hold("Every record parsed as JSON. " + s.variant + " This may be a version difference. Leave the file in place.")
		f.FormatOnly, f.Status = true, readable
		f.reviewable = true
		f.Verification = "Readable JSON. No format error found. Automatic replacement is disabled."
		return
	}
	if why := s.reason(); why != "" {
		// Object logs with different fields can be archived after review.
		// Conflicting or unusable session metadata cannot be cleared.
		f.reviewable = s.kind == "JSONL" || s.kind == "ROLLOUT" && !s.identityIssue && (s.found || s.expected == "")
		f.hold("JSON objects parsed. " + why + " A newer version, a partial export or a different file type could explain it. Compare the source before restoring.")
	} else if s.kind == "ROLLOUT" {
		f.Detail = "JSON objects, rollout structure, timestamps and session identity passed the supported checks. Completeness cannot be proven."
	} else if s.kind == "JSONL" {
		f.Detail = "JSON and supported log fields passed. Missing records cannot be ruled out."
	}
}
func checkLogBytes(name string, b []byte) string {
	s := newLogShape(name)
	if s.kind != "ROLLOUT" && s.kind != "JSONL" {
		return ""
	}
	var i int64
	for len(b) > 0 {
		i++
		row := lineFrom(&b)
		if len(row) > maxRecord || !objectRecord(row) {
			return fmt.Sprintf("Record %d could not be verified.", i)
		}
		s.read(row, i)
		if s.issue != "" {
			return s.issue
		}
	}
	return s.reason()
}

// Identify positive signatures without trying to interpret binary bytes as
// text. Unknown input is never used to guess a writable destination.
func signature(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("SQLite format 3\x00")):
		return "SQLite"
	case zstdMagic(b):
		return "Zstandard"
	case bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06")):
		return "ZIP"
	case bytes.HasPrefix(b, []byte{31, 139, 8}):
		return "gzip"
	case bytes.HasPrefix(b, []byte("7z\xbc\xaf\x27\x1c")):
		return "7-Zip"
	case mediaHeader(b):
		return "binary"
	}
	return ""
}
func mismatchNote(detected string) string {
	return "Detected " + detected + " content under a different file type. Verify the source and extension. No damage inferred."
}
func disputedJSON(a *jsonAudit) bool {
	return a != nil && (a.BadUTF8 > 0 || a.reviewOnly() || a.Limit > 0 || a.Unicode > 0)
}

func (f *Finding) guardEvidence() {
	if f.Status != partial && f.Status != backupNeeded {
		return
	}
	// A parser can prove a format violation without proving damage. A
	// truncated line, another dialect or a multiline document merits review.
	if f.Kind == "SQLite" {
		return
	}
	switch {
	case f.Kind == "ROLLOUT" && f.JSON != nil && (f.Blank > 0 || f.NonObjects > 0 || f.JSON.Syntax+f.JSON.Trailing > 0 && f.ZeroBytes > 0):
		f.hold("Mixed record errors. A separate incomplete write or an unfamiliar layout is possible. " + f.Detail)
	case disputedJSON(f.JSON):
		f.hold("Encoding or parser uncertainty. " + f.Detail)
	case f.Encoding != "UTF-8" && f.Encoding != "Zstandard / UTF-8":
		f.hold("The encoding is uncertain. " + f.Detail)
	case f.ZeroBytes == 0 && f.Diagnostics.TextNUL == 0:
		f.hold("Syntax needs review. Another format, an incomplete edit or a different exporter can explain this. " + f.Detail)
	}
}
func foreignText(b []byte, k string) string {
	if sig := signature(b); sig != "" {
		return mismatchNote(sig)
	}
	if !utf8.Valid(b) {
		return "The text encoding is uncertain. No damage inferred."
	}
	if k == "JSON" || k == "JSONL" || k == "ROLLOUT" {
		t := bytes.Trim(b, " \t\r\n\x00")
		if len(t) > 0 && len(t) <= maxTOML && t[0] != '{' && bytes.Contains(t, []byte("=")) {
			if p := parseTOML(t); p.State == "valid" && len(p.Shape) > 0 {
				return mismatchNote("TOML")
			}
		}
	}
	return ""
}
