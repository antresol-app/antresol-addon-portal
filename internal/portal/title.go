package portal

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The library writes a film's version and a season's number into the title:
// «Name 4K», «Name [HDR]», «Name. Сезон 2.».

var (
	seasonSuffix = regexp.MustCompile(`(?i)^(.*?[^\s.(\[])[\s.]*[(\[]?\s*(?:сезон|season)\s*(\d{1,3})\s*[)\]]?[\s.]*$`)
	issueSuffix  = regexp.MustCompile(`(?i)[(\[]\s*(?:сезон|season)\s*\d+\s*[,.]?\s*(?:выпуск|серия|эпизод|issue|episode)\s*\d+\s*[)\]]\s*$`)
	versionTag   = regexp.MustCompile(`(?i)(?:\s+|^)(\[hdr\]|\[4k\]|4k|hdr)\s*$`)
)

// Parsed is a title taken apart.
type Parsed struct {
	Name   string
	Season int      // 0: none named
	Badges []string // «4K», «HDR»
}

// ParseTitle takes a library title apart.
func ParseTitle(title string) Parsed {
	p := Parsed{Name: strings.TrimSpace(title)}
	var has4K, hasHDR bool
	for {
		m := versionTag.FindStringSubmatchIndex(p.Name)
		// a title that is only «4K» stays one
		if m == nil || strings.TrimSpace(p.Name[:m[0]]) == "" {
			break
		}
		if strings.Contains(strings.ToLower(p.Name[m[2]:m[3]]), "4k") {
			has4K = true
		} else {
			hasHDR = true
		}
		p.Name = strings.TrimSpace(p.Name[:m[0]])
	}
	if m := seasonSuffix.FindStringSubmatch(p.Name); m != nil {
		p.Name = strings.TrimSpace(m[1])
		p.Season, _ = strconv.Atoi(m[2])
	}
	if has4K {
		p.Badges = append(p.Badges, "4K")
	}
	if hasHDR {
		p.Badges = append(p.Badges, "HDR")
	}
	return p
}

// Issue reports one issue of a programme that the library lists by itself, as
// a film: «Name (сезон 1, выпуск 99)».
func (i Item) Issue() bool { return issueSuffix.MatchString(i.Title) }

// Key is what two spellings of a title's name share: the version and season
// marks, punctuation and case do not count, and ё is е.
func Key(title string) string {
	name := strings.ToLower(ParseTitle(title).Name)
	var b strings.Builder
	gap := false
	for _, r := range name {
		if r == 'ё' {
			r = 'е'
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			gap = true
			continue
		}
		if gap && b.Len() > 0 {
			b.WriteByte(' ')
		}
		gap = false
		b.WriteRune(r)
	}
	return b.String()
}
