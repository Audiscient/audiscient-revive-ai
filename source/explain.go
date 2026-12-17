package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Evidence comes from this finding. A label or a failed read alone is
// never permission to repair. No assistant and no file access are involved.
type assessment struct {
	heading, action, observed, alternatives, risk string
}

func explainFinding(f Finding) assessment {
	a := assessment{
		heading:      "Damage not established",
		action:       "Leave the file in place. Check the reason below and rescan when idle.",
		observed:     strings.TrimSpace(f.Detail),
		alternatives: "An unfinished write or a file from another app can read differently from the expected format.",
		risk:         "Replacing this file could lose recent changes. Keep an independent copy before making any changes.",
	}
	if a.observed == "" {
		a.observed = "No conclusive format result was recorded."
	}
	switch {
	case f.VerifiedIssue:
		a.heading = "Format problem detected"
		a.action = "Compare a known good backup first. Review any proposed repair before restoring."
	case f.Status == healthy:
		a.heading = "No format error found"
		a.action = "Leave this file alone. A format check cannot prove that all expected content is present."
	case f.Status == changed:
		a.action = "Let the writer finish. Rescan this file to get a stable result."
	}
	if f.Compatibility != "" {
		a.heading = "Needs review"
		a.action = "Keep the original. Compare a compatible copy or rescan after editing has stopped."
	}
	if f.RepairBlock != "" {
		a.heading = "Format error with an uncertain layout"
		a.action = "Keep the original. Repair is blocked until the session layout and identity can be verified."
	}
	if f.Status == readable {
		a.heading = "Readable JSON"
		a.action = "Leave this file alone. A different rollout layout is not evidence of corruption."
	}
	if fileLabel(f) == "Format valid" {
		if f.FormatOnly {
			a.heading = "Format valid"
		}
		a.action = "Leave this file alone. Only the file format passed. Confirm this is the right file before using it."
	}
	var possible []string
	add := func(text string) { possible = append(possible, text) }
	if f.Kind == "SQLite" && strings.Contains(f.Detail, "foreign key has no matching parent") {
		add("Applications can store incomplete relationships when foreign key enforcement is off. A different app version or an older export may also explain this. Compare a consistent backup.")
	}
	if f.Compatibility != "" {
		add("A different version, export layout or unfinished edit may explain this. The app has blocked repair and automatic backup replacement.")
	}
	if f.Status == inaccessible || strings.Contains(strings.ToLower(f.Detail), "access is denied") {
		add("Access controls, a lock or an offline drive can prevent a read even when the file is intact.")
	}
	if f.Status == changed || strings.Contains(strings.ToLower(f.Detail), "changed") {
		add("An app, sync client or background task may have changed the file during the check.")
	}
	if f.Size == 0 && f.SHA256 != "" {
		add("An empty file may be new, unused or intentionally reset. There are no bytes here from which to reconstruct content.")
		a.action = "Check whether the file should contain data. Compare a dated backup before restoring."
	}
	if f.Kind == "SQLite" {
		a.risk = "A database and its write-ahead log can hold different parts of the same transaction history. Moving just one can lose changes. Never strip zeros or remove companion files to force a pass."
		add("SQLite is binary. Zero bytes in headers, unused space and pages are normal.")
		switch {
		case f.Database != nil:
			db := f.Database
			if db.Companions != "" {
				add("A -wal file can contain committed changes. The -shm file is a shared index. Either can remain after shutdown. A -journal can be left over or needed for rollback.")
				a.action = "Keep this set together. Inspect a separate, consistent backup. Rescan if the database or its companions change."
			}
			if db.Passed {
				a.heading = "Snapshot passed · review only"
				a.observed += " The check examined visible structure, indexes and declared foreign keys. It cannot establish whether all transactions or records are present."
			} else if db.Copied {
				add("An inconsistent snapshot, unsupported feature or mismatched log may cause a check to fail.")
			}
		case f.VerifiedIssue:
			add("A mismatched or incomplete older copy can fail a structural check. This does not identify which records, if any, are lost.")
			a.action = "Compare an independent, compatible database backup. This tool does not edit database pages."
		case f.Status != healthy:
			add("Encryption, an unfamiliar file type, missing SQLite support or a busy database can prevent verification.")
		default:
			add("The private copy passed the structural check. It does not verify the meaning of each row.")
		}
	} else {
		if f.Compressed || compressed(f.Relative) {
			add("Zero bytes in Zstandard data are normal. Only decoded text can show whether JSON contains a raw NUL.")
			if f.JSON == nil && !f.VerifiedIssue && f.Status != healthy {
				add("A format mismatch, incomplete download, unsupported frame or size limit can stop decoding. No decoded syntax error follows from that alone.")
			}
		}
		if strings.Contains(strings.ToLower(f.Encoding+" "+f.Detail), "utf-16") || !f.VerifiedIssue && strings.Contains(strings.ToLower(f.Detail), "encoding") {
			add("UTF-16 text can contain ordinary zero bytes. Identify the encoding before interpreting them as damage.")
		}
		switch f.Kind {
		case "TOML":
			add("A typo or an interrupted edit can cause a parser error. A new profile may have minimal settings.")
			if f.ZeroBytes > 0 {
				add("Raw NUL bytes are outside normal UTF-8 TOML syntax. Trailing padding can leave the settings before it intact.")
			}
			a.risk = "Older settings may change model choices, paths or permissions. Compare them before restoring."
		case "JSONL", "ROLLOUT":
			add("A final record may still be writing. Blank lines or valid non-object values can reflect a different exporter.")
			a.risk = "Salvage can omit a whole line or part of a conversation. A readable replacement may be incomplete. Compare record counts and omissions."
		case "JSON":
			add("Valid JSON can contain null and escaped \\u0000. A scalar can be valid JSON even if a particular app expects an object.")
			a.risk = "Rewriting JSON can change values, lose preferences or invalidate references. Compare the contents before restoring."
		}
		if j := f.JSON; j != nil {
			a.observed += fmt.Sprintf(" Parsed values    %d. Blank lines    %d. Invalid records    %d. NUL-only lines    %d. Padded values    %d.", j.valid(), j.Blank, j.invalid(), j.ZeroLines, j.Padded)
			if j.ZeroLines+j.Padded > 0 {
				add("Raw NULs outside a complete JSON value are invalid in JSON. They may be padding. Their presence cannot tell you whether anything was overwritten.")
			}
			if j.Interior > 0 {
				add("Raw NULs inside a value can separate meaningful data. Removing them could join unrelated text.")
			}
			if j.Duplicate > 0 {
				add("Duplicate keys are handled differently by different readers. Choosing a value automatically can change the meaning.")
			}
			if j.Unicode+j.Limit+j.BadUTF8 > 0 {
				add("A character-encoding mismatch or a parser limit can make the result inconclusive.")
			}
			if j.Syntax+j.Trailing > 0 {
				add("A cut-off edit or more than one value in a document can explain a syntax error. This cannot establish permanent data loss.")
			}
		}
		if f.Size > maxFile || f.DecodedBytes > maxFile {
			add("The input exceeds the copy-repair size limit. Size alone does not prove corruption.")
		}
	}
	if len(possible) > 0 {
		a.alternatives = strings.Join(possible, "\r\n")
	}
	if f.approvedBackup() {
		a.heading = "Cleared for backup"
		a.action = "This approval covers the exact bytes you reviewed. Reopen review restores the original result."
		a.observed = f.approvalNote() + "\r\n" + a.observed
	} else if f.mayApprove() {
		a.action = "If you have checked this file, Clear review lets you back it up. The file stays unchanged."
	} else if f.Status == review || f.Status == notValidated {
		a.action += " Backup approval is unavailable until the file passes the required checks."
	}
	if reviewBlocks(f) {
		a.action = "A saved review blocks repair. Check the source and its saved decision before changing it."
	}
	return a
}
func (a assessment) body(f Finding, root, out string, matching earlierMatch) string {
	var lines []string
	add := func(title, body string) { lines = append(lines, title+"\r\n"+body) }
	proof := a.observed
	if f.Verification != "" {
		proof += "\r\n" + f.Verification
	}
	if f.VerifiedIssue {
		proof += "\r\nThe test establishes a format problem. Its cause and any missing content are unknown."
	}
	add("Evidence from this check", proof)
	add("What could be normal or temporary", a.alternatives)
	add("Risk of changing it", a.risk)
	if matching.Usable {
		add("Backup to compare", matching.path()+"\r\n"+matching.Detail)
	}
	if f.Database == nil {
		add("Where copies go", copiesHome(out)+"\r\nEach run has its own Originals folder. Repair shows the exact path before starting. Check and rescan do not save a permanent copy.")
	} else {
		add("Why copying is limited", "Only a temporary diagnostic is allowed for this result. Single-file repair, backup and replacement stay blocked.")
	}
	meta := fmt.Sprintf("%s\r\n%s    /    %d bytes", filepath.Join(root, f.Relative), f.Kind, f.Size)
	if f.Size == 0 && f.SHA256 == "" && f.Modified.IsZero() {
		meta = filepath.Join(root, f.Relative) + "\r\n" + f.Kind + "    /    Size unavailable"
	}
	if f.IndexMark != nil {
		meta += "    /    " + f.indexInfo()
	}
	if f.Reused {
		meta += "\r\nThis result came from the scan index. Rescan file for a fresh read."
	}
	if f.SHA256 != "" {
		meta += "\r\nSHA-256    " + f.SHA256
	}
	if f.Database != nil && f.Database.WALHash != "" {
		meta += "\r\nWAL SHA-256    " + f.Database.WALHash
	}
	add("File details", meta)
	return strings.Join(lines, "\r\n\r\n")
}

type rescanReceipt struct {
	root, name, line, detail string
}

func rescanMessage(before, after ScanResult, name string, at time.Time) rescanReceipt {
	get := func(s ScanResult) Finding {
		if i, ok := findRow(s, name); ok {
			return s.Findings[i]
		}
		return Finding{}
	}
	a, b := get(before), get(after)
	verdict := func(f Finding) string {
		if f.Relative == "" {
			return "Missing"
		}
		if f.Database != nil && f.Database.Passed {
			return "Snapshot passed"
		}
		return fileLabel(f)
	}
	state := verdict(a) + " → " + verdict(b)
	if verdict(a) == verdict(b) {
		state = "Same result · " + verdict(b)
	}
	data := "Bytes could not be compared."
	switch {
	case b.Relative == "":
		data = "The path is no longer present."
	case a.SHA256 != "" && b.SHA256 != "":
		if a.SHA256 == b.SHA256 {
			data = "Same file bytes."
		} else {
			data = "File bytes changed."
		}
	case b.SHA256 != "":
		data = "Fresh file hash available."
	case b.Database != nil:
		data = "Database check incomplete."
	}
	if a.Database != nil && b.Database != nil && (a.Database.Companions != b.Database.Companions || (a.Database.WALHash != "" && b.Database.WALHash != "" && a.Database.WALHash != b.Database.WALHash)) {
		data += " Database companions changed."
	}
	line := "Rescanned " + at.Local().Format("15:04:05") + "    /    " + state + "    /    " + data
	return rescanReceipt{after.Root, name, line, filepath.Base(name) + "    /    " + b.Detail}
}
