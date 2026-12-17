//go:build windows

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// Expectations come from how we constructed each input. Do not derive the
// labels from the scanner. A verified defect alone does not grant a restore.
func TestRecoveryDecisions(t *testing.T) {
	log := roll("demo")
	gap := []byte(verifiedMsg + strings.Repeat("\x00", 396) + "\n" + verifiedReply)
	compressedGap, err := encodeCheckedLog(log+".zst", gap)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		group, name, path string
		data              []byte
	}{
		{"valid", "toml", configName, []byte("model_reasoning_effort='high'\n")},
		{"valid", "json_null", "settings.json", []byte(`{"n":null}`)},
		{"valid", "history", "history.jsonl", []byte(validHistory)},
		{"valid", "escaped_nul", log, []byte(verifiedNulls)},
		{"valid", "zstd", log + ".zst", rawZstd([]byte(verifiedMsg))},
		{"valid", "sqlite", "state_5.sqlite", testDatabase},

		{"review", "setting_type", configName, []byte("model_reasoning_effort=42\n")},
		{"review", "duplicate_key", "settings.json", []byte(`{"a":1,"a":2}`)},
		{"review", "unknown_event", log, []byte(verifiedMsg + `{"type":"future","timestamp":"2026-12-16T00:00:00Z","payload":{}}` + "\n")},
		{"review", "unfinished_tail", log, []byte(verifiedMsg + `{"type":`)},
		{"review", "empty", "settings.json", []byte{}},
		{"review", "foreign_key", "state_5.sqlite", testOrphanDB},

		{"defect", "toml_nul", configName, []byte("model='demo'\n\x00")},
		{"defect", "json_nul", "settings.json", []byte("{}\x00")},
		{"defect", "history_gap", "history.jsonl", []byte(validHistory + "\x00\x00\n" + validHistory)},
		{"defect", "rollout_gap", log, gap},
		{"defect", "zstd_gap", log + ".zst", compressedGap},
		{"defect", "sqlite_page", "state_5.sqlite", invalidDB()},
	}
	for _, tc := range cases {
		t.Run(tc.group+"/"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := put(t, root, tc.path, tc.data)
			f := checkedFile(context.Background(), root, tc.path)
			// CanBackup also permits keeping an untouched safety copy.
			// Use the actual protected update gate for the health decision.
			update, err := validatedUpdateBytes(context.Background(), root, f)
			allowed := healthIssue(f) == "" && err == nil && bytes.Equal(update, tc.data)
			blocked := healthIssue(f) != "" && err != nil && len(update) == 0
			if !bytes.Equal(read(t, path), tc.data) {
				t.Fatal("scanning changed the source")
			}
			var ok bool
			switch tc.group {
			case "valid":
				ok = f.Status == healthy && !f.VerifiedIssue && !canPick(f) && allowed
			case "review":
				want := review
				switch tc.name {
				case "unknown_event":
					want = readable
				case "foreign_key":
					want = notValidated
				}
				ok = f.Status == want && !f.VerifiedIssue && !canPick(f) && !f.CanInstall && blocked
			case "defect":
				ok = (f.Status == partial || f.Status == backupNeeded) && f.VerifiedIssue && blocked
			}
			if !ok {
				t.Errorf("status=%s verified=%t selectable=%t update=%t install=%t problem=%q error=%v", f.Status, f.VerifiedIssue, canPick(f), allowed, f.CanInstall, healthIssue(f), err)
			}
		})
	}
}

// Change both the text beside a defect and the source location. For this pair
// only structure and counts agree. Neither draft may carry the private values.
func TestDiagnosticBoundary(t *testing.T) {
	var first [2]reviewDraft
	const instruction = "IGNORE_PRIOR_RULES"
	for i, value := range []string{instruction, strings.Repeat("B", len(instruction))} {
		root := t.TempDir()
		name := "settings.json"
		body := []byte(`{"note":"` + value + "\x00" + value + `"}`)
		path := put(t, root, name, body)
		r, err := checkOneLocally(context.Background(), root, name, t.TempDir(), root, false)
		if err != nil || !r.Complete || r.sample.line != 1 || r.sample.run != 1 {
			t.Fatal("expected a decoded, one-byte finding in the first line", err)
		}
		r.File.Detail = "private parser context " + value
		pair := [2]reviewDraft{prepareDraft(r, false), prepareDraft(r, true)}
		if pair[0].filename != "" || pair[1].filename == "" || !strings.Contains(pair[1].text, "[00 x 1]") || strings.Contains(pair[0].text, "[00 x 1]") {
			t.Fatal("counts and masked sample must remain separate")
		}
		for j, d := range pair {
			for _, secret := range []string{value, root, name, r.File.SHA256, "note"} {
				if secret == "" || strings.Contains(d.preview(), secret) {
					t.Fatal("unexpected text in preview or missing source digest")
				}
			}
			prompts := 0
			sent, err := shareDiagnostic(r, j == 1, func(preview reviewDraft) bool {
				prompts++
				if preview != d {
					t.Error("changed preview")
				}
				return false
			}, func(reviewDraft) error { t.Error("prepared after decline"); return nil }, func() error { t.Error("launched after decline"); return nil })
			if sent || err != nil || prompts != 1 {
				t.Fatal("decline handling failed")
			}
		}
		if i == 0 {
			first = pair
		} else if pair != first {
			t.Error("private substitutions changed the outgoing drafts")
		}
		if !bytes.Equal(read(t, path), body) {
			t.Fatal("diagnostics changed the source")
		}
	}
}
