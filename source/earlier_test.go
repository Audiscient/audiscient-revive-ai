package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exampleSessionID = "019401a6-d20a-7fa4-bcc6-d40df13eb530"

func earlierScan(t *testing.T, live, out, copyRoot string, s ScanResult, b repairBatch) earlierResults {
	t.Helper()
	results, e := compareEarlier(context.Background(), live, out, copyRoot, s, b, nil)
	if e != nil || results.Warning != "" {
		t.Fatalf("%v %s", e, results.Warning)
	}
	return results
}

func TestEarlierKeepsEveryReadableRecord(t *testing.T) {
	ctx := context.Background()
	name := roll("test-" + exampleSessionID)
	old := []byte(testMsg + "\x00\x00\n" + strings.TrimSpace(testReply) + "\x00\n")
	good := []byte(testMsg + "{\"recovered\":true}\n" + testReply)
	if count, n, why := compareRecords(ctx, name, old, good); why != "" || count != 3 || n != 2 {
		t.Fatal(count, n, why)
	}
	if count, _, why := compareRecords(ctx, name, old, append(bytes.Clone(good), []byte("{}\n")...)); why != "" || count != 4 {
		t.Fatal(count, why)
	}
	for _, bad := range []string{testMsg, testMsg + "{}\n{}\n", testReply + "{}\n" + testReply,
		testMsg + "{invalid}\n" + testReply, testMsg + "[]\n" + testReply,
		testMsg + "{\"type\":\"session_meta\",\"payload\":{\"id\":\"other\"}}\n" + testReply} {
		if _, _, why := compareRecords(ctx, name, old, []byte(bad)); why == "" {
			t.Fatal("accepted a divergent, incomplete or broken copy")
		}
	}
}
func TestEarlierRestrictsTargetsAndLocations(t *testing.T) {
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	for _, paths := range [][3]string{{live, out, live}, {live, out, filepath.Join(live, "old")}, {live, out, filepath.Dir(live)}, {live, cp, cp}, {live, filepath.Join(cp, "new"), cp}, {live, out, filepath.Join(out, "CodexRecovery-store", "snapshots")}} {
		if checkSeparation(paths[0], paths[1], paths[2]) == nil {
			t.Fatal(paths)
		}
	}
	if err := checkSeparation(live, out, filepath.Join(out, "Personal Backup", ".codex")); err != nil {
		t.Fatal(err)
	}
	put(t, live, "settings.json", nil)
	put(t, live, "auth.json", []byte("{\x00"))
	put(t, live, "state.json", []byte("{\x00\n"))
	put(t, live, "config.toml", []byte("model='ok'\n"))
	put(t, cp, "auth.json", []byte("{}"))
	put(t, cp, "settings.json", []byte("{\"a\":1}"))
	put(t, cp, "state.json", []byte("null"))
	put(t, cp, "config.toml", []byte("model='older'\n"))
	s := testCheck(t, live)
	r := earlierScan(t, live, out, cp, s, repairBatch{})
	if r.Found != 1 || !r.Items["settings.json"].Usable || r.Items["state.json"].Usable || len(r.Items) != 2 {
		t.Fatalf("%+v", r)
	}
	if m := r.lookup("settings.json", "wrong digest"); m.Usable {
		t.Fatal("stale match")
	}
	if output, err := os.ReadDir(out); err != nil || len(output) > 0 {
		t.Fatal("comparison wrote output")
	}
	if _, err := os.Stat(filepath.Join(live, "settings.json")); err != nil {
		t.Fatal("scan moved a file")
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := compareEarlier(cancelCtx, live, out, cp, s, repairBatch{}, nil); err != context.Canceled {
		t.Fatal(err)
	}
	if r, err := compareEarlier(context.Background(), live, out, filepath.Join(cp, "missing"), s, repairBatch{}, nil); err != nil || r.Warning == "" || r.Found != 0 {
		t.Fatal(r, err)
	}
}

func TestEarlierRolloutNameFormatAndAmbiguity(t *testing.T) {
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("current-" + exampleSessionID)
	rel := filepath.Join("archived_sessions", "rollout-original-"+exampleSessionID+".jsonl.zst")
	old := []byte(keyedMeta() + "\x00\x00\n" + verifiedReply)
	newData := []byte(keyedMeta() + testMsg + verifiedReply)
	raw, e := encodeCheckedLog(rel, newData)
	if e != nil {
		t.Fatal(e)
	}
	put(t, live, name, old)
	put(t, cp, roll("current-019401a6-d20a-7fa4-bcc6-d40df13eb531"), newData)
	s := testCheck(t, live)
	compare := func() earlierMatch { return earlierScan(t, live, out, cp, s, repairBatch{}).Items[name] }
	if m := compare(); m.Usable || m.Summary != "No matching session" {
		t.Fatal(m)
	}
	put(t, cp, rel, raw)
	m := compare()
	if !m.Usable || m.Relative != rel || m.Records != 3 || m.Intact != 2 || m.Modified.IsZero() {
		t.Fatal(m)
	}
	_, data := inspectEarlier(context.Background(), live, cp, repairItem{Name: name, Kind: "ROLLOUT", OldHash: hash(old), OldSize: int64(len(old))}, rel)
	if !bytes.Equal(data, newData) {
		t.Fatal("backup was not converted back to plain JSONL")
	}
	put(t, cp, name, newData)
	if m = compare(); m.Usable || !strings.Contains(m.Summary, "Multiple") {
		t.Fatal(m)
	}
}

func TestEarlierZeroFilledAndTruncated(t *testing.T) {
	live, out, cp := t.TempDir(), t.TempDir(), t.TempDir()
	name := roll("short")
	put(t, live, name, []byte(verifiedMeta+"\x00\x00\n"+verifiedReply))
	put(t, cp, name, []byte(verifiedMeta))
	put(t, live, "history.jsonl", make([]byte, 300))
	put(t, cp, "history.jsonl", historyPair())
	put(t, live, "config.toml", []byte("model='one'\n\x00\x00"))
	put(t, cp, "config.toml", []byte("model='two'\n"))
	r := earlierScan(t, live, out, cp, testCheck(t, live), repairBatch{})
	if r.Items[name].Usable || !strings.Contains(r.Items[name].Detail, "ends early") {
		t.Fatal(r.Items[name])
	}
	if m := r.Items["history.jsonl"]; !m.Usable || m.Records != 2 || m.Intact != 0 || !strings.Contains(m.Detail, "No readable") {
		t.Fatal(m)
	}
	if !r.Items["config.toml"].Usable {
		t.Fatal(r.Items["config.toml"])
	}
	put(t, cp, "config.toml", []byte("x=["))
	if earlierScan(t, live, out, cp, testCheck(t, live), repairBatch{}).Items["config.toml"].Usable {
		t.Fatal("corrupt backup")
	}
}
