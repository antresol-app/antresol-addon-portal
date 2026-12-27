package stream

import "testing"

func TestInspectVariants(t *testing.T) {
	m := Inspect([]byte("#EXTM3U\r\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=8000000,AVERAGE-BANDWIDTH=6000000,RESOLUTION=1920x800,CODECS=\"mp4a.40.2,hev1.1.6.L120\",VIDEO-RANGE=HLG\r\n" +
		"a/v.m3u8?x=1\r\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=640000,CODECS=\"mp4a.40.2\"\r\nsound.m3u8\r\n"))
	want := Variant{Height: 1080, Codec: "hevc", HDR: true, Range: "HLG", Kbps: 6000, URI: "a/v.m3u8?x=1"}
	if len(m.Variants) != 2 || m.Variants[0] != want || m.Variants[1] != (Variant{Kbps: 640, URI: "sound.m3u8"}) {
		t.Fatalf("%+v", m.Variants)
	}
}

func TestSegments(t *testing.T) {
	for in, want := range map[string][2]bool{
		"#EXTM3U\n#EXTINF:10,\nseg-1.ts?t=a.mp4\n":            {true, true},
		"#EXTM3U\n#EXT-X-MAP:URI=\"i.mp4\"\n#EXTINF:10,\ns\n": {false, true},
		"#EXTM3U\n#EXTINF:10,\nseg-1.m4s\n":                   {false, true},
		"#EXTM3U\n#EXTINF:10,\nseg-1\n":                       {false, false},
		"#EXTM3U\n":                                           {false, false},
	} {
		if ts, known := Segments([]byte(in)); ts != want[0] || known != want[1] {
			t.Errorf("%q: %v %v", in, ts, known)
		}
	}
}
