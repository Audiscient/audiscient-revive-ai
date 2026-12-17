package main

import (
	"errors"
	"strings"
)

// Store both the relative path and the digest the user saw. Root, file type,
// database companions and source bytes are rechecked at the write boundary.
type repairSelection map[string]string

func canPick(f Finding) bool {
	return needsRepair(f) && repairAllowed(f.Relative) && f.Kind == checkKind(f.Relative) && f.Size <= maxFile && f.DecodedBytes <= maxFile
}
func confirmedPicks(s ScanResult) repairSelection {
	p := repairSelection{}
	for _, f := range s.Findings {
		if canPick(f) && f.Size > 0 {
			p[f.Relative] = f.SHA256
		}
	}
	return p
}
func (p repairSelection) clone() repairSelection {
	copy := make(repairSelection, len(p))
	for k, v := range p {
		copy[k] = v
	}
	return copy
}
func (p repairSelection) selected(f Finding) bool {
	digest, ok := p[f.Relative]
	return ok && digest != "" && digest == f.SHA256
}
func (p repairSelection) subset(s ScanResult) ([]Finding, error) {
	if len(p) == 0 {
		return nil, errors.New("Check at least one eligible file first")
	}
	var chosen []Finding
	seen := map[string]bool{}
	for _, f := range s.Findings {
		if _, ok := p[f.Relative]; !ok {
			continue
		}
		key := strings.ToLower(f.Relative)
		if !canPick(f) || !p.selected(f) || seen[key] {
			return nil, errors.New("The selection no longer matches the check. Scan again")
		}
		chosen = append(chosen, f)
		seen[key] = true
	}
	if len(chosen) != len(p) {
		return nil, errors.New("Selected files are missing from this check. Scan again")
	}
	return chosen, nil
}
