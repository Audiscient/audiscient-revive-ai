package main

import (
	"bytes"
	"fmt"
	"unicode/utf8"
)

// Keep configuration resource usage bounded independently of the rollout limit.
// No TOML values are included in reports. Shape is used only in memory to compare backups.
const maxTOML = 4 * 1024 * 1024

type tomlResult struct {
	State  string            `json:"state"`
	Line   int               `json:"line"`
	Column int               `json:"column"`
	Reason string            `json:"reason"`
	Shape  map[string]string `json:"shape"`
}

func (r tomlResult) detail() string {
	switch r.State {
	case "valid":
		if len(r.Shape) == 0 {
			return "Valid TOML syntax, but no settings present. Defaults may be intentional; retain earlier backup."
		}
		return "Valid TOML syntax (full parser). Codex-specific setting names, values and compatibility are not validated. No repair recommended."
	case "invalid":
		where := ""
		if r.Line > 0 {
			where = fmt.Sprintf(" at line %d", r.Line)
			if r.Column > 0 {
				where += fmt.Sprintf(", column %d", r.Column)
			}
		}
		if r.Reason != "" {
			where += ": " + r.Reason
		}
		return "TOML syntax error" + where + ". Check the indicated location or a known-good backup. No automatic repair."
	default:
		return "TOML not validated: " + r.Reason + ". Known-good backup protected; no automatic repair."
	}
}
func parseTOML(b []byte) tomlResult {
	if len(b) > maxTOML {
		return tomlResult{State: "unavailable", Reason: "configuration exceeds 4 MiB parser safety limit"}
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return tomlResult{State: "invalid", Reason: "invalid UTF-8 or raw NUL"}
	}
	return fullTOML(b)
}

// Compare parsed structures, not textual lines. Preserve existing key paths,
// types and array positions; changing values can be legitimate, but deleting
// keys, shrinking arrays or changing types cannot silently replace a backup.
func configKeepsKeys(old, next []byte) bool {
	a, b := parseTOML(old), parseTOML(next)
	if a.State != "valid" || b.State != "valid" || len(a.Shape) == 0 {
		return false
	}
	for k, v := range a.Shape {
		if b.Shape[k] != v {
			return false
		}
	}
	return true
}
