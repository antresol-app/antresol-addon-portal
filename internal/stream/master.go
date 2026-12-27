package stream

import (
	"slices"
	"strconv"
	"strings"
)

// A master playlist lists the video's variants and its sound tracks. The
// viewer's quality and track are applied by leaving out the others, which
// every player understands.

// Audio is one sound track of a master playlist, in its group's order.
type Audio struct {
	Name, Lang string
	Default    bool
}

// Variant is one picture of a master playlist. What the playlist does not say
// is zero.
type Variant struct {
	Height int    // the quality it goes by (0: no RESOLUTION)
	Codec  string // h264 | hevc | av1 | vp9 | vp8 | mpeg4 | vc1
	// HDR: the picture is HDR, a Dolby Vision one by its base layer too. DV
	// alone: Dolby Vision profile 5, which has no other layer to show.
	HDR, DV bool
	Range   string // VIDEO-RANGE as written ("": not said)
	Kbps    int
	URI     string // its media playlist, as written
}

// Master is what a master playlist offers.
type Master struct {
	Heights  []int // the qualities, best first: 2160, 1440, 1080…
	Audio    []Audio
	Variants []Variant // in the playlist's order
}

// Choice is what of a master playlist is kept.
type Choice struct {
	Height int // the quality asked for (0: any)
	Cap    int // no quality above it, unless asked for (0: none)
	Audio  int // the sound track's place (-1: all)
}

var qualities = []int{240, 360, 480, 576, 720, 1080, 1440, 2160, 4320}

// bucket is the name a picture of w×h goes by: a wide 1920×800 film is 1080p.
func bucket(w, h int) int {
	v := max(h, w*9/16)
	for _, q := range qualities {
		if v <= q+q/14 {
			return q
		}
	}
	return qualities[len(qualities)-1]
}

func height(tag string) int {
	var out int
	eachAttr(tag, func(name, value string) bool {
		if name != "RESOLUTION" {
			return false
		}
		w, h, ok := strings.Cut(value, "x")
		wi, err1 := strconv.Atoi(w)
		hi, err2 := strconv.Atoi(h)
		if ok && err1 == nil && err2 == nil {
			out = bucket(wi, hi)
		}
		return true
	})
	return out
}

func attrs(tag string) map[string]string {
	out := map[string]string{}
	eachAttr(tag, func(name, value string) bool {
		out[name] = strings.Trim(value, `"`)
		return false
	})
	return out
}

func lines(b []byte) []string {
	return strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}

const (
	tagVariant = "#EXT-X-STREAM-INF:"
	tagMedia   = "#EXT-X-MEDIA:"
	tagIFrame  = "#EXT-X-I-FRAME-STREAM-INF:"
)

// Inspect reads what a master playlist offers (nothing for another one).
func Inspect(b []byte) Master {
	var m Master
	group := ""
	open := false // the URI line of the last variant is still to come
	for _, l := range lines(b) {
		switch {
		case strings.HasPrefix(l, tagVariant):
			h := height(l)
			if h > 0 && !slices.Contains(m.Heights, h) {
				m.Heights = append(m.Heights, h)
			}
			m.Variants = append(m.Variants, variant(l, h))
			open = true
		case open && l != "" && !strings.HasPrefix(l, "#"):
			m.Variants[len(m.Variants)-1].URI = strings.TrimSpace(l)
			open = false
		case strings.HasPrefix(l, tagMedia):
			a := attrs(l)
			if a["TYPE"] != "AUDIO" || (group != "" && a["GROUP-ID"] != group) {
				continue
			}
			group = a["GROUP-ID"]
			m.Audio = append(m.Audio, Audio{Name: a["NAME"], Lang: a["LANGUAGE"], Default: a["DEFAULT"] == "YES"})
		}
	}
	slices.Sort(m.Heights)
	slices.Reverse(m.Heights)
	return m
}

// codecName is the codec a name of CODECS stands for and, for Dolby Vision, its
// profile ("": not a video codec known here).
func codecName(name string) (codec, dvProfile string) {
	tag, rest, _ := strings.Cut(strings.ToLower(strings.TrimSpace(name)), ".")
	profile, _, _ := strings.Cut(rest, ".")
	switch tag {
	case "avc1", "avc3":
		return "h264", ""
	case "hvc1", "hev1":
		return "hevc", ""
	case "dvh1", "dvhe":
		return "hevc", profile
	case "dva1", "dvav":
		return "h264", profile
	case "av01":
		return "av1", ""
	case "dav1":
		return "av1", profile
	case "vp09":
		return "vp9", ""
	case "vp08":
		return "vp8", ""
	case "vc-1":
		return "vc1", ""
	case "mp4v":
		if profile == "20" {
			return "mpeg4", ""
		}
	}
	return "", ""
}

// variant reads what a variant's tag says of its picture.
func variant(tag string, height int) Variant {
	a := attrs(tag)
	v := Variant{Height: height, Range: strings.ToUpper(a["VIDEO-RANGE"])}
	bits := a["AVERAGE-BANDWIDTH"]
	if bits == "" {
		bits = a["BANDWIDTH"]
	}
	if n, err := strconv.Atoi(bits); err == nil && n > 0 {
		v.Kbps = n / 1000
	}
	profile := ""
	for _, c := range strings.Split(a["CODECS"], ",") {
		if codec, p := codecName(c); codec != "" {
			v.Codec, profile = codec, p
			break
		}
	}
	// Dolby Vision over a base layer is named beside the codec
	supplemental, _, _ := strings.Cut(a["SUPPLEMENTAL-CODECS"], "/")
	if _, p := codecName(supplemental); p != "" {
		profile = p
	}
	hdr := v.Range == "PQ" || v.Range == "HLG"
	switch {
	case profile == "05": // its VIDEO-RANGE is PQ, yet there is no HDR10 layer
		v.DV = true
	case profile != "":
		// over an HDR layer; else the base may be SDR, which is not «DV alone»
		v.DV, v.HDR = hdr, hdr
	default:
		v.HDR = hdr
	}
	return v
}

// Segments says whether a media playlist's segments are MPEG-TS; known false:
// it does not tell.
func Segments(b []byte) (ts, known bool) {
	for _, l := range lines(b) {
		switch {
		case strings.HasPrefix(l, "#EXT-X-MAP:"): // fragmented MP4
			return false, true
		case l == "" || strings.HasPrefix(l, "#"):
		default:
			name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(l)), "?")
			switch {
			case strings.HasSuffix(name, ".ts"):
				return true, true
			case strings.HasSuffix(name, ".m4s"), strings.HasSuffix(name, ".mp4"):
				return false, true
			}
			return false, false
		}
	}
	return false, false
}

// setYes is tag with the attribute name set to YES.
func setYes(tag, name string) string {
	var out []string
	found := false
	eachAttr(tag, func(n, v string) bool {
		if n == name {
			v, found = "YES", true
		}
		out = append(out, n+"="+v)
		return false
	})
	if !found {
		out = append(out, name+"=YES")
	}
	return tag[:strings.IndexByte(tag, ':')+1] + strings.Join(out, ",")
}

// keeper decides which variants of the heights found stay.
func keeper(heights []int, c Choice) func(int) bool {
	if c.Height > 0 && slices.Contains(heights, c.Height) {
		return func(h int) bool { return h == c.Height }
	}
	if c.Cap > 0 && len(heights) > 0 {
		limit := max(c.Cap, slices.Min(heights))
		return func(h int) bool { return h <= limit }
	}
	return nil
}

// Filter is a master playlist with only what c keeps.
func Filter(b []byte, c Choice) []byte {
	info := Inspect(b)
	keep := keeper(info.Heights, c)
	// the tracks each group holds, to fall back to the first
	count := map[string]int{}
	for _, l := range lines(b) {
		if a := attrs(l); strings.HasPrefix(l, tagMedia) && a["TYPE"] == "AUDIO" {
			count[a["GROUP-ID"]]++
		}
	}
	at := map[string]int{}
	var out []string
	dropping := false // the URI line of a dropped variant
	for _, l := range lines(b) {
		switch {
		case strings.HasPrefix(l, tagVariant):
			dropping = keep != nil && !keep(height(l))
			if dropping {
				continue
			}
		case strings.HasPrefix(l, tagIFrame):
			if keep != nil {
				continue
			}
		case strings.HasPrefix(l, tagMedia) && c.Audio >= 0:
			if a := attrs(l); a["TYPE"] == "AUDIO" {
				g := a["GROUP-ID"]
				i, want := at[g], c.Audio
				at[g]++
				if want >= count[g] {
					want = 0
				}
				if i != want {
					continue
				}
				l = setYes(setYes(l, "AUTOSELECT"), "DEFAULT")
			}
		case dropping && l != "" && !strings.HasPrefix(l, "#"):
			dropping = false
			continue
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\n"))
}
