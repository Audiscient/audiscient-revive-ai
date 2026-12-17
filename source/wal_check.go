package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
)

// Check the private WAL independently before SQLite can silently stop at
// a bad or unused frame. Reused space and incomplete transactions are
// possible, so these results never authorize a single-file repair.
// Format reference https://www.sqlite.org/fileformat.html#the_write_ahead_log
func walConcern(ctx context.Context, path string, part databasePart) string {
	if part.info == nil || part.info.Size() == 0 {
		return ""
	}
	const incomplete = "The private WAL could not be read completely. Leave the set together and try again."
	f, err := os.Open(path)
	if err != nil {
		return incomplete
	}
	defer f.Close()
	h := make([]byte, 32)
	if _, err := io.ReadFull(f, h); err != nil {
		return incomplete
	}
	be := binary.BigEndian
	page := int(be.Uint32(h[8:12]))
	magic := be.Uint32(h[:4])
	if (magic != 0x377f0682 && magic != 0x377f0683) || be.Uint32(h[4:8]) != 3007000 || page < 512 || page > 65536 || page&(page-1) != 0 {
		return "The WAL version or page size is unfamiliar. Check with the application that created it."
	}
	var order binary.ByteOrder = binary.LittleEndian
	if magic == 0x377f0683 {
		order = be
	}
	var x, y uint32
	update := func(b []byte) {
		for len(b) >= 8 {
			x += order.Uint32(b[:4]) + y
			y += order.Uint32(b[4:8]) + x
			b = b[8:]
		}
	}
	same := func(b []byte) bool { return x == be.Uint32(b[:4]) && y == be.Uint32(b[4:8]) }
	update(h[:24])
	if !same(h[24:]) {
		return "The WAL header checksum did not match. Check a stable, consistent copy."
	}
	frame := make([]byte, 24+page)
	commit := false
	for off := int64(32); off < part.info.Size(); off += int64(len(frame)) {
		if ctx.Err() != nil {
			return "Check canceled."
		}
		if _, err := io.ReadFull(f, frame); err != nil {
			return incomplete
		}
		if !bytes.Equal(h[16:24], frame[8:16]) || be.Uint32(frame[:4]) == 0 {
			return "The WAL contains unused or older frames. A checkpoint can leave these behind. No damage inferred."
		}
		update(frame[:8])
		update(frame[24:])
		if !same(frame[16:24]) {
			return "The WAL frame checksum differs. This can be a partial write or a reused tail. Compare another snapshot."
		}
		commit = be.Uint32(frame[4:8]) != 0
	}
	if !commit {
		return "No final WAL commit marker was verified. Empty or unfinished transactions can be normal. Recheck after writes finish."
	}
	return ""
}
