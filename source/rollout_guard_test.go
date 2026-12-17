package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const childKey = "11111111-1111-7111-8111-111111111111"
const parentKey = "22222222-2222-7222-8222-222222222222"
const wrongKey = "33333333-3333-7333-8333-333333333333"

func logEntry(t, fields string) string {
	return "{\"timestamp\":\"2026-12-12T11:02:00.400Z\",\"type\":\"" + t + "\",\"payload\":{" + fields + "}}\n"
}
func forkStart() string {
	return logEntry("session_meta", "\"id\":\""+childKey+"\",\"forked_from_id\":\""+parentKey+"\",\"parent_thread_id\":\""+parentKey+"\",\"session_id\":\""+parentKey+"\"") +
		logEntry("session_meta", "\"id\":\""+parentKey+"\"")
}
func forkLog() string {
	return forkStart() + testMsg +
		logEntry("token_usage_record", "\"thread_id\":\"a\",\"turn_id\":\"b\",\"usage\":{}") +
		logEntry("inter_agent_communication_metadata", "\"trigger_turn\":false") +
		logEntry("world_state", "\"state\":{},\"full\":true") + verifiedReply
}

func TestRolloutGuardLinkedParentAndEventTypes(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	for _, suffix := range []string{"", ".zst"} {
		name := roll("test-"+childKey) + suffix
		plain := []byte(forkLog())
		input := plain
		if suffix != "" {
			input = fixtureFrame(t, plain)
		}
		p := put(t, root, name, input)
		f := checkedFile(ctx, root, name)
		if f.Valid != 7 || f.Invalid != 0 || f.Status != healthy || fileLabel(f) != "Verified" || f.VerifiedIssue || canPick(f) || healthIssue(f) != "" {
			t.Fatal(f.Detail)
		}
		c, decoded := verifyCopy(ctx, root, f)
		if c.Verdict != chainPass || c.Confirmed || !bytes.Equal(decoded, plain) {
			t.Fatal(c.Note)
		}
		if why := checkLogBytes(name, plain); why != "" {
			t.Fatal(why)
		}
		n, intact, why := compareRecords(ctx, name, plain, plain)
		if why != "" || n != 7 || intact != 7 || !bytes.Equal(read(t, p), input) {
			t.Fatal(why, n, intact)
		}
	}
}
func TestRolloutGuardUnlinkedIDsAndUnfamiliarLayouts(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	name := roll("x-" + childKey)
	other := logEntry("new_format", "\"value\":null")
	for _, s := range []string{
		strings.Replace(forkLog(), childKey, wrongKey, 1),
		strings.Replace(forkLog(), "forked_from_id", "unrelated", 1),
		strings.Replace(forkLog(), parentKey, wrongKey, 1),
		forkLog() + logEntry("session_meta", "\"id\":\""+wrongKey+"\""),
		forkLog() + other + logEntry("session_meta", "\"id\":\""+wrongKey+"\""),
		forkLog() + logEntry("session_meta", "\"id\":\""+parentKey+"\""),
	} {
		put(t, root, name, []byte(s))
		f := checkedFile(ctx, root, name)
		if f.Status != review || f.VerifiedIssue || f.CanBackup || canPick(f) || f.FormatOnly {
			t.Fatal(f.Detail)
		}
		if _, _, why := compareRecords(ctx, name, nil, []byte(s)); why == "" {
			t.Fatal("unrelated identity accepted")
		}
	}
	for _, variant := range []string{other, logEntry("world_state", "\"full\":true"), logEntry("event_msg", "\"type\":\"user_message\",\"message\":\"\""), "{\"type\":\"event_msg\",\"payload\":{\"type\":\"future\"}}\n"} {
		p := put(t, root, name, []byte(forkLog()+variant))
		f := checkedFile(ctx, root, name)
		if fileLabel(f) != "Readable" || f.Status != readable || f.VerifiedIssue || f.CanBackup || f.CanInstall || f.CanIsolate || canPick(f) || healthIssue(f) == "" {
			t.Fatal(f.Detail)
		}
		c, _ := verifyCopy(ctx, root, f)
		if c.Confirmed || c.Verdict != "Readable" {
			t.Fatal(c.Note)
		}
		s := ScanResult{Root: root, Findings: []Finding{f}}
		if _, e := prepareCopies(ctx, s, out, nil, repairSelection{name: f.SHA256}, earlierResults{}); e == nil {
			t.Fatal("repairable despite unknown type")
		}
		if _, e := validatedUpdateBytes(ctx, root, f); e == nil || string(read(t, p)) != forkLog()+variant {
			t.Fatal("unsafe update")
		}
	}
	contents, e := os.ReadDir(out)
	if e != nil || len(contents) != 0 {
		t.Fatal("read-only data triggered writes")
	}
}

func TestRolloutGuardMixedEvidence(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	name := roll("x-" + childKey)
	for _, s := range []string{
		forkLog() + logEntry("unseen", "") + "\x00\n",
		forkLog() + logEntry("session_meta", "\"id\":\""+wrongKey+"\"") + "\x00\n",
		forkLog() + "\x00\n{\"unfinished\":\n",
		forkLog() + "\x00\n[]\n",
		forkLog() + "\x00\n\n",
		forkLog() + "\x00\n{\"a\":1,\"a\":2}\n",
		forkLog() + "{\"a\":\"unclosed",
	} {
		put(t, root, name, []byte(s))
		f := checkedFile(ctx, root, name)
		if canPick(f) || needsRepair(f) || f.CanInstall || f.CanIsolate || healthIssue(f) == "" {
			t.Fatal(f.Detail)
		}
	}
}

func TestSimpleTwoCopiesAndUndo(t *testing.T) {
	ctx := context.Background()
	live, out := t.TempDir(), t.TempDir()
	name := roll("x-"+childKey) + ".zst"
	before := forkLog() + strings.Repeat(testMsg, 205)
	after := strings.Repeat(verifiedReply, 68)
	raw := []byte(before + strings.Repeat("\x00", 396) + "\n" + after)
	original := fixtureFrame(t, raw)
	p := put(t, live, name, original)
	settings := put(t, live, "settings.json", []byte("{}\x00"))
	spare := put(t, live, "config.toml", []byte("model='demo'\n\x00"))
	info := put(t, live, roll("variant"), []byte(verifiedMsg+logEntry("future", "")))
	s := testCheck(t, live)
	picks := confirmedPicks(s)
	if len(picks) != 3 {
		t.Fatal("unexpected reparable count", len(picks))
	}
	delete(picks, "config.toml")
	for _, bad := range []repairSelection{nil, {}, {name: "wrong"}, {name: picks[name], roll("variant"): hash(read(t, info))}} {
		if _, e := prepareCopies(ctx, s, out, nil, bad, earlierResults{}); e == nil {
			t.Fatal("bad selection accepted")
		}
	}
	b, e := prepareCopies(ctx, s, out, nil, picks, earlierResults{})
	if e != nil || len(b.Items) != 2 || b.Safety != "" || b.heldCount() != 0 || b.count(readyState) != 2 || b.selected() != 1 {
		t.Fatal(b, e)
	}
	if !bytes.Equal(read(t, p), original) || string(read(t, settings)) != "{}\x00" || string(read(t, spare)) != "model='demo'\n\x00" {
		t.Fatal("repair changed input")
	}
	for i := range b.Items {
		r := &b.Items[i]
		if !bytes.Equal(read(t, b.original(*r)), read(t, filepath.Join(live, r.Name))) || b.ready(*r) == b.original(*r) {
			t.Fatal("missing separate files")
		}
		if r.Name == name {
			if r.Selected || r.Lost != 1 || !strings.Contains(r.Note, "213") || !strings.Contains(r.Note, "280") || checkEncodedLog(name, read(t, b.ready(*r)), []byte(before+after)) != nil {
				t.Fatal(r.Note)
			}
			r.Selected = true
		}
	}
	if b.act(batchRestore, false, nil) == nil || !bytes.Equal(read(t, p), original) {
		t.Fatal("missing approval bypassed")
	}
	if e = checkCodexClosed(); e != nil {
		t.Log("live actions unavailable", e)
		return
	}
	if e = b.act(batchRestore, true, nil); e != nil {
		t.Fatal(e)
	}
	if checkEncodedLog(name, read(t, p), []byte(before+after)) != nil || checkedFile(ctx, live, name).Status != healthy || checkedFile(ctx, live, "settings.json").Status != healthy {
		t.Fatal("restore verification failed")
	}
	if e = b.act(batchUndo, true, nil); e != nil || !bytes.Equal(read(t, p), original) || string(read(t, settings)) != "{}\x00" {
		t.Fatal("undo failed", e)
	}
}
func TestSimpleProtectedBackup(t *testing.T) {
	live, back, out := t.TempDir(), t.TempDir(), t.TempDir()
	ctx := context.Background()
	name := roll("x-" + childKey)
	a := put(t, live, name, []byte(forkLog()+"\x00\n"+verifiedReply))
	b := put(t, back, name, []byte(forkLog()+testMsg+verifiedReply))
	s := testCheck(t, live)
	prior, e := bestBackups(ctx, live, out, back, s, repairBatch{}, nil)
	if e != nil || !prior.Items[name].Usable {
		t.Fatal(e, prior.Items[name])
	}
	plan, e := prepareCopies(ctx, s, out, nil, confirmedPicks(s), prior)
	if e != nil || len(plan.Items) != 1 {
		t.Fatal(e)
	}
	it := plan.Items[0]
	if it.Selected || it.State != readyState || it.FromBackup == "" || !bytes.Equal(read(t, plan.ready(it)), read(t, b)) || !bytes.Equal(read(t, plan.original(it)), read(t, a)) {
		t.Fatal(it)
	}
	it.Selected = true
	put(t, back, name, []byte(forkLog()+verifiedReply+verifiedReply))
	if _, _, e = plan.verifyAction(it, batchRestore); e == nil {
		t.Fatal("backup changed but was accepted")
	}
}

func fixtureFrame(t *testing.T, body []byte) []byte {
	t.Helper()
	data, e := encodeCheckedLog(roll("fixture")+".zst", body)
	if e != nil {
		t.Fatal(e)
	}
	return data
}
