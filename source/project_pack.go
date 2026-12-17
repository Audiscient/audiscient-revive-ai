package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Read only requested entries from local Git v2 indexes and v2/v3 packs.
// The Git format defines network-order index words and little-endian delta
// arguments. Each reconstructed base and result must match its own ID.
type historyPack struct {
	path        string
	info        os.FileInfo
	width       int
	ids, checks []byte
	ordered     []historyOffset
	byID        []int
}
type historyOffset struct {
	start int64
	index int
}

func (g *projectHistory) indexPacks() error {
	dir := filepath.Join(g.objects, "pack")
	entries, e := projectDirectoryEntries(g.ctx, dir, 4096)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	budget := int64(32 << 20)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "pack-") || !strings.HasSuffix(name, ".idx") {
			continue
		}
		id := strings.TrimSuffix(name[5:], ".idx")
		if !g.validID(id) {
			return errHistory
		}
		if len(g.packs) >= 64 || budget <= 0 {
			return errProjectBudget
		}
		data, e := projectCopyReadStable(g.ctx, filepath.Join(dir, name), budget)
		if e != nil {
			return errHistory
		}
		budget -= int64(len(data))
		pack, e := parseHistoryIndex(data, g.width)
		if e != nil {
			return e
		}
		pack.path = filepath.Join(dir, "pack-"+id+".pack")
		if e = pack.validate(data[len(data)-2*g.width : len(data)-g.width]); e != nil {
			return e
		}
		g.packs = append(g.packs, pack)
	}
	return nil
}

func parseHistoryIndex(data []byte, w int) (*historyPack, error) {
	const table = 8 + 256*4
	be := binary.BigEndian
	if (w != 20 && w != 32) || len(data) < table+2*w || string(data[:8]) != "\xfftOc\x00\x00\x00\x02" ||
		!bytes.Equal(gitHash(w, data[:len(data)-w]), data[len(data)-w:]) {
		return nil, errHistory
	}
	count := int(be.Uint32(data[table-4:]))
	if count > 1000000 || count > (len(data)-table-2*w)/(w+8) {
		return nil, errHistory
	}
	end := table + count*w
	p := &historyPack{width: w, ids: data[table:end], checks: data[end : end+4*count], ordered: make([]historyOffset, count), byID: make([]int, count)}
	offsets := data[end+4*count : end+8*count]
	large := data[end+8*count : len(data)-2*w]
	if len(large)%8 != 0 {
		return nil, errHistory
	}
	var fan [256]uint32
	for i := 0; i < count; i++ {
		key := p.key(i)
		if i > 0 && bytes.Compare(p.key(i-1), key) >= 0 {
			return nil, errHistory
		}
		fan[key[0]]++
		v := be.Uint32(offsets[i*4:])
		off := int64(v)
		if v&0x80000000 != 0 {
			ix := int(v & 0x7fffffff)
			if ix >= len(large)/8 {
				return nil, errHistory
			}
			off = int64(be.Uint64(large[ix*8:]))
		}
		if off < 12 {
			return nil, errHistory
		}
		p.ordered[i] = historyOffset{off, i}
	}
	var sum uint32
	for i, v := range fan {
		sum += v
		if be.Uint32(data[8+4*i:]) != sum {
			return nil, errHistory
		}
	}
	sort.Slice(p.ordered, func(i, j int) bool { return p.ordered[i].start < p.ordered[j].start })
	for pos, entry := range p.ordered {
		if pos == 0 && entry.start != 12 || pos > 0 && p.ordered[pos-1].start >= entry.start {
			return nil, errHistory
		}
		p.byID[entry.index] = pos
	}
	return p, nil
}

func (p *historyPack) key(i int) []byte { return p.ids[i*p.width : (i+1)*p.width] }
func (p *historyPack) find(key []byte) (int, bool) {
	i := sort.Search(len(p.ordered), func(i int) bool { return bytes.Compare(p.key(i), key) >= 0 })
	return i, i < len(p.ordered) && bytes.Equal(p.key(i), key)
}
func (p *historyPack) open() (*os.File, error) {
	st, e := safeExisting(p.path, false)
	if e != nil || (p.info != nil && (!os.SameFile(st, p.info) || st.Size() != p.info.Size() || !st.ModTime().Equal(p.info.ModTime()))) {
		return nil, errHistory
	}
	f, e := os.Open(p.path)
	if e != nil {
		return nil, errHistory
	}
	a, e := f.Stat()
	if e != nil || !os.SameFile(a, st) || !unchanged(f, st) {
		f.Close()
		return nil, errHistory
	}
	p.info = st
	return f, nil
}
func (p *historyPack) validate(digest []byte) error {
	f, e := p.open()
	if e != nil {
		return e
	}
	defer f.Close()
	var hdr [12]byte
	end := p.info.Size() - int64(p.width)
	if _, e = f.ReadAt(hdr[:], 0); e != nil || string(hdr[:4]) != "PACK" || end < 12 {
		return errHistory
	}
	version := binary.BigEndian.Uint32(hdr[4:])
	if (version != 2 && version != 3) || int(binary.BigEndian.Uint32(hdr[8:])) != len(p.ordered) {
		return errHistory
	}
	if n := len(p.ordered); n > 0 && p.ordered[n-1].start >= end {
		return errHistory
	}
	tail := make([]byte, p.width)
	if _, e = f.ReadAt(tail, end); e != nil || !bytes.Equal(tail, digest) {
		return errHistory
	}
	return nil
}

func (p *historyPack) entry(i int) ([]byte, int64, error) {
	pos := p.byID[i]
	start := p.ordered[pos].start
	stop := p.info.Size() - int64(p.width)
	if pos+1 < len(p.ordered) {
		stop = p.ordered[pos+1].start
	}
	if stop <= start || stop-start > historyMaxCompressed {
		return nil, 0, errHistory
	}
	file, e := p.open()
	if e != nil {
		return nil, 0, e
	}
	defer file.Close()
	buf := make([]byte, int(stop-start))
	if _, e = file.ReadAt(buf, start); e != nil || !unchanged(file, p.info) || crc32.ChecksumIEEE(buf) != binary.BigEndian.Uint32(p.checks[4*i:]) {
		return nil, 0, errHistory
	}
	return buf, start, nil
}

func (p *historyPack) read(g *projectHistory, i, depth int) (string, []byte, error) {
	raw, start, e := p.entry(i)
	if e != nil {
		return "", nil, e
	}
	first := raw[0]
	kind := (first >> 4) & 7
	size := int64(first & 15)
	r := bytes.NewReader(raw[1:])
	for shift, b := uint(4), first; b&128 != 0; shift += 7 {
		if shift > 25 {
			return "", nil, errHistory
		}
		b, e = r.ReadByte()
		if e != nil {
			return "", nil, errHistory
		}
		size |= int64(b&127) << shift
	}
	if size > historyMaxObject {
		return "", nil, errHistory
	}
	var base string
	switch kind {
	case 1, 2, 3:
	case 6: // OFS_DELTA points strictly backwards to another indexed entry
		b, err := r.ReadByte()
		if err != nil {
			return "", nil, errHistory
		}
		distance := int64(b & 127)
		for b&128 != 0 {
			if distance >= (start>>7)+1 || distance >= 1<<55 {
				return "", nil, errHistory
			}
			b, err = r.ReadByte()
			if err != nil {
				return "", nil, errHistory
			}
			distance = ((distance + 1) << 7) + int64(b&127)
		}
		if distance <= 0 || distance > start-12 {
			return "", nil, errHistory
		}
		prev := start - distance
		j := sort.Search(len(p.ordered), func(j int) bool { return p.ordered[j].start >= prev })
		if j == len(p.ordered) || p.ordered[j].start != prev {
			return "", nil, errHistory
		}
		base = hex.EncodeToString(p.key(p.ordered[j].index))
	case 7: // REF_DELTA
		id := make([]byte, p.width)
		if _, e = io.ReadFull(r, id); e != nil {
			return "", nil, errHistory
		}
		base = hex.EncodeToString(id)
	default:
		return "", nil, errHistory
	}
	body, e := g.inflate(raw[len(raw)-r.Len():], size)
	if e != nil {
		return "", nil, e
	}
	if int64(len(body)) != size {
		return "", nil, errHistory
	}
	if base == "" {
		return []string{"", "commit", "tree", "blob"}[kind], body, nil
	}
	if g.chainBytes+size > 64<<20 {
		return "", nil, errProjectBudget
	}
	g.chainBytes += size
	k, original, e := g.object(base, depth+1)
	g.chainBytes -= size
	if e != nil {
		return "", nil, e
	}
	result, e := g.applyDelta(original, body)
	return k, result, e
}

func (g *projectHistory) applyDelta(base, raw []byte) ([]byte, error) {
	r := bytes.NewReader(raw)
	original, e := binary.ReadUvarint(r)
	if e != nil || original != uint64(len(base)) {
		return nil, errHistory
	}
	size, e := binary.ReadUvarint(r)
	if e != nil || size > historyMaxObject {
		return nil, errHistory
	}
	g.remaining -= int64(size)
	if g.remaining < 0 {
		return nil, errProjectBudget
	}
	out := make([]byte, 0, int(size))
	for r.Len() > 0 {
		if e := g.ctx.Err(); e != nil {
			return nil, e
		}
		op, _ := r.ReadByte()
		if op == 0 {
			return nil, errHistory
		}
		if op&128 == 0 {
			if int(op) > r.Len() || int(op) > cap(out)-len(out) {
				return nil, errHistory
			}
			out = append(out, raw[len(raw)-r.Len():len(raw)-r.Len()+int(op)]...)
			r.Seek(int64(op), io.SeekCurrent)
			continue
		}
		var word [8]byte
		for i := 0; i < 7; i++ {
			if op&(1<<i) != 0 {
				word[i], e = r.ReadByte()
				if e != nil {
					return nil, errHistory
				}
			}
		}
		start := int(binary.LittleEndian.Uint32(word[:4]))
		n := int(binary.LittleEndian.Uint32(word[4:]))
		if n == 0 {
			n = 65536
		}
		if start > len(base) || n > len(base)-start || n > cap(out)-len(out) {
			return nil, errHistory
		}
		out = append(out, base[start:start+n]...)
	}
	if len(out) != int(size) {
		return nil, errHistory
	}
	return out, nil
}
