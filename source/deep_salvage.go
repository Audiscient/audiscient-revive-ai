package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"codexrecovery.local/app/internal/zstd"
)

// These are processing budgets, never evidence of corruption. Originals are
// snapshotted before parsing; nothing in this mode is a live replacement.
const (
	deepSourceLimit       = int64(4) << 30
	deepDecodedLimit      = int64(1) << 30
	deepExtraOutputLimit  = int64(128) << 20
	deepArtifactLimit     = 2000
	deepDamageMapLimit    = 10000
	deepStringRecordLimit = 16 << 20
	deepCandidateLimit    = 8 << 20
	deepBlockLimit        = 4 << 20
	deepStringNodeLimit   = 100000
	deepFieldPathLimit    = 4096
	deepMetadataLimit     = int64(8) << 20
)

var errDeepFieldBudget = errors.New("JSON field extraction reached its depth/node budget")

type deepDamageEntry struct {
	Line, Offset, Bytes int64
	NULBytes            int
	Kind                string
	RawArtifact         string
	CandidateArtifact   string
	CandidateParses     bool
	Fragments           []string
}

type deepSalvager struct {
	ctx      context.Context
	stage    string
	result   SalvageResult
	extra    int64
	metadata int64
	serial   int
	warnings map[string]bool
	damage   []deepDamageEntry
}

func (d *deepSalvager) warn(s string) {
	if !d.warnings[s] {
		d.warnings[s] = true
		if len(d.result.Warnings) < 100 {
			d.result.Warnings = append(d.result.Warnings, s)
		}
	}
}

func (d *deepSalvager) limited(s string) {
	d.result.Complete = false
	d.warn(s)
}

func (d *deepSalvager) add(a SalvageArtifact, data []byte) (string, error) {
	if e := d.ctx.Err(); e != nil {
		return "", e
	}
	// Reserve room for the raw original, intact aggregate and damage map.
	if len(d.result.Artifacts) >= deepArtifactLimit-3 {
		d.limited("The 2,000-item export budget was reached. Further per-record artifacts were not written; the exact original remains preserved.")
		return "", nil
	}
	if d.extra+int64(len(data)) > deepExtraOutputLimit {
		d.limited("The 128 MiB supplementary-export budget was reached. Some fragments, candidates or code blocks were not written; the exact original remains preserved.")
		return "", nil
	}
	a.Source = d.result.Source
	a.SourceSHA256 = d.result.SourceSHA256
	// Source text is untrusted metadata too. Do not let large JSON keys,
	// fence labels or embedded filenames multiply across thousands of items.
	shorten := func(s string, limit int) string {
		v, shortened := deepBoundMetadata(s, limit)
		if shortened {
			d.limited("Some oversized labels or suggested paths were shortened in metadata, with their full-text SHA-256 recorded. The unshortened text remains in the preserved original.")
		}
		return v
	}
	a.Note = shorten(a.Note, 4096)
	a.OriginalPath = shorten(a.OriginalPath, 1024)
	a.Confidence = shorten(a.Confidence, 512)
	if a.Preview == "" && !strings.HasSuffix(a.Path, ".bin") {
		a.Preview = salvagePreview(data)
	}
	a.Preview = shorten(a.Preview, 24000)
	meta := int64(len(a.Source) + len(a.SourceSHA256) + len(a.OriginalPath) + len(a.Note) +
		len(a.Confidence) + len(a.Path) + len(a.Preview) + 512)
	if meta > deepMetadataLimit-d.metadata {
		d.limited("The 8 MiB supplementary-metadata budget was reached. Further per-record items were not added to the report; their source remains in the exact original.")
		return "", nil
	}
	written, e := writeSalvageArtifact(d.ctx, d.stage, a, data)
	if e != nil {
		return "", e
	}
	d.extra += written.Bytes
	d.metadata += meta
	d.result.Artifacts = append(d.result.Artifacts, written)
	return written.Path, nil
}

// Keep the limit in bytes (UTF-8 boundaries respected), with a fingerprint of
// the complete untrusted value so truncation is explicit rather than guessed.
func deepBoundMetadata(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	suffix := " [truncated; full-text SHA-256 " + hash([]byte(s)) + "]"
	n := limit - len(suffix)
	if n < 0 {
		return suffix, true
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + suffix, true
}

func (d *deepSalvager) name(dir, kind string, line int64, ext string) string {
	d.serial++
	return fmt.Sprintf("%s/line-%06d-%s-%05d.%s", dir, line, kind, d.serial, ext)
}

// deepSalvage is intentionally available without an actionable scan verdict:
// undecodable containers and unfinished records still deserve preservation and
// external review. The path must nevertheless satisfy the state allowlist.
func deepSalvage(ctx context.Context, root, rel, out string, progress func(string, int, int)) (SalvageResult, error) {
	return deepSalvageWithDecodedBudget(ctx, root, rel, out, progress, deepDecodedLimit)
}

// The explicit bounded worker also permits small, representative budget tests
// without allocating a gigabyte of test data.
func deepSalvageWithDecodedBudget(ctx context.Context, root, rel, out string, progress func(string, int, int), decodedBudget int64) (SalvageResult, error) {
	result := SalvageResult{Mode: "deep-salvage", Complete: true}
	if decodedBudget <= 0 || decodedBudget > deepDecodedLimit {
		return result, errors.New("Invalid deep-salvage decoded-data budget")
	}
	if e := ctx.Err(); e != nil {
		return result, e
	}
	root, e := safeRoot(root)
	if e != nil {
		return result, e
	}
	if kind := classify(rel); kind != "ROLLOUT" && kind != "JSONL" {
		return result, errors.New("File > Extract readable text works on selected session, history or index JSONL files. Use Session Recovery for configuration files")
	}
	source, _, e := statePath(root, rel)
	if e != nil {
		return result, e
	}
	result.Source = source
	// Honor the existing media exclusion before making a potentially large copy.
	f, _, e := openChecked(root, rel)
	if e != nil {
		return result, e
	}
	prefix, e := prefixOf(f)
	f.Close()
	if e != nil {
		return result, e
	}
	if mediaHeader(prefix) {
		return result, errors.New("Recognized binary/media content in a state filename; File > Extract readable text did not inspect or copy it")
	}
	base, stage, e := newSalvageStage(out, root, "deep-salvage")
	if e != nil {
		return result, e
	}
	defer os.RemoveAll(stage)
	if progress != nil {
		progress("Preserving the exact selected source (two stable reads)", 0, 0)
	}
	originalRel := "original/source.bin"
	original := filepath.Join(stage, filepath.FromSlash(originalRel))
	sha, size, e := snapshotSalvageSource(ctx, source, original, deepSourceLimit)
	if e != nil {
		return result, e
	}
	result.SourceSHA256 = sha
	result.Artifacts = append(result.Artifacts, SalvageArtifact{
		Path: originalRel, Kind: "original", Source: source, SourceSHA256: sha,
		OriginalPath: rel, Confidence: "Exact original bytes",
		Note:  "Full raw source, preserved before decoding. The .bin name prevents accidental execution; retain this copy even when the source is damaged.",
		Bytes: size, SHA256: sha,
	})
	d := &deepSalvager{ctx: ctx, stage: stage, result: result, warnings: map[string]bool{}}
	d.warn("All outputs are for external review. Valid JSON, extracted code and reconstruction candidates are not proof of a complete or usable Codex session; nothing is installed or executed.")
	d.warn("Record numbers are one-based. Byte offsets for decoded records and fragments are zero-based positions in the decoded stream, not compressed-file positions. Code offsets identify the containing record; field paths and block locations provide further provenance.")
	snapshot, e := os.Open(original)
	if e != nil {
		return result, e
	}
	defer snapshot.Close()
	finish := func() (SalvageResult, error) {
		// Windows may reject renaming a directory with an open descendant.
		// All interpretation is finished before the staging folder is committed.
		if e := snapshot.Close(); e != nil {
			return d.result, e
		}
		return finalizeSalvage(ctx, base, stage, d.result)
	}
	prefix, e = prefixOf(snapshot)
	if e != nil {
		return result, e
	}
	z := compressed(rel)
	if z != zstdMagic(prefix) {
		d.limited("The filename and compression header disagree. The raw original was preserved, but no encoding was guessed and no NUL bytes were removed.")
		d.result.Summary = []string{fmt.Sprintf("Preserved the complete %d-byte original.", size), "No decoded records were exported because the format is uncertain."}
		return finish()
	}
	var input io.Reader = &countedReader{ctx: ctx, r: snapshot}
	if z {
		input = zstd.NewReader(input)
	}
	// An outer context reader also checks cancellation between decoded reads.
	reader := bufio.NewReaderSize(&countedReader{ctx: ctx, r: input}, 256*1024)
	head, _ := reader.Peek(4096)
	if deepNonUTF8(head) {
		d.limited("The decoded data has a UTF-16/UTF-32 signature or an alternating-zero encoding pattern. These zeros may be encoding bytes. The original was preserved; byte deletion and UTF-8 fragment extraction were not attempted.")
		d.result.Summary = []string{fmt.Sprintf("Preserved the complete %d-byte original.", size), "Encoding needs review before text salvage."}
		return finish()
	}
	intactRel := "records/intact-records.jsonl"
	intactPath, e := salvageArtifactPath(stage, intactRel)
	if e != nil {
		return result, e
	}
	if e = safeMkdir(filepath.Dir(intactPath)); e != nil {
		return result, e
	}
	intact, e := os.OpenFile(intactPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return result, e
	}
	defer intact.Close()
	var offset, line int64
	var objects, rejected, blanks, nonObjects, zeroOnly, candidates, fragments, code, patches int
	decodeFailed := false
	streamFullyRead := false
	bomRemoved := false
	for {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		raw, readErr := nextLine(reader)
		if errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
			return result, readErr
		}
		if errors.Is(readErr, errLongRecord) {
			d.limited("A record exceeded 64 MiB. Processing stopped at that record; earlier exports and the complete raw original are available.")
			break
		}
		if len(raw) == 0 && readErr == io.EOF {
			streamFullyRead = true
			break
		}
		if offset+int64(len(raw)) > decodedBudget {
			d.limited(fmt.Sprintf("The %d-byte decoded-data budget was reached. Remaining records were not processed; the complete raw original is available.", decodedBudget))
			break
		}
		if len(raw) > 0 {
			line++
			start := offset
			recordStart := start
			recordRaw := raw
			offset += int64(len(raw))
			originalLen := len(raw)
			if line == 1 && bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
				raw = raw[3:]
				start += 3
				bomRemoved = true
				d.warn("A leading UTF-8 BOM was omitted from the intact-record export. It remains present in the exact original.")
			}
			body := bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\r'})
			if len(bytes.Trim(body, " \t\r")) == 0 {
				blanks++
			} else if objectRecord(body) {
				if _, e = intact.Write(raw); e != nil {
					return result, e
				}
				if len(raw) == 0 || raw[len(raw)-1] != '\n' {
					if _, e = intact.Write([]byte{'\n'}); e != nil {
						return result, e
					}
				}
				objects++
				old := len(d.result.Artifacts)
				if e = d.extractRecord(body, line, start, false); e != nil {
					return result, e
				}
				for _, a := range d.result.Artifacts[old:] {
					if a.Kind == "code" || a.Kind == "file-content" {
						code++
					} else if a.Kind == "patch" {
						patches++
					}
				}
			} else if salvageDuplicate(body) {
				// Keep every value in a separate, review-only artifact. Never
				// choose a winner by decoding duplicate keys into a Go map.
				nonObjects++
				d.warn(fmt.Sprintf("Line %d has duplicate JSON keys. Check its exact text in records/ambiguous.", line))
				_, e = d.add(SalvageArtifact{Path: d.name("records/ambiguous", "json", line, "txt"), Kind: "ambiguous-json", Line: line, Offset: start, Confidence: "Review duplicate keys", Note: "All members retained. No value was selected for a duplicate key."}, raw)
				if e != nil {
					return result, e
				}
				if e = d.extractRecord(body, line, start, false); e != nil {
					return result, e
				}
			} else if recordValid(body, false) && recordValid(body, true) {
				nonObjects++
				_, e = d.add(SalvageArtifact{
					Path: d.name("records/other-values", "json", line, "txt"), Kind: "other-json",
					Line: line, Offset: start, Confidence: "Valid JSON value",
					Note: "This is syntactically valid JSON but not an object record. It was retained separately, without treating literal null as corruption.",
				}, raw)
				if e != nil {
					return result, e
				}
			} else {
				rejected++
				entry := deepDamageEntry{Line: line, Offset: recordStart, Bytes: int64(originalLen), NULBytes: bytes.Count(body, []byte{0}), Kind: "Rejected record"}
				if zeroPaddingRecord(body) {
					zeroOnly++
					entry.Kind = "NUL/whitespace only; no readable payload"
				}
				entry.RawArtifact, e = d.add(SalvageArtifact{
					Path: d.name("records/rejected", "original", line, "bin"), Kind: "rejected-record",
					Line: line, Offset: recordStart, Confidence: "Exact rejected record bytes",
					Note:    "Original bytes of this physical record. Invalid syntax does not establish how much original information is missing. See the fragment and candidate items separately.",
					Preview: salvagePreview(recordRaw),
				}, recordRaw)
				if e != nil {
					return result, e
				}
				if !zeroPaddingRecord(body) && !deepNonUTF8(body) {
					entry.Fragments, e = d.extractFragments(body, line, start)
					if e != nil {
						return result, e
					}
					fragments += len(entry.Fragments)
					if entry.NULBytes > 0 && utf8.Valid(body) {
						if len(body) > deepCandidateLimit {
							d.limited("NUL-removal trials are limited to 8 MiB per damaged record. Larger records are retained as original bytes and separate readable spans.")
						} else {
							clean := bytes.ReplaceAll(body, []byte{0}, nil)
							if len(bytes.TrimSpace(clean)) > 0 {
								entry.CandidateParses = objectRecord(clean)
								note := fmt.Sprintf("Trial removed %d raw NUL bytes from record %d. ", entry.NULBytes, line)
								if entry.CandidateParses {
									note += "The result parses as a JSON object. Deleted bytes may have replaced meaningful characters; parsing is not proof of restoration."
								} else {
									note += "The result still does not parse as a JSON object. This is a trial for comparison, not a recovered record."
								}
								entry.CandidateArtifact, e = d.add(SalvageArtifact{
									Path: d.name("candidates/nul-removal", "candidate", line, "txt"), Kind: "nul-candidate",
									Line: line, Offset: start, Confidence: "Untrusted reconstruction candidate",
									Note: note,
								}, clean)
								if e != nil {
									return result, e
								}
								if entry.CandidateArtifact != "" {
									candidates++
									if entry.CandidateParses {
										old := len(d.result.Artifacts)
										if e = d.extractRecord(clean, line, start, true); e != nil {
											return result, e
										}
										for _, a := range d.result.Artifacts[old:] {
											if a.Kind == "code-candidate" || a.Kind == "file-candidate" {
												code++
											} else if a.Kind == "patch-candidate" {
												patches++
											}
										}
									}
								}
							}
						}
					}
				} else if !zeroPaddingRecord(body) {
					d.warn("At least one rejected record has an ambiguous UTF-16/UTF-32 pattern. Its raw bytes were retained, but no NUL removal or text-fragment extraction was attempted for that record.")
				}
				if len(d.damage) < deepDamageMapLimit {
					d.damage = append(d.damage, entry)
				} else {
					d.limited("The detailed damage map is capped at 10,000 rejected records. Summary counts continue, and the full original is preserved.")
				}
			}
			if progress != nil && (line == 1 || line%100 == 0) {
				progress(fmt.Sprintf("Reading decoded record %d; %d intact objects, %d rejected", line, objects, rejected), int(line), 0)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				decodeFailed = true
				d.limited("Reading stopped before the stream could be verified: " + readErr.Error() + ". Exported decoded bytes are a partial, unverified reading; the complete raw original is preserved.")
			} else {
				streamFullyRead = true
			}
			break
		}
	}
	if !streamFullyRead && !decodeFailed {
		d.warn("Processing stopped before end-of-stream. Exports are a partial reading; the full compressed container, if present, was not verified.")
	}
	if e = intact.Sync(); e != nil {
		return result, e
	}
	if e = intact.Close(); e != nil {
		return result, e
	}
	if objects > 0 {
		h, n, e := digestSalvagePath(ctx, intactPath)
		if e != nil {
			return result, e
		}
		note := fmt.Sprintf("%d JSON-valid object records, retained in source order. Existing line endings are preserved; a final LF is added only when the last exported record lacks one. Missing and uncertain records are not inserted.", objects)
		if bomRemoved {
			note += " The initial UTF-8 BOM is excluded."
		}
		confidence := "Whole JSON-valid records; review session completeness"
		if decodeFailed {
			confidence = "JSON-valid records from an unverified partial decode"
			note += " The compressed stream did not pass complete decoding; do not treat these bytes as verified original content."
		} else if !streamFullyRead {
			confidence = "JSON-valid records from a partial stream read"
			note += " Processing did not reach end-of-stream. The complete compressed container, if present, has not been verified."
		}
		d.result.Artifacts = append(d.result.Artifacts, SalvageArtifact{
			Path: intactRel, Kind: "intact-records", Source: source, SourceSHA256: sha,
			Confidence: confidence, Note: note, Bytes: n, SHA256: h,
			Preview: fmt.Sprintf("%d complete JSON object records. Use the file export for the full contents; this report does not load an entire session into memory.", objects),
		})
	} else {
		os.Remove(intactPath)
	}
	if len(d.damage) > 0 {
		data, e := json.MarshalIndent(d.damage, "", "  ")
		if e != nil {
			return result, e
		}
		// The map has its own bounded entry count; keep it even when the ordinary
		// fragment budget has been exhausted.
		a, e := writeSalvageArtifact(ctx, stage, SalvageArtifact{
			Path: "records/damage-map.json", Kind: "damage-map", Source: source, SourceSHA256: sha,
			Confidence: "Observed locations and extraction results",
			Note:       "Positions refer to decoded bytes. A candidate parsing successfully does not prove that original content was restored.",
		}, append(data, '\n'))
		if e != nil {
			return result, e
		}
		d.result.Artifacts = append(d.result.Artifacts, a)
	}
	if !streamFullyRead {
		for i := range d.result.Artifacts {
			a := &d.result.Artifacts[i]
			if a.Kind != "original" && a.Kind != "intact-records" && a.Kind != "damage-map" {
				a.Confidence += "; container/stream not verified"
				a.Note += " Processing did not reach end-of-stream; this extracted reading is not proof of the original content or complete container integrity."
			}
		}
	}
	d.result.Summary = []string{
		fmt.Sprintf("Preserved the complete %d-byte original; source SHA-256 was verified across two reads.", size),
		fmt.Sprintf("Examined %d physical records and %d decoded bytes: %d complete JSON objects, %d other valid JSON values, %d rejected records and %d blank lines.", line, offset, objects, nonObjects, rejected, blanks),
		fmt.Sprintf("Exported %d readable spans, %d NUL-removal trials, %d code/file-content items and %d complete patch texts.", fragments, candidates, code, patches),
		fmt.Sprintf("%d rejected records contained only NUL/whitespace. No text was invented for them.", zeroOnly),
		"Original source and project files were left unchanged. Reconstructed candidates are kept separate from intact records.",
	}
	if progress != nil {
		progress("Verifying exports and writing the local review report", int(line), int(line))
	}
	return finish()
}

// Detect known encoding signatures and strong alternating-zero patterns without
// interpreting those zeros as damage. The sample need not have an even length.
func deepNonUTF8(b []byte) bool {
	if bytes.HasPrefix(b, []byte{0xff, 0xfe}) || bytes.HasPrefix(b, []byte{0xfe, 0xff}) ||
		bytes.HasPrefix(b, []byte{0, 0, 0xfe, 0xff}) {
		return true
	}
	if len(b) > 4096 {
		b = b[:4096]
	}
	b = b[:len(b)/2*2]
	if len(b) < 8 {
		return false
	}
	even, odd := 0, 0
	for i, c := range b {
		if c == 0 {
			if i%2 == 0 {
				even++
			} else {
				odd++
			}
		}
	}
	pairs := len(b) / 2
	if (even*5 >= pairs*3 && odd*10 <= pairs) || (odd*5 >= pairs*3 && even*10 <= pairs) {
		return true
	}
	// BOM-less ASCII UTF-32 has three mostly-zero byte lanes. Those bytes
	// encode characters; they are not evidence that NUL deletion is a repair.
	if groups := len(b) / 4; groups >= 4 {
		var zero [4]int
		for i, c := range b[:groups*4] {
			if c == 0 {
				zero[i%4]++
			}
		}
		little := zero[0]*10 <= groups && zero[1]*5 >= groups*3 && zero[2]*5 >= groups*3 && zero[3]*5 >= groups*3
		big := zero[3]*10 <= groups && zero[0]*5 >= groups*3 && zero[1]*5 >= groups*3 && zero[2]*5 >= groups*3
		return little || big
	}
	return false
}

func (d *deepSalvager) extractFragments(body []byte, line, offset int64) ([]string, error) {
	var paths []string
	start := -1
	emit := func(end int) error {
		if start < 0 {
			return nil
		}
		part := body[start:end]
		if len(bytes.TrimSpace(part)) == 0 {
			start = -1
			return nil
		}
		if len(part) > deepBlockLimit {
			d.limited("Readable spans larger than 4 MiB are not duplicated as fragment files. Their bytes remain in the rejected record and complete original.")
			start = -1
			return nil
		}
		p, e := d.add(SalvageArtifact{
			Path: d.name("fragments", "span", line, "txt"), Kind: "fragment",
			Line: line, Offset: offset + int64(start), Confidence: "Exact readable span; incomplete record",
			Note: fmt.Sprintf("Decoded-byte range [%d, %d). UTF-8 bytes copied exactly. Gaps and other spans are kept separate; this fragment has not been joined or repaired.", offset+int64(start), offset+int64(end)),
		}, part)
		if p != "" {
			paths = append(paths, p)
		}
		start = -1
		return e
	}
	lastCheck := -65536
	for i := 0; i < len(body); {
		if i-lastCheck >= 65536 {
			if e := d.ctx.Err(); e != nil {
				return paths, e
			}
			lastCheck = i
		}
		r, n := utf8.DecodeRune(body[i:])
		gap := (r == utf8.RuneError && n == 1) || r == 0 ||
			(unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n')
		if gap {
			if e := emit(i); e != nil {
				return paths, e
			}
		} else if start < 0 {
			start = i
		}
		i += n
	}
	if e := emit(len(body)); e != nil {
		return paths, e
	}
	return paths, nil
}

// Token walking preserves duplicate JSON keys and avoids treating arbitrary
// numbers as floating point. String values are decoded, never executed.
func deepWalkStrings(ctx context.Context, data []byte, prefix string, fn func(string, string) error) error {
	if len(prefix) > deepFieldPathLimit {
		return errDeepFieldBudget
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	nodes := 0
	var walk func(string, int) error
	walk = func(p string, depth int) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		nodes++
		if depth > 64 || nodes > deepStringNodeLimit {
			return errDeepFieldBudget
		}
		t, e := dec.Token()
		if e != nil {
			return e
		}
		switch v := t.(type) {
		case string:
			return fn(p, v)
		case json.Delim:
			switch v {
			case '{':
				for dec.More() {
					key, e := dec.Token()
					if e != nil {
						return e
					}
					k, ok := key.(string)
					if !ok {
						return errors.New("Unexpected non-string JSON key")
					}
					// Bound before quoting/concatenating: quoting control-heavy
					// keys can expand them, and descendants repeat the path.
					if len(k) > deepFieldPathLimit-len(p)-4 {
						return errDeepFieldBudget
					}
					quoted := strconv.Quote(k)
					if len(p)+len(quoted)+2 > deepFieldPathLimit {
						return errDeepFieldBudget
					}
					if e = walk(p+"["+quoted+"]", depth+1); e != nil {
						return e
					}
				}
				t, e = dec.Token()
				if e != nil || t != json.Delim('}') {
					return errors.New("Unclosed JSON object")
				}
			case '[':
				for i := 0; dec.More(); i++ {
					index := "[" + strconv.Itoa(i) + "]"
					if len(p)+len(index) > deepFieldPathLimit {
						return errDeepFieldBudget
					}
					if e = walk(p+index, depth+1); e != nil {
						return e
					}
				}
				t, e = dec.Token()
				if e != nil || t != json.Delim(']') {
					return errors.New("Unclosed JSON array")
				}
			default:
				return errors.New("Unexpected JSON delimiter")
			}
		}
		return nil
	}
	return walk(prefix, 0)
}

func (d *deepSalvager) extractRecord(body []byte, line, offset int64, candidate bool) error {
	if len(body) > deepStringRecordLimit {
		d.limited("Code/string extraction is limited to records of 16 MiB. Larger intact records remain in the intact-record export and exact original.")
		return nil
	}
	e := deepWalkStrings(d.ctx, body, "$", func(field, text string) error {
		return d.extractText(text, field, line, offset, candidate, 0)
	})
	if e != nil {
		if d.ctx.Err() != nil {
			return d.ctx.Err()
		}
		if errors.Is(e, errDeepFieldBudget) {
			d.limited("Some JSON string fields could not be inspected within the depth/node/4 KiB field-path budget. Their original record bytes were retained.")
		} else {
			return e
		}
	}
	return nil
}

type deepTextBlock struct {
	Data, Language, Suggested string
	Start                     int
	Kind                      string
}

func deepLines(s string) []struct {
	Start, End int
	Text       string
} {
	var out []struct {
		Start, End int
		Text       string
	}
	for pos := 0; pos < len(s); {
		end := strings.IndexByte(s[pos:], '\n')
		if end < 0 {
			end = len(s)
		} else {
			end += pos + 1
		}
		out = append(out, struct {
			Start, End int
			Text       string
		}{pos, end, strings.TrimSuffix(strings.TrimSuffix(s[pos:end], "\n"), "\r")})
		pos = end
	}
	return out
}

func deepFenceMarker(s string) (byte, int, string, bool) {
	nspace := 0
	for nspace < len(s) && s[nspace] == ' ' {
		nspace++
	}
	if nspace > 3 || nspace == len(s) {
		return 0, 0, "", false
	}
	s = s[nspace:]
	c := s[0]
	if c != byte(96) && c != '~' {
		return 0, 0, "", false
	}
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	tail := strings.TrimSpace(s[n:])
	if c == byte(96) && strings.ContainsRune(tail, rune(96)) {
		return 0, 0, "", false
	}
	return c, n, tail, true
}

func deepTextBlocks(text string) []deepTextBlock {
	// Bound line metadata as well as data size: a huge field containing mostly
	// newlines is not permitted to allocate an unbounded slice of line records.
	if len(text) > deepStringRecordLimit || strings.Count(text, "\n") > 100000 {
		return nil
	}
	lines := deepLines(text)
	var result []deepTextBlock
	for i := 0; i < len(lines); i++ {
		c, n, info, ok := deepFenceMarker(lines[i].Text)
		if !ok {
			continue
		}
		closed := false
		for j := i + 1; j < len(lines); j++ {
			closeChar, closeN, tail, closing := deepFenceMarker(lines[j].Text)
			if closing && closeChar == c && closeN >= n && tail == "" {
				if lines[j].Start > lines[i].End {
					result = append(result, deepTextBlock{
						Data: text[lines[i].End:lines[j].Start], Language: info,
						Start: lines[i].End, Kind: "code",
					})
				}
				i = j
				closed = true
				break
			}
		}
		if !closed {
			break // The remaining text belongs to this unfinished fenced block.
		}
	}
	// Add-file patches carry explicit full-file text. Update hunks are retained
	// only as patches; they are never represented as complete project files.
	for i := 0; i < len(lines); i++ {
		if lines[i].Text != "*** Begin Patch" {
			continue
		}
		end := i + 1
		for end < len(lines) && lines[end].Text != "*** End Patch" {
			end++
		}
		if end == len(lines) {
			break
		}
		result = append(result, deepTextBlock{Data: text[lines[i].Start:lines[end].End], Start: lines[i].Start, Kind: "patch"})
		for j := i + 1; j < end; j++ {
			const marker = "*** Add File: "
			if !strings.HasPrefix(lines[j].Text, marker) {
				continue
			}
			target := strings.TrimSpace(strings.TrimPrefix(lines[j].Text, marker))
			if target == "" {
				continue
			}
			var b strings.Builder
			valid := true
			k := j + 1
			for k < end && !strings.HasPrefix(lines[k].Text, "*** ") {
				if !strings.HasPrefix(lines[k].Text, "+") {
					valid = false
					break
				}
				b.WriteString(strings.TrimPrefix(lines[k].Text, "+"))
				b.WriteByte('\n')
				k++
			}
			if valid && k > j+1 {
				result = append(result, deepTextBlock{Data: b.String(), Suggested: target, Start: lines[j].Start, Kind: "file-content"})
			}
		}
		i = end
	}
	return result
}

func (d *deepSalvager) extractText(text, field string, line, offset int64, candidate bool, nested int) error {
	if e := d.ctx.Err(); e != nil {
		return e
	}
	if len(text) > deepStringRecordLimit || strings.Count(text, "\n") > 100000 {
		d.limited("A decoded JSON string exceeded the 16 MiB / 100,000-line extraction budget. Its enclosing original record is preserved.")
		return nil
	}
	for _, block := range deepTextBlocks(text) {
		if len(block.Data) > deepBlockLimit {
			d.limited("A code/file/patch block exceeded 4 MiB and was not duplicated as a separate item. Its enclosing record remains preserved.")
			continue
		}
		kind := block.Kind
		confidence := "Decoded from an intact JSON string; review before use"
		dir := "code/intact"
		if kind == "patch" {
			dir = "patches/intact"
		}
		if candidate {
			confidence = "Untrusted content from a NUL-removal candidate"
			dir = "code/candidates"
			switch kind {
			case "code":
				kind = "code-candidate"
			case "file-content":
				kind = "file-candidate"
			case "patch":
				kind = "patch-candidate"
				dir = "patches/candidates"
			}
		}
		suggested, shortenedPath := deepBoundMetadata(block.Suggested, 1024)
		language, shortenedLabel := deepBoundMetadata(block.Language, 256)
		if shortenedPath || shortenedLabel {
			d.limited("Some oversized labels or suggested paths were shortened in metadata, with their full-text SHA-256 recorded. The unshortened text remains in the preserved original.")
		}
		note := fmt.Sprintf("JSON field %s; block starts at byte %d in that decoded string. ", field, block.Start)
		switch block.Kind {
		case "file-content":
			note += "Extracted the '+' payload of a complete Add File patch section; each patch line becomes a file line ending in LF. The patch's target path is metadata only and was not used as a destination. The logged proposal may never have been applied."
		case "patch":
			note += "Complete patch text preserved for review. Update hunks are not full files. No patch was applied."
		default:
			note += "Complete fenced block, with its surrounding delimiters removed. It may be an example or proposal rather than the actual project file."
			if language != "" {
				note += " Fence label: " + language
			}
		}
		if candidate {
			note += " Raw NUL removal changed this record. Missing characters and altered meaning may remain even though its JSON parses."
		}
		_, e := d.add(SalvageArtifact{
			Path: d.name(dir, block.Kind, line, "txt"), Kind: kind, OriginalPath: suggested,
			Line: line, Offset: offset, Confidence: confidence, Note: note,
		}, []byte(block.Data))
		if e != nil {
			return e
		}
	}
	// Tool arguments are often JSON encoded inside a JSON string. Decode at
	// most two such layers, and record the layer explicitly in the field path.
	if nested < 2 && len(text) <= deepCandidateLimit {
		b := []byte(strings.TrimSpace(text))
		if len(b) > 0 && (b[0] == '{' || b[0] == '[') && (recordValid(b, true) || salvageDuplicate(b)) {
			e := deepWalkStrings(d.ctx, b, field+"::<decoded-json>", func(p, value string) error {
				return d.extractText(value, p, line, offset, candidate, nested+1)
			})
			if e != nil {
				if d.ctx.Err() != nil {
					return d.ctx.Err()
				}
				if errors.Is(e, errDeepFieldBudget) {
					d.limited("Nested JSON tool-argument extraction reached its depth/node/field-path budget. The enclosing original record is preserved.")
				} else {
					return e
				}
			}
		}
	}
	return nil
}
