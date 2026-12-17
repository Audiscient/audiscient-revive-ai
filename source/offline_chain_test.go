package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChainZstdStructureAndPadding(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	name := roll("chain") + ".zst"
	run := func(raw []byte, verdict string) chainFinding {
		t.Helper()
		data, e := encodeCheckedLog(name, raw)
		if e != nil {
			t.Fatal(e)
		}
		file := put(t, root, name, data)
		f := checkedFile(ctx, root, name)
		c, decoded := verifyCopy(ctx, root, f)
		if c.Verdict != verdict || !c.Copied || !c.RoundTrip || !bytes.Equal(decoded, raw) || !bytes.Equal(read(t, file), data) {
			t.Fatal(f.Detail, c)
		}
		return c
	}
	c := run([]byte(verifiedNulls), chainPass)
	if c.RawZeros == 0 || c.TextZeros != 0 || c.Confirmed {
		t.Fatal(c)
	}
	raw := []byte(strings.Repeat(testMsg, 578) + strings.Repeat("\x00", 10996))
	c = run(raw, chainPadding)
	if c.TextZeros != 10996 || c.FirstLine != 579 || c.Good != 578 || !c.Confirmed {
		t.Fatal(c)
	}
	c = run([]byte(testMsg+"{\"name\":\"ab\x00cd\"}\n"+testReply), chainDamage)
	if c.FirstLine != 2 || c.TextZeros != 1 || !c.Confirmed {
		t.Fatal(c)
	}
	data, e := encodeCheckedLog(name, []byte(verifiedNulls))
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, name, data[:len(data)-1])
	cp := t.TempDir()
	put(t, cp, name, data)
	scan := testCheck(t, root)
	res, e := scanDesktop(ctx, scan, out, cp, false, nil, nil)
	if e != nil || res.Checks[name].Verdict != chainReview || res.Items[name].Usable || res.Items[name].Summary != "Backup for review" || canPick(scan.Findings[0]) {
		t.Fatal(e, res.Items[name], res.Checks[name])
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatal("check wrote outside memory")
	}
}
func TestChainEncodingAndChangedFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for name, body := range map[string][]byte{"settings.json": []byte("{\"value\":null,\"name\":\"\\u0000\"}"), "state.json": utf16Bytes("{}", true, false), configName: nil} {
		put(t, root, name, body)
		f := checkedFile(ctx, root, name)
		c, _ := verifyCopy(ctx, root, f)
		if c.Confirmed || name == "settings.json" && c.Verdict != chainPass || name != "settings.json" && c.Verdict != chainReview {
			t.Fatal(c)
		}
	}
	put(t, root, "settings.json", []byte("{}\x00"))
	scan := testCheck(t, root)
	put(t, root, "settings.json", []byte("{}  "))
	r := earlierResults{}
	if e := verifySuspects(ctx, scan, &r, nil); e != nil {
		t.Fatal(e)
	}
	f := find(t, scan, "settings.json")
	if f.VerifiedIssue || canPick(f) || r.Checks["settings.json"].Verdict != chainReview {
		t.Fatal("stale finding", f)
	}
}
func TestHistorySearchBeforeVerification(t *testing.T) {
	ctx := context.Background()
	live, out, manual := t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("history")
	put(t, live, name, []byte(verifiedMeta+"\x00\n"+verifiedReply))
	put(t, manual, name, []byte(verifiedMeta))
	paths := []string{"2025-saved", "2026-good", "2026-conflict"}
	for i, folder := range paths {
		b := []byte(verifiedMeta + testMsg + verifiedReply)
		if i == 2 {
			b = []byte(testReply + "{}\n" + testReply)
		}
		p := put(t, filepath.Join(updateStore(out, live), "snapshots", folder), name, b)
		stamp := time.Date(2026, 10, i+1, 1, 1, 1, 0, time.UTC)
		if e := os.Chtimes(p, stamp, stamp); e != nil {
			t.Fatal(e)
		}
	}
	var steps []string
	r, e := scanDesktop(ctx, testCheck(t, live), out, manual, false, nil, func(s string, _, _ int) { steps = append(steps, s) })
	m := r.Items[name]
	if e != nil || !m.Usable || r.Found != 1 || r.Checked != 4 || filepath.Base(m.Root) != "2026-good" || !r.Checks[name].Confirmed {
		t.Fatal(e, r.Checked, m, r.Checks[name])
	}
	trace := strings.Join(steps, "/")
	if b, v := strings.Index(trace, "Checking earlier"), strings.Index(trace, "Checking a private"); b < 0 || v < b {
		t.Fatal(steps)
	}
}
func TestAnalysisPreviewAndPrivacy(t *testing.T) {
	const private = "my private messages"
	r := fileReview{Summary: private, File: Finding{Relative: private, Kind: "ROLLOUT", SHA256: private}, Chain: chainFinding{Verdict: chainPadding, Compressed: true, FirstLine: 579, Decoded: true, Note: private}}
	var preview, pasted string
	launched := 0
	send := func(allowed bool) (bool, error) {
		return shareDiagnostic(r, true, func(d reviewDraft) bool { preview = d.text; return allowed }, func(d reviewDraft) error { pasted = d.text; return nil }, func() error { launched++; return nil })
	}
	if ok, e := send(false); ok || e != nil || pasted != "" || launched != 0 {
		t.Fatal("decline did not block sharing")
	}
	if ok, e := send(true); !ok || e != nil {
		t.Fatal(e)
	}
	if launched != 1 || pasted != preview || strings.Contains(preview, private) || !strings.Contains(preview, "579") {
		t.Fatal("unexpected handoff")
	}
	if _, err := shareDiagnostic(r, true, func(reviewDraft) bool { return true }, func(reviewDraft) error { return errors.New("busy") }, func() error { t.Fatal("opened without a copy"); return nil }); err == nil {
		t.Fatal("clipboard failure ignored")
	}
}
