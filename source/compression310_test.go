package main

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTripZstandard(t *testing.T) {
	rng := rand.New(rand.NewSource(310))
	name := roll("roundtrip") + ".zst"
	sizes := []int{1, 3, 11, 16, 31, 32, 255, 256, 4095, 4096, 32768, 65535, 131071, 131072, 131073, 262144, 1048601}
	for i := 0; i < 100; i++ {
		sizes = append(sizes, 1+rng.Intn(256<<10))
	}
	for i, n := range sizes {
		d := make([]byte, n)
		switch i % 5 {
		case 0:
			rng.Read(d)
		case 1:
			for j := range d {
				d[j] = byte(rng.Intn(5))
			}
		case 2:
			copy(d, bytes.Repeat([]byte(testMsg+testReply), 1+n/len(testMsg+testReply)))
		case 3:
			for j := 0; j < len(d); j += 5 {
				d[j] = byte(rng.Intn(256))
			}
		case 4:
			for j := range d {
				if j%179 < 45 {
					d[j] = byte(rng.Intn(256))
				}
			}
		}
		frame, e := encodeCheckedLog(name, d)
		if e != nil {
			t.Fatal(n, e)
		}
		if frame[4]&4 == 0 {
			t.Fatal("no checksum")
		}
		if i%5 == 2 && n > 32768 && len(frame) >= len(d)/2 {
			t.Fatal("no compression", len(frame), n)
		}
		frame[len(frame)-1] ^= 16
		if checkEncodedLog(name, frame, d) == nil {
			t.Fatal("accepted checksum mismatch", n)
		}
	}
	d := []byte(testMsg)
	f, e := encodeCheckedLog(name, d)
	if e != nil || checkEncodedLog(name, f, []byte(testReply)) == nil {
		t.Fatal("accepted a different valid log", e)
	}
}
func TestRoundTripTailAndInterior(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	rel := roll("tail") + ".zst"
	plain := append([]byte(verifiedMeta), bytes.Repeat([]byte("  {\"type\":\"event_msg\",\"timestamp\":\"2026-12-12T11:01:00Z\",\"payload\":{\"type\":\"task_started\",\"value\":\"keep \\u0000 \\n spaces\"}}  \r\n"), 577)...)
	full := append(bytes.Clone(plain), make([]byte, 10996)...)
	z, e := encodeCheckedLog(rel, full)
	if e != nil {
		t.Fatal(e)
	}
	put(t, root, rel, z)
	put(t, root, roll("inside")+".zst", mustLog310(t, []byte(verifiedMsg+"{\"a\":1\x002}\n"+verifiedReply)))
	put(t, root, roll("healthy")+".zst", mustLog310(t, plain))
	scan, e := checkFiles(context.Background(), root, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := find(t, scan, rel)
	if f.Valid != 578 || f.ZeroBytes != 10996 || f.Invalid != 1 || !f.VerifiedIssue || !strings.Contains(f.Detail, "10996 trailing NUL bytes on line 579") {
		t.Fatal(f)
	}
	if h := find(t, scan, roll("healthy")+".zst"); h.Status != healthy || h.ZeroBytes != 0 {
		t.Fatal(h)
	}
	b, e := prepareBatch(context.Background(), scan, out, nil)
	if e != nil || len(b.Items) != 2 {
		t.Fatal(e, b)
	}
	for _, it := range b.Items {
		if it.Selected || it.State != readyState || it.Lost != 1 {
			t.Fatal(it)
		}
		want := plain
		if it.Name != rel {
			want = []byte(verifiedMsg + verifiedReply)
		}
		ready := read(t, b.ready(it))
		if hash(want) != it.DecodedSHA256 || checkEncodedLog(it.Name, ready, want) != nil {
			t.Fatal(it)
		}
		if len(want) > 10000 && len(ready) >= len(want) {
			t.Fatal("size", len(ready), len(want))
		}
		if !bytes.Equal(read(t, b.original(it)), read(t, filepath.Join(root, it.Name))) {
			t.Fatal("source changed")
		}
	}
}
func mustLog310(t *testing.T, d []byte) []byte {
	t.Helper()
	z, e := encodeCheckedLog(roll(fmt.Sprint(len(d)))+".zst", d)
	if e != nil {
		t.Fatal(e)
	}
	return z
}
