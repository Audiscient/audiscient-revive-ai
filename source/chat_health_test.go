package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatFileChecks(t *testing.T) {
	root := t.TempDir()
	padded := []byte(verifiedMeta + strings.Repeat(testMsg, 211) + strings.Repeat("\x00", 396) + "\n" + strings.Repeat(verifiedReply, 68))
	archived := filepath.Join("archived_sessions", "rollout-mix-été.jsonl.zst")
	cases := []struct {
		rel   string
		data  []byte
		state string
	}{
		{roll("ok"), []byte(verifiedMsg + verifiedReply), chatReadable},
		{roll("escaped") + ".zst", fixtureFrame(t, []byte(verifiedNulls)), chatReadable},
		{roll("raw"), padded, chatDamaged},
		{archived, fixtureFrame(t, padded), chatDamaged},
		{roll("partial"), []byte(verifiedMsg + `{"type":`), chatReview},
		{roll("dupe"), []byte(verifiedMsg + "{\"type\":1,\"type\":2}\n"), chatReview},
		{roll("value"), []byte(verifiedMsg + "[]\n"), chatReview},
		{roll("unsupported"), []byte(verifiedMsg + "{\"type\":\"event_msg\",\"payload\":1}\n"), chatReview},
		{roll("empty"), nil, chatReview},
		{roll("bad-codec") + ".zst", []byte(verifiedMsg), chatUnavailable},
	}
	for _, c := range cases {
		put(t, root, c.rel, c.data)
	}
	r, e := findChats(context.Background(), root, "", true, nil)
	if e != nil || len(r.Rows) != len(cases) {
		t.Fatal(e, len(r.Rows), r.Notes)
	}
	found := map[string]ChatHit{}
	for _, h := range r.Rows {
		found[h.Relative] = h
	}
	for _, c := range cases {
		h := found[c.rel]
		if h.Health != c.state || h.Evidence == "" || h.needsChatReview() != (c.state != chatReadable) {
			t.Errorf("%s got %s, expected %s. %s", c.rel, h.Health, c.state, h.Evidence)
		}
		if c.state == chatDamaged && (!strings.Contains(h.Evidence, "Line 213,") || h.Gaps != 1 || h.Messages != 279 || h.SHA256 != hash(c.data)) {
			t.Errorf("incorrect line, message count or source for %s. %s, %d messages, %d gaps", c.rel, h.Evidence, h.Messages, h.Gaps)
		}
		if !bytes.Equal(read(t, filepath.Join(root, c.rel)), c.data) {
			t.Fatal("search changed a rollout")
		}
	}
	if !strings.Contains(r.summaryFor(false), "2 damaged") {
		t.Fatal(r.summaryFor(false))
	}
	hit := found[archived]
	other := found[roll("ok")]
	if hit.Title != other.Title || hit.ID != other.ID || hit.SHA256 == other.SHA256 {
		t.Fatal("fixture must have colliding labels but distinct file bytes")
	}
}

func TestChatFileChecksRejectChangedSource(t *testing.T) {
	root := t.TempDir()
	rel := roll("stale")
	original := []byte(verifiedMsg + "\x00\n" + verifiedReply)
	put(t, root, rel, original)
	h := ChatHit{Relative: rel, SHA256: hash([]byte("stale"))}
	evidence := chatEvidence{suspect: true}
	if e := evidence.finish(context.Background(), root, &h); e == nil || h.Health == chatDamaged {
		t.Fatal("verification accepted different bytes")
	}
}
