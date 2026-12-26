package stream

import (
	"io"
	"strconv"
	"strings"
)

// Some libraries carry HEVC in MPEG-TS as «private data» (stream type 6) with
// only a registration descriptor that says HEVC. A browser's player (hls.js)
// does not look there and plays the sound alone. tsReader gives such a stream
// its standard type in the program table as it passes; nothing else changes,
// the length least of all.

const (
	tsPacket  = 188
	tsSync    = 0x47
	typePriv  = 0x06
	typeHEVC  = 0x24
	tagFormat = 0x05
)

type tsReader struct {
	r    io.Reader
	skip int // bytes before the first whole packet
	buf  []byte
	n    int // bytes in buf
	out  int // of them handed out
	done int // of them ready to be
	err  error
	pmt  int // the program table's pid (-1: not seen)
}

// fixTS is r with the program tables of an MPEG-TS body corrected. start is
// the body's place in the file: a range may begin inside a packet.
func fixTS(r io.Reader, start int64) io.Reader {
	return &tsReader{r: r, skip: int((tsPacket - start%tsPacket) % tsPacket), buf: make([]byte, tsPacket*170), pmt: -1}
}

// looksTS: head, the first bytes of the body from start on, is of MPEG-TS.
func looksTS(head []byte, start int64) bool {
	i := int((tsPacket - start%tsPacket) % tsPacket)
	return i+tsPacket < len(head) && head[i] == tsSync && head[i+tsPacket] == tsSync
}

// rangeStart is where a Content-Range begins (0: none).
func rangeStart(v string) (int64, bool) {
	if v == "" {
		return 0, true
	}
	v, ok := strings.CutPrefix(v, "bytes ")
	from, _, ok2 := strings.Cut(v, "-")
	n, err := strconv.ParseInt(from, 10, 64)
	return n, ok && ok2 && err == nil && n >= 0
}

func (t *tsReader) Read(p []byte) (int, error) {
	for t.out == t.done {
		if t.err != nil {
			return 0, t.err
		}
		t.n = copy(t.buf, t.buf[t.out:t.n]) // the start of a packet
		t.out, t.done = 0, 0
		n, err := t.r.Read(t.buf[t.n:])
		t.n += n
		if t.skip > 0 {
			t.done = min(t.skip, t.n)
			t.skip -= t.done
		}
		if t.skip == 0 {
			for ; t.n-t.done >= tsPacket; t.done += tsPacket {
				t.packet(t.buf[t.done : t.done+tsPacket])
			}
		}
		if err != nil {
			t.err, t.done = err, t.n // what is left is no whole packet
		}
	}
	n := copy(p, t.buf[t.out:t.done])
	t.out += n
	return n, nil
}

func (t *tsReader) packet(p []byte) {
	if p[0] != tsSync || p[1]&0x40 == 0 { // only where a table starts
		return
	}
	pid := int(p[1]&0x1f)<<8 | int(p[2])
	if pid != 0 && pid != t.pmt {
		return
	}
	i := 4
	if p[3]&0x20 != 0 {
		i += 1 + int(p[4])
	}
	if p[3]&0x10 == 0 || i >= len(p) {
		return
	}
	i += 1 + int(p[i])
	if i+12 > len(p) {
		return
	}
	s := p[i:]
	end := 3 + (int(s[1]&0x0f)<<8 | int(s[2])) // past the checksum
	if end > len(s) || end < 16 {
		return // it goes on in another packet: rare, left as it is
	}
	if pid == 0 {
		for j := 8; j+4 <= end-4; j += 4 {
			if s[j] != 0 || s[j+1] != 0 { // program 0 is the network's
				t.pmt = int(s[j+2]&0x1f)<<8 | int(s[j+3])
				return
			}
		}
		return
	}
	if s[0] != 0x02 {
		return
	}
	changed := false
	for j := 12 + (int(s[10]&0x0f)<<8 | int(s[11])); j+5 <= end-4; {
		next := j + 5 + (int(s[j+3]&0x0f)<<8 | int(s[j+4]))
		if next > end-4 {
			break
		}
		if s[j] == typePriv && saysHEVC(s[j+5:next]) {
			s[j], changed = typeHEVC, true
		}
		j = next
	}
	if changed {
		c := crcTS(s[:end-4])
		s[end-4], s[end-3], s[end-2], s[end-1] = byte(c>>24), byte(c>>16), byte(c>>8), byte(c)
	}
}

func saysHEVC(desc []byte) bool {
	for len(desc) >= 2 && len(desc) >= 2+int(desc[1]) {
		d := desc[2 : 2+int(desc[1])]
		if desc[0] == tagFormat && len(d) >= 4 && string(d[:4]) == "HEVC" {
			return true
		}
		desc = desc[2+len(d):]
	}
	return false
}

// crcTS is the checksum of a table (CRC-32/MPEG-2).
func crcTS(b []byte) uint32 {
	c := ^uint32(0)
	for _, x := range b {
		c ^= uint32(x) << 24
		for range 8 {
			if c&(1<<31) != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
	}
	return c
}
