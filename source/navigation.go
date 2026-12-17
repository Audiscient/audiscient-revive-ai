package main

import (
	"bytes"
	"codexrecovery.local/app/internal/zstd"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Filter the existing scan snapshot, not the filesystem. Indices always refer
// to the original unfiltered Findings slice, including for live actions.
func matchingFindings(s ScanResult, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	q = strings.ReplaceAll(q, "\\", "/")
	var out []int
	for i, f := range s.Findings {
		hay := strings.ToLower(strings.ReplaceAll(filepath.Join(s.Root, f.Relative), "\\", "/") + " " + f.Status + " " + f.Kind + " " + f.Encoding + " " + f.Pattern + " " + f.Detail + " " + f.Decision)
		if q == "" || strings.Contains(hay, q) {
			out = append(out, i)
		}
	}
	return out
}

// A manual pass/defer is an acknowledgement, not a successful validation.
func pendingAction(f Finding) bool {
	return f.Status != healthy && f.Decision != "PASSED" && f.Decision != "DEFERRED" && f.Decision != "DEFERRED THIS SCAN"
}
func pendingMatches(s ScanResult, query string, pendingOnly bool) []int {
	matches := matchingFindings(s, query)
	if !pendingOnly {
		return matches
	}
	filtered := make([]int, 0, len(matches))
	for _, i := range matches {
		if pendingAction(s.Findings[i]) {
			filtered = append(filtered, i)
		}
	}
	return filtered
}
func shortAction(f Finding) string {
	if f.Decision == "PASSED" {
		return "Reviewed / passed"
	}
	if f.Decision == "DEFERRED" || f.Decision == "DEFERRED THIS SCAN" {
		return "Deferred"
	}
	switch f.Status {
	case healthy:
		return "No repair"
	case partial:
		if !f.VerifiedIssue {
			return "Verify again"
		}
		return "Export intact records"
	case backupNeeded:
		if f.PriorBackupSHA256 != "" {
			return "Review prior backup"
		}
		return "Find earlier backup"
	case inaccessible:
		return "Retry access"
	case changed:
		return "Recheck when idle"
	case notValidated:
		return "Not validated"
	default:
		return "Inspect / review"
	}
}
func eligibleRestore(f Finding) bool {
	return f.VerifiedIssue && !reviewBlocks(f) && f.PriorBackupSHA256 != "" && f.PriorBackupSize > 0 && f.PriorBackupSize <= maxFile && f.Size <= maxFile && !compressed(f.Relative) && f.Encoding == "UTF-8" && (f.Kind == "ROLLOUT" || f.Kind == "TOML")
}

const viewerPageBytes = 32 * 1024

type textView struct {
	Path, Encoding, Notice string
	Data                   []byte
	Starts                 []int
	Large                  bool
	Size                   int64
	ModTime                int64
	Root, Relative         string
}

// No file writes; use the same guarded allowlist and media-header checks as scan.
// Viewable independently of scan verdict; never open paths outside the allowlist.
// Stale snapshots are labeled, and recovery always re-verifies independently.
func loadTextView(s ScanResult, finding Finding) (*textView, error) {
	file, st, err := openChecked(s.Root, finding.Relative)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	prefix, err := prefixOf(file)
	if err != nil {
		return nil, err
	}
	if mediaHeader(prefix) {
		return nil, errBinary
	}
	z := compressed(finding.Relative)
	if z != zstdMagic(prefix) && (z || zstdMagic(prefix)) {
		return nil, fmt.Errorf("Extension/header mismatch; use Explorer to inspect the original")
	}
	notice := "Read-only. Raw controls and invalid bytes are displayed as \\xNN; JSON escapes remain literal."
	if finding.SHA256 == "" {
		notice += " File not validated; preview is not proof of integrity."
	} else if !finding.Modified.Equal(st.ModTime()) || finding.Size != st.Size() {
		notice += " FILE CHANGED SINCE SCAN: rescan before recovery."
	}
	v := &textView{Path: file.Name(), Notice: notice, Root: s.Root, Relative: finding.Relative, Size: st.Size(), ModTime: st.ModTime().UnixNano()}
	if z {
		b, e := io.ReadAll(io.LimitReader(zstd.NewReader(file), 16*1024*1024+1))
		if e != nil {
			return nil, fmt.Errorf("Compressed preview unavailable: %w", e)
		}
		if len(b) > 16*1024*1024 {
			b = b[:16*1024*1024]
			v.Notice += " First 16 MiB of decompressed data only. Full scan diagnostics remain available."
		}
		v.Encoding = "Zstandard / UTF-8 preview"
		v.Data = b
		v.Starts = pageStarts(b, viewerPageBytes)
		return v, nil
	}
	if st.Size() > 2*1024*1024 {
		_, enc, _ := decode(prefix)
		v.Encoding = enc
		if enc == "UTF-8" || enc == "UTF-8 BOM" {
			v.Large = true
			v.Notice += " Pages read directly from disk; no full-file allocation. Content may change; stale pages are blocked."
			return v, nil
		}
		b, e := io.ReadAll(io.LimitReader(file, 1024*1024))
		if e != nil {
			return nil, e
		}
		body, _, e := decode(b)
		if e != nil {
			body = b
		}
		v.Data = body
		v.Starts = pageStarts(body, viewerPageBytes)
		v.Notice += " Nonstandard encoding: first 1 MiB only."
		return v, nil
	}
	b, err := io.ReadAll(io.LimitReader(file, 2*1024*1024+1))
	if err != nil || int64(len(b)) != st.Size() || !unchanged(file, st) {
		return nil, fmt.Errorf("File changed during preview")
	}
	body, enc, err := decode(b)
	v.Encoding = enc
	if err != nil {
		body = b
		v.Notice += " Encoding could not be decoded; showing raw bytes."
	}
	if finding.SHA256 != "" && hash(b) != finding.SHA256 && !strings.Contains(v.Notice, "CHANGED SINCE SCAN") {
		v.Notice += " FILE CHANGED SINCE SCAN: rescan before recovery."
	}
	v.Data = body
	v.Starts = pageStarts(body, viewerPageBytes)
	return v, nil
}
func (v *textView) pages() int {
	if v.Large {
		return int((v.Size + viewerPageBytes - 1) / viewerPageBytes)
	}
	return len(v.Starts)
}
func (v *textView) diskPage(i int) string {
	file, st, e := openChecked(v.Root, v.Relative)
	if e != nil {
		return "Preview unavailable: " + e.Error()
	}
	defer file.Close()
	if st.Size() != v.Size || st.ModTime().UnixNano() != v.ModTime {
		return "File changed; close the viewer and rescan."
	}
	p, e := prefixOf(file)
	if e != nil || mediaHeader(p) || zstdMagic(p) {
		return "Preview blocked: file type changed."
	}
	boundary := func(off int64) int64 {
		if off <= 0 || off >= v.Size {
			return off
		}
		var b [5]byte
		start := off - 4
		if start < 0 {
			start = 0
		}
		n, _ := file.ReadAt(b[:], start)
		idx := int(off - start)
		if idx >= n {
			return off
		}
		if idx > 0 && b[idx] == '\n' && b[idx-1] == '\r' {
			return off - 1
		}
		for idx > 0 && !utf8.RuneStart(b[idx]) && int(off-start)-idx < 3 {
			idx--
		}
		return start + int64(idx)
	}
	start, end := boundary(int64(i)*viewerPageBytes), boundary(min(int64(i+1)*viewerPageBytes, v.Size))
	if end < start {
		return "Invalid page boundary"
	}
	b := make([]byte, int(end-start))
	n, e := file.ReadAt(b, start)
	if e != nil && e != io.EOF {
		return "Preview error: " + e.Error()
	}
	if !unchanged(file, st) {
		return "File changed while reading this page; rescan."
	}
	return displayBytes(b[:n])
}

// Prefer line boundaries; never split a valid UTF-8 rune or CRLF pair.
func pageStarts(b []byte, limit int) []int {
	if limit < 8 {
		limit = 8
	}
	starts := []int{0}
	for pos := 0; pos < len(b); {
		end := pos + limit
		if end >= len(b) {
			break
		}
		if i := bytes.LastIndexByte(b[pos:end], '\n'); i >= limit/2 {
			end = pos + i + 1
		} else {
			for end > pos && !utf8.RuneStart(b[end]) && end > pos+limit-4 {
				end--
			}
			if end > pos && b[end-1] == '\r' && b[end] == '\n' {
				end--
			}
			if end <= pos {
				end = pos + limit
			}
		}
		starts = append(starts, end)
		pos = end
	}
	return starts
}

// Win32 EDIT expects CRLF and cannot represent embedded NUL. Escapes are for
// display only; never write this representation back to the source.
func displayBytes(b []byte) string {
	var s strings.Builder
	for len(b) > 0 {
		c, n := utf8.DecodeRune(b)
		if c == utf8.RuneError && n == 1 {
			fmt.Fprintf(&s, "\\x%02X", b[0])
			b = b[1:]
			continue
		}
		switch c {
		case '\n':
			s.WriteString("\r\n")
		case '\r':
			if len(b) > 1 && b[1] == '\n' {
				s.WriteString("\r\n")
				n++
			} else {
				s.WriteString("\\x0D")
			}
		case '\t':
			s.WriteRune(c)
		case 0x85, 0x2028, 0x2029:
			fmt.Fprintf(&s, `\u%04X`, c)
		default:
			if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
				if c <= 255 {
					fmt.Fprintf(&s, "\\x%02X", c)
				} else {
					fmt.Fprintf(&s, "\\u%04X", c)
				}
			} else {
				s.WriteRune(c)
			}
		}
		b = b[n:]
	}
	return s.String()
}
func (v *textView) page(i int) string {
	if i < 0 || i >= v.pages() {
		return ""
	}
	if v.Large {
		return v.diskPage(i)
	}
	end := len(v.Data)
	if i+1 < len(v.Starts) {
		end = v.Starts[i+1]
	}
	return displayBytes(v.Data[v.Starts[i]:end])
}

// Limit Win32 list insertion work per UI event. Indices still identify the
// exact original findings; paging never re-scans files.
const resultsPageSize = 200

func resultsPage(indices []int, page int) (visible []int, current, pages int) {
	pages = (len(indices) + resultsPageSize - 1) / resultsPageSize
	if pages == 0 {
		return nil, 0, 0
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	end := (page + 1) * resultsPageSize
	if end > len(indices) {
		end = len(indices)
	}
	return indices[page*resultsPageSize : end], page, pages
}
