package zstd

// A small, deterministic encoder for local JSONL recovery. It uses independent
// 128 KiB blocks, raw literals and the standard predefined FSE sequence tables.
// Only direct match offsets are emitted. No dictionary or external process is
// needed. Every application caller compares the decoded frame with its input.
import (
	"encoding/binary"
	"sync"
)

const recoveryBlock = 128 << 10

// Invert the decoder table. For a value and desired next state, find the
// previous state that can represent both. The first member of each group
// with the same baseline and extra-bit count serves as its group number.
type inverseTable struct {
	group [recoveryBlock + 1]uint8
	state [64][64]uint8
}

var encTables [3]inverseTable
var encOnce sync.Once

func prepareEncoder() {
	for k, info := range seqCodeInfo {
		t := &encTables[k]
		groups := map[uint32]uint8{}
		for i, entry := range info.predefTable {
			if k == int(seqOffset) && entry.basebits < 2 {
				continue
			}
			g, ok := groups[entry.baseline]
			if !ok {
				g = uint8(i)
				groups[entry.baseline] = g
				end := min(len(t.group), int(entry.baseline)+(1<<entry.basebits))
				for v := int(entry.baseline); v < end; v++ {
					t.group[v] = g
				}
			}
			for j := 0; j < (1 << entry.bits); j++ {
				t.state[g][int(entry.base)+j] = uint8(i)
			}
		}
	}
}

type sequenceWriter struct {
	data   []byte
	buffer uint64
	count  uint8
}

func (w *sequenceWriter) add(value int, n uint8) {
	w.buffer |= uint64(value) << w.count
	w.count += n
	for w.count >= 8 {
		w.data = append(w.data, byte(w.buffer))
		w.buffer >>= 8
		w.count -= 8
	}
}

type encSeq [3]int

func encodeSequences(dst []byte, seqs []encSeq) []byte {
	n := len(seqs)
	switch {
	case n < 128:
		dst = append(dst, byte(n))
	case n < 0x7f00:
		dst = append(dst, byte(128+(n>>8)), byte(n))
	default:
		dst = append(dst, 255, byte(n-0x7f00), byte((n-0x7f00)>>8))
	}
	w := sequenceWriter{data: append(dst, 0)}
	var state [3]uint8
	// Decoder consumes this stream from the end. For each sequence write
	// state transitions and extra bits in reverse decoding order.
	for i := len(seqs) - 1; i >= 0; i-- {
		s := seqs[i]
		var code [3]fseBaselineEntry
		for _, k := range [...]seqCode{seqOffset, seqMatch, seqLiteral} {
			tbl := &encTables[k]
			next := state[k]
			cur := tbl.state[tbl.group[s[k]]][next]
			e := seqCodeInfo[k].predefTable[cur]
			code[k] = e
			if i < len(seqs)-1 {
				w.add(int(next)-int(e.base), e.bits)
			}
			state[k] = cur
		}
		for _, k := range [...]seqCode{seqLiteral, seqMatch, seqOffset} {
			w.add(s[k]-int(code[k].baseline), code[k].basebits)
		}
	}
	for _, k := range [...]seqCode{seqMatch, seqOffset, seqLiteral} {
		w.add(int(state[k]), uint8(seqCodeInfo[k].predefTableBits))
	}
	return append(w.data, byte(w.buffer)|(1<<w.count))
}

type blockEncoder struct {
	matches  [65536]uint32
	literals []byte
	seqs     []encSeq
}

func (e *blockEncoder) compress(block []byte, base int) []byte {
	literals, seqs := e.literals[:0], e.seqs[:0]
	start := 0
	for pos := 0; pos+4 <= len(block); {
		key := binary.LittleEndian.Uint32(block[pos:])
		slot := (key * 2654435761) >> 16
		prev := int(e.matches[slot]) - base - 1
		e.matches[slot] = uint32(base + pos + 1)
		if prev < 0 || binary.LittleEndian.Uint32(block[prev:]) != key {
			pos++
			continue
		}
		n := 4
		for pos+n < len(block) && block[prev+n] == block[pos+n] {
			n++
		}
		literals = append(literals, block[start:pos]...)
		seqs = append(seqs, encSeq{seqLiteral: pos - start, seqOffset: pos - prev, seqMatch: n})
		pos += n
		start = pos
	}
	literals = append(literals, block[start:]...)
	e.literals, e.seqs = literals, seqs
	if len(seqs) == 0 {
		return nil
	}
	n := len(literals)
	var dst []byte
	switch {
	case n < 32:
		dst = []byte{byte(n << 3)}
	case n < 4096:
		dst = []byte{byte(n<<4) | 4, byte(n >> 4)}
	default:
		dst = []byte{byte(n<<4) | 12, byte(n >> 4), byte(n >> 12)}
	}
	return encodeSequences(append(dst, literals...), seqs)
}

// EncodeLog encodes a non-empty log of at most 128 MiB into a single
// checksummed frame. Blocks that would grow are stored verbatim.
func EncodeLog(src []byte) []byte {
	if len(src) == 0 || len(src) > 128<<20 {
		return nil
	}
	encOnce.Do(prepareEncoder)
	enc := new(blockEncoder)
	var sum xxhash64
	sum.reset()
	sum.update(src)
	out := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x84, 0x38}
	out = binary.LittleEndian.AppendUint32(out, uint32(len(src)))
	for i := 0; i < len(src); i += recoveryBlock {
		end := min(i+recoveryBlock, len(src))
		part := src[i:end]
		buf := enc.compress(part, i)
		kind := 4
		if len(buf) == 0 || len(buf) >= len(part) {
			buf = part
			kind = 0
		}
		head := (len(buf) << 3) | kind
		if end == len(src) {
			head |= 1
		}
		out = append(out, byte(head), byte(head>>8), byte(head>>16))
		out = append(out, buf...)
	}
	return binary.LittleEndian.AppendUint32(out, uint32(sum.digest()))
}
