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

// Master is what a master playlist offers.
type Master struct {
	Heights []int // the qualities, best first: 2160, 1440, 1080…
	Audio   []Audio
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
	for _, l := range lines(b) {
		switch {
		case strings.HasPrefix(l, tagVariant):
			if h := height(l); h > 0 && !slices.Contains(m.Heights, h) {
				m.Heights = append(m.Heights, h)
			}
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
