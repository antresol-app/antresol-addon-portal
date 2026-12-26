package stream

import (
	"slices"
	"strings"
	"testing"
)

const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="Русский, основной",LANGUAGE="ru",AUTOSELECT=YES,DEFAULT=YES,URI="a1.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="English",LANGUAGE="en",AUTOSELECT=NO,DEFAULT=NO,URI="a2.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=100,RESOLUTION=854x480,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="audio0"
v480.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=300,RESOLUTION=1920x800,AUDIO="audio0"
v1080.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=600,RESOLUTION=3840x1600,AUDIO="audio0"
v2160.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=50,RESOLUTION=854x480,URI="iframe.m3u8"
`

func TestInspect(t *testing.T) {
	info := Inspect([]byte(master))
	if !slices.Equal(info.Heights, []int{2160, 1080, 480}) {
		t.Errorf("heights %v", info.Heights)
	}
	want := []Audio{{Name: "Русский, основной", Lang: "ru", Default: true}, {Name: "English", Lang: "en"}}
	if !slices.Equal(info.Audio, want) {
		t.Errorf("audio %+v", info.Audio)
	}
	if got := Inspect([]byte("#EXTM3U\n#EXTINF:1,\na.ts\n")); len(got.Heights) != 0 || len(got.Audio) != 0 {
		t.Errorf("a media playlist: %+v", got)
	}
}

func variants(b []byte) string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "v") {
			out = append(out, strings.TrimSuffix(l, ".m3u8"))
		}
	}
	return strings.Join(out, " ")
}

func TestFilterQuality(t *testing.T) {
	for _, c := range []struct {
		choice Choice
		want   string
	}{
		{Choice{Audio: -1}, "v480 v1080 v2160"},
		{Choice{Height: 1080, Audio: -1}, "v1080"},
		{Choice{Height: 720, Audio: -1}, "v480 v1080 v2160"}, // not offered: everything
		{Choice{Height: 720, Cap: 1080, Audio: -1}, "v480 v1080"},
		{Choice{Cap: 1080, Audio: -1}, "v480 v1080"},
		{Choice{Cap: 240, Audio: -1}, "v480"},                 // never nothing
		{Choice{Height: 2160, Cap: 1080, Audio: -1}, "v2160"}, // the viewer's choice beats the cap
	} {
		got := Filter([]byte(master), c.choice)
		if variants(got) != c.want {
			t.Errorf("%+v: %q, want %q", c.choice, variants(got), c.want)
		}
		if c.choice.Height == 1080 && strings.Contains(string(got), "I-FRAME") {
			t.Errorf("%+v: keeps the i-frame list", c.choice)
		}
	}
}

func TestFilterAudio(t *testing.T) {
	got := string(Filter([]byte(master), Choice{Audio: 1}))
	if strings.Contains(got, "a1.m3u8") || !strings.Contains(got, `NAME="English",LANGUAGE="en",AUTOSELECT=YES,DEFAULT=YES,URI="a2.m3u8"`) {
		t.Errorf("%s", got)
	}
	got = string(Filter([]byte(master), Choice{Audio: 7}))
	if !strings.Contains(got, "a1.m3u8") || strings.Contains(got, "a2.m3u8") {
		t.Errorf("a track that is not there falls back to the first: %s", got)
	}
}
