package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func digestPath(path string) (string, int64, error) {
	st, e := safeExisting(path, false)
	if e != nil {
		return "", 0, e
	}
	f, e := os.Open(path)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	a, e := f.Stat()
	if e != nil || !identityMatches(path, a) || a.Size() != st.Size() || !a.ModTime().Equal(st.ModTime()) {
		return "", 0, errors.New("File identity changed")
	}
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil {
		return "", n, e
	}
	if n != a.Size() || !unchanged(f, a) {
		return "", n, errors.New("File changed while hashing")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
func stageRaw(root string, f Finding, dst string) (string, error) {
	if e := safeMkdir(filepath.Dir(dst)); e != nil {
		return "", e
	}
	src, a, e := openChecked(root, f.Relative)
	if e != nil {
		return "", e
	}
	defer src.Close()
	prefix, e := prefixOf(src)
	if e != nil || mediaHeader(prefix) {
		return "", errors.New("Source unavailable or recognized binary media")
	}
	if a.Size() != f.Size || !a.ModTime().Equal(f.Modified) {
		return "", errors.New("Source changed since scan; rescan")
	}
	tmp, e := os.CreateTemp(filepath.Dir(dst), ".codex-recovery-stage-")
	if e != nil {
		return "", e
	}
	name := tmp.Name()
	success := false
	defer func() {
		tmp.Close()
		if !success {
			os.Remove(name)
		}
	}()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(tmp, h), src)
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return "", e
	}
	if n != a.Size() || !unchanged(src, a) || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return "", errors.New("Source changed since scan; staged copy discarded")
	}
	got, _, e := digestPath(name)
	if e != nil || got != f.SHA256 {
		return "", errors.New("Staged copy verification failed")
	}
	success = true
	return name, nil
}
func commitStage(stage, dst, hashNew, hashOld string) error {
	if hashOld != "" {
		h, _, e := digestPath(dst)
		if e != nil || h != hashOld {
			return errors.New("Existing backup changed; refused overwrite")
		}
	} else if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		return errors.New("Unexpected output collision")
	}
	if e := replaceStored(stage, dst, hashOld != ""); e != nil {
		return e
	}
	h, _, e := digestPath(dst)
	if e != nil || h != hashNew {
		return errors.New("Committed copy verification failed")
	}
	return nil
}
func copyRaw(root string, f Finding, dst string) error {
	if h, _, e := digestPath(dst); e == nil {
		if h == f.SHA256 {
			return nil
		}
		return errors.New("Existing preservation copy differs; refused overwrite")
	} else if !os.IsNotExist(e) {
		return e
	}
	stage, e := stageRaw(root, f, dst)
	if e != nil {
		return e
	}
	defer os.Remove(stage)
	return commitStage(stage, dst, f.SHA256, "")
}
func prefixFile(old, next string) (bool, error) {
	a, e := os.Open(old)
	if e != nil {
		return false, e
	}
	defer a.Close()
	b, e := os.Open(next)
	if e != nil {
		return false, e
	}
	defer b.Close()
	x, y := make([]byte, 256*1024), make([]byte, 256*1024)
	var last byte
	var nTotal int64
	for {
		n, e := io.ReadFull(a, x)
		if n > 0 {
			m, err := io.ReadFull(b, y[:n])
			if m != n || err != nil || !bytes.Equal(x[:n], y[:n]) {
				return false, nil
			}
			last = x[n-1]
			nTotal += int64(n)
		}
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			break
		}
		if e != nil {
			return false, e
		}
	}
	var extra [1]byte
	n, e := b.Read(extra[:])
	if e != nil && e != io.EOF {
		return false, e
	}
	return nTotal > 0 && n == 1 && (last == '\n' || extra[0] == '\n' || extra[0] == '\r'), nil
}
func reviewBlocks(f Finding) bool { return f.Decision == "PASSED" || f.Decision == "DEFERRED" }
func preserveMode(s ScanResult, out, mode string, progress func(string, int, int)) (Preservation, error) {
	p := Preservation{}
	dir, e := storeRoot(out, s.Root)
	if e != nil {
		return p, e
	}
	p.Folder = dir
	unlock, e := storeLock(dir)
	if e != nil {
		return p, e
	}
	defer unlock()
	decisions, e := readDecisions(dir)
	if e != nil {
		return p, e
	}
	for i, f := range s.Findings {
		if mode == "issues" && f.Status != partial && f.Status != backupNeeded {
			continue
		}
		if !f.CanBackup || f.SHA256 == "" {
			if mode == "all" || mode == "issues" {
				continue
			}
			p.Entries = append(p.Entries, Entry{Relative: f.Relative, Error: "No verified readable snapshot; rescan"})
			p.Errors++
			continue
		}
		if progress != nil {
			progress(f.Relative, i+1, len(s.Findings))
		}
		ent := Entry{Relative: f.Relative, SHA256: f.SHA256}
		err := func() error {
			fresh := inspectState(context.Background(), s.Root, f.Relative, nil)
			if !sameVerdict(f, fresh) || !fresh.CanBackup {
				return errors.New("Source changed or validation disagreed; rescan")
			}
			if d, ok := decisions[f.Relative]; ok && d.SHA256 == fresh.SHA256 {
				fresh.Decision = d.Decision
			} else {
				fresh.Decision = f.Decision
			}
			if streamTrusted(fresh) && (mode == "all" || mode == "backup") {
				dst := filepath.Join(dir, "backup", f.Relative)
				ent.Backup = dst
				if f.Kind == "TOML" {
					b, e := readState(s.Root, f.Relative)
					if e != nil || hash(b) != fresh.SHA256 {
						return errors.New("Config changed")
					}
					ent.Backup, ent.Note, e = promote(dir, f.Relative, b)
					if e != nil {
						return e
					}
					if h, _, er := digestPath(ent.Backup); er == nil {
						ent.BackupSHA256 = h
					}
					if ent.BackupSHA256 == fresh.SHA256 {
						return nil
					}
				}
				if f.Kind != "TOML" {
					old, _, er := digestPath(dst)
					if er == nil && old == fresh.SHA256 {
						ent.Note = "Unchanged; reused backup"
						ent.BackupSHA256 = old
						return nil
					}
					if er != nil && !os.IsNotExist(er) {
						return er
					}
					ent.BackupSHA256 = old
					allow := old == ""
					if old != "" {
						oldFinding := inspectState(context.Background(), filepath.Join(dir, "backup"), f.Relative, nil)
						if streamTrusted(oldFinding) && oldFinding.SHA256 == old && !compressed(f.Relative) {
							stage, e := stageRaw(s.Root, fresh, dst)
							if e != nil {
								return e
							}
							defer os.Remove(stage)
							ok, e := prefixFile(dst, stage)
							if e != nil {
								return e
							}
							if ok {
								if e = commitStage(stage, dst, fresh.SHA256, old); e != nil {
									return e
								}
								ent.Note = "Updated validated append-only backup in place"
								ent.BackupSHA256 = fresh.SHA256
								return nil
							}
						}
					}
					if allow {
						stage, e := stageRaw(s.Root, fresh, dst)
						if e != nil {
							return e
						}
						defer os.Remove(stage)
						if e = commitStage(stage, dst, fresh.SHA256, ""); e != nil {
							return e
						}
						ent.Note = "Created validated backup"
						ent.BackupSHA256 = fresh.SHA256
						return nil
					}
					ent.Note = "Existing backup retained: source differs, is shorter, compressed or prior copy is unverified"
				}
				if mode == "backup" {
					return nil
				} // legacy bulk mode preserves divergent bytes separately
			} else if mode == "backup" {
				return errors.New("Automated validation did not pass; existing backup unchanged")
			}
			if reviewBlocks(fresh) {
				ent.Note = "Manual pass/defer recorded; issue actions blocked, known-good backup retained"
				if mode == "all" || mode == "issues" {
					return nil
				}
				return errors.New(ent.Note)
			}
			issue := fresh.VerifiedIssue && (fresh.Status == partial || fresh.Status == backupNeeded)
			if (mode == "quarantine" || mode == "recover" || mode == "issues") && !issue {
				return errors.New("No independently verified issue; no quarantine or recovery")
			}
			if mode == "recover" && (fresh.Status != partial || fresh.Kind == "TOML" || fresh.NonObjects != 0 || (!fresh.Compressed && fresh.Encoding != "UTF-8" && fresh.Encoding != "UTF-8 BOM") || (fresh.Compressed && !streamUTF8(fresh.Encoding))) {
				return errors.New("No eligible intact object records to export; use earlier backup")
			}
			kind := "review"
			if issue {
				kind = "quarantine"
			}
			dst := filepath.Join(dir, kind, f.Relative, fresh.SHA256)
			if e := copyRaw(s.Root, fresh, dst); e != nil {
				return e
			}
			ent.Quarantine = dst
			if ent.Note == "" {
				ent.Note = "Original copied outside Codex; existing good backup unchanged"
			}
			prior := filepath.Join(dir, "backup", f.Relative)
			if h, _, e := digestPath(prior); e == nil {
				ent.Backup = prior
				ent.BackupSHA256 = h
			}
			if (mode == "recover" || mode == "all" || mode == "issues") && issue && fresh.Status == partial && fresh.NonObjects == 0 && fresh.Kind != "TOML" && streamUTF8(fresh.Encoding) {
				dst = filepath.Join(dir, "recovered", f.Relative, fresh.SHA256+".jsonl")
				if e := safeMkdir(filepath.Dir(dst)); e != nil {
					return e
				}
				tmp, e := os.CreateTemp(filepath.Dir(dst), ".codex-recovered-")
				if e != nil {
					return e
				}
				stage := tmp.Name()
				defer os.Remove(stage)
				h := sha256.New()
				writer := io.MultiWriter(tmp, h)
				actual := streamPass(context.Background(), s.Root, f.Relative, true, writer, nil)
				e = tmp.Sync()
				ce := tmp.Close()
				if e == nil {
					e = ce
				}
				if e != nil {
					return e
				}
				if !sameVerdict(fresh, actual) {
					return errors.New("Recovery re-verification failed; output discarded")
				}
				outputHash := hex.EncodeToString(h.Sum(nil))
				check, outputBytes, e := digestPath(stage)
				if e != nil || check != outputHash {
					return errors.New("Recovered staging hash mismatch")
				}
				// Independent re-parse of staged output: all records must be valid UTF-8 JSON objects.
				n, e := validateRecovered(stage)
				if e != nil || n != fresh.Valid {
					return errors.New("Recovered records failed validation")
				}
				if old, _, e := digestPath(dst); e == nil {
					if old != outputHash {
						return errors.New("Existing recovered output differs")
					}
				} else if !os.IsNotExist(e) {
					return e
				} else if e = commitStage(stage, dst, outputHash, ""); e != nil {
					return e
				}
				ent.Recovered = dst
				ent.Rejected = fresh.Rejected
				p.Generated = append(p.Generated, Generated{Relative: f.Relative, SourceHash: fresh.SHA256, Output: dst, OutputHash: outputHash, Valid: fresh.Valid, Invalid: fresh.Invalid, OutputBytes: outputBytes})
				ent.Note += fmt.Sprintf("; exported %d intact records, excluded %d invalid records (%d rejected bytes)", fresh.Valid, fresh.Invalid, fresh.RejectedBytes)
			}
			return nil
		}()
		if err != nil {
			ent.Error = err.Error()
			p.Errors++
		}
		p.Entries = append(p.Entries, ent)
	}
	return p, writeLatestManifest(filepath.Join(dir, "manifest.json"), struct {
		Version, Root, Mode string
		At                  time.Time
		Entries             []Entry
	}{version, s.Root, mode, time.Now(), p.Entries})
}
func streamUTF8(enc string) bool {
	return enc == "UTF-8" || enc == "UTF-8 BOM" || enc == "Zstandard / UTF-8" || enc == "Zstandard / UTF-8 BOM"
}
