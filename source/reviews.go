package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type ReviewDecision struct {
	SHA256, Decision string
	At               time.Time
}

func readDecisions(dir string) (map[string]ReviewDecision, error) {
	p := filepath.Join(dir, "reviews.json")
	m := map[string]ReviewDecision{}
	st, e := safeExisting(p, false)
	if os.IsNotExist(e) {
		return m, nil
	}
	if e != nil {
		return nil, e
	}
	if st.Size() > 8*1024*1024 {
		return nil, errors.New("Review file exceeds metadata limit")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return nil, e
	}
	if m == nil {
		m = map[string]ReviewDecision{}
	}
	return m, nil
}
func existingStore(out, root string) (string, error) {
	p, e := safeOutput(out, root)
	if e != nil {
		return "", e
	}
	return filepath.Join(p, "CodexRecovery-store", hash([]byte(rootKey(root)))[:24]), nil
}
func attachDecisions(s *ScanResult, out string) error {
	return attachDecisionsContext(context.Background(), s, out)
}
func attachDecisionsContext(ctx context.Context, s *ScanResult, out string) error {
	d, e := existingStore(out, s.Root)
	if e != nil {
		return e
	}
	m, e := readDecisions(d)
	if e != nil {
		return e
	}
	for i := range s.Findings {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := &s.Findings[i]
		f.PriorBackupSHA256 = ""
		f.PriorBackupSize = 0
		f.PriorBackupRecords = 0
		f.BackupComparison = ""
		f.Decision = ""
		if v, ok := m[f.Relative]; ok && f.SHA256 != "" && v.SHA256 == f.SHA256 {
			f.Decision = v.Decision
		}
		if f.Status != healthy && f.SHA256 != "" {
			priorRoot := filepath.Join(d, "backup")
			_, _, er := statePath(priorRoot, f.Relative)
			if er == nil {
				prior := inspectState(ctx, priorRoot, f.Relative, nil)
				if err := ctx.Err(); err != nil {
					return err
				}
				if streamTrusted(prior) {
					f.PriorBackupSHA256 = prior.SHA256
					f.PriorBackupSize = prior.Size
					f.PriorBackupRecords = prior.Valid
					f.BackupComparison = fmt.Sprintf("Prior validated copy: %d bytes, %d valid records; current: %d bytes, %d valid records. Earlier content may be available. SHA-256 %s", prior.Size, prior.Valid, f.Size, f.Valid, prior.SHA256)
				} else {
					f.BackupComparison = "Existing backup has not passed validation; do not restore it."
				}
			} else if os.IsNotExist(er) {
				f.BackupComparison = "No earlier backup at this exact state path in selected output store."
			} else {
				f.BackupComparison = "Prior backup could not be accessed safely: " + er.Error()
			}
		}

	}
	return nil
}
func saveDecision(s ScanResult, f Finding, out, decision string) (Finding, error) {
	if decision != "PASSED" && decision != "DEFERRED" && decision != "CONFIRMED" && decision != "" {
		return f, errors.New("Unknown review decision")
	}
	if f.SHA256 == "" {
		return f, errors.New("No content fingerprint; verify or retry before saving a content-bound decision")
	}
	g := inspectState(context.Background(), s.Root, f.Relative, nil)
	if !sameVerdict(f, g) {
		return f, errors.New("File changed or could not be verified; rescan")
	}
	if decision == "CONFIRMED" && !g.VerifiedIssue {
		return f, errors.New("Only independently verified issues can be confirmed")
	}
	dir, e := storeRoot(out, s.Root)
	if e != nil {
		return f, e
	}
	unlock, e := storeLock(dir)
	if e != nil {
		return f, e
	}
	defer unlock()
	m, e := readDecisions(dir)
	if e != nil {
		return f, e
	}
	if decision == "" {
		delete(m, f.Relative)
	} else {
		m[f.Relative] = ReviewDecision{g.SHA256, decision, time.Now()}
	}
	if e = writeLatestManifest(filepath.Join(dir, "reviews.json"), m); e != nil {
		return f, e
	}
	g.Decision = decision
	// The fingerprint and selected store still match the original preview.
	// Do not discard the backup comparison after marking a review.
	g.PriorBackupSHA256 = f.PriorBackupSHA256
	g.PriorBackupSize = f.PriorBackupSize
	g.PriorBackupRecords = f.PriorBackupRecords
	g.BackupComparison = f.BackupComparison
	return g, nil
}
