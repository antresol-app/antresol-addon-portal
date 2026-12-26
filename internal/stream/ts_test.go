package stream

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"
)

func tsPkt(pid int, start bool, body []byte) []byte {
	p := bytes.Repeat([]byte{0xff}, tsPacket)
	p[0], p[1], p[2], p[3] = tsSync, byte(pid>>8), byte(pid), 0x10
	if start {
		p[1] |= 0x40
	}
	copy(p[4:], body)
	return p
}

func section(b []byte) []byte {
	b[1], b[2] = 0xb0, byte(len(b)+4-3)
	c := crcTS(b)
	return append([]byte{0}, append(b, byte(c>>24), byte(c>>16), byte(c>>8), byte(c))...)
}

// tsFile: a program table with one video of the type and descriptors, then
// media packets whose bytes look like nothing.
func tsFile(kind byte, desc []byte) []byte {
	pat := section([]byte{0, 0, 0, 0, 1, 0xc1, 0, 0, 0, 1, 0xef, 0xff})
	es := append([]byte{kind, 0xe1, 0, 0xf0, byte(len(desc))}, desc...)
	es = append(es, 0x0f, 0xe1, 1, 0xf0, 0)
	pmt := section(append([]byte{2, 0, 0, 0, 1, 0xc1, 0, 0, 0xe1, 0, 0xf0, 0}, es...))
	f := append(tsPkt(0, true, pat), tsPkt(0xfff, true, pmt)...)
	for i := range 400 {
		f = append(f, tsPkt(0x100, i%50 == 0, bytes.Repeat([]byte{byte(i), typePriv}, 80))...)
	}
	f = append(f, tsPkt(0xfff, true, pmt)...)
	return append(f, tsPkt(0x100, false, nil)...)
}

var hevcDesc = []byte{0x0a, 1, 'x', tagFormat, 4, 'H', 'E', 'V', 'C'}

func TestFixTSNamesHEVC(t *testing.T) {
	in, want := tsFile(typePriv, hevcDesc), tsFile(typeHEVC, hevcDesc) // the checksum too
	for name, r := range map[string]io.Reader{"whole": bytes.NewReader(in), "by byte": iotest.OneByteReader(bytes.NewReader(in)),
		"with the end": iotest.DataErrReader(bytes.NewReader(in))} {
		got, err := io.ReadAll(fixTS(r, 0))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v, %d bytes of %d, equal %v", name, err, len(got), len(want), bytes.Equal(got, want))
		}
	}
	// a range from inside a packet, cut inside another: only a table after a PAT
	for _, from := range []int{0, 1, 100, 187, 188, 500} {
		for _, cut := range []int{0, 1, 90} {
			part := in[from : len(in)-cut]
			got, err := io.ReadAll(fixTS(bytes.NewReader(part), int64(from)))
			exp := want[from : len(in)-cut]
			if from > 0 { // no PAT seen: the tables pass as they are
				exp = part
			}
			if err != nil || !bytes.Equal(got, exp) {
				t.Errorf("from %d cut %d: wrong bytes (%v)", from, cut, err)
			}
		}
	}
}

func TestFixTSLeavesOthers(t *testing.T) {
	for name, in := range map[string][]byte{
		"h264":        tsFile(0x1b, nil),
		"hevc":        tsFile(typeHEVC, hevcDesc),
		"private":     tsFile(typePriv, []byte{0x6a, 1, 0}),
		"broken desc": tsFile(typePriv, []byte{tagFormat, 40, 'H', 'E', 'V', 'C'}),
		"short":       []byte("G"),
		"empty":       {},
		"noise":       bytes.Repeat([]byte{tsSync, 0x40, 0, 0x30, 255, 0x47}, 300),
	} {
		got, err := io.ReadAll(fixTS(bytes.NewReader(in), 0))
		if err != nil || !bytes.Equal(got, in) {
			t.Errorf("%s changed (%v)", name, err)
		}
	}
	if _, err := io.ReadAll(fixTS(iotest.TimeoutReader(bytes.NewReader(tsFile(0x1b, nil))), 0)); err != iotest.ErrTimeout {
		t.Errorf("the source's error is lost: %v", err)
	}
}
