package stream

import (
	"bytes"
	"net/url"
	"strings"
	"unicode"
)

// Adapted from the «Online» addon's playlist rewriting (the same licence).

// resolveURI resolves ref against base: an absolute http(s) URL with a host
// and no userinfo.
func resolveURI(base *url.URL, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.IndexFunc(ref, unicode.IsControl) >= 0 {
		return "", false
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	abs := base.ResolveReference(u)
	if (abs.Scheme != "http" && abs.Scheme != "https") || abs.Hostname() == "" || abs.User != nil {
		return "", false
	}
	if u.IsAbs() {
		return ref, true // as given: a signature may depend on the encoding
	}
	return abs.String(), true
}

// eachAttr calls f with each name and value (as written, quotes kept) of the
// attribute list of an HLS tag; f true stops. Values in quotes may hold
// commas and "=".
func eachAttr(tag string, f func(name, value string) bool) {
	colon := strings.IndexByte(tag, ':')
	if colon < 0 {
		return
	}
	rest := tag[colon+1:]
	for len(rest) > 0 {
		eq := strings.IndexAny(rest, "=,")
		if eq < 0 {
			return
		}
		if rest[eq] == ',' {
			rest = rest[eq+1:]
			continue
		}
		name := strings.TrimSpace(rest[:eq])
		rest = rest[eq+1:]
		var value string
		if strings.HasPrefix(rest, `"`) {
			if end := strings.IndexByte(rest[1:], '"'); end < 0 { // unterminated: the rest is the value
				value, rest = rest, ""
			} else {
				value, rest = rest[:end+2], rest[end+2:]
			}
		} else if c := strings.IndexByte(rest, ','); c >= 0 {
			value, rest = rest[:c], rest[c:]
		} else {
			value, rest = rest, ""
		}
		if f(name, value) {
			return
		}
		rest = strings.TrimPrefix(rest, ",")
	}
}

// rewriteTag replaces the URI="…" attribute values of a tag.
func rewriteTag(tag string, proxied func(string) string) string {
	if !strings.Contains(tag, `URI="`) {
		return tag
	}
	var out []string
	eachAttr(tag, func(name, value string) bool {
		if name == "URI" && len(value) >= 2 {
			value = `"` + proxied(value[1:len(value)-1]) + `"`
		}
		out = append(out, name+"="+value)
		return false
	})
	return tag[:strings.IndexByte(tag, ':')+1] + strings.Join(out, ",")
}

// rewrite sends every URI of a playlist through proxied (resolved against
// base). Comments are left out, and so is a tag that says the secret
// outside its URI. A URI that is not http(s) is dropped: its line becomes
// a bare "#", a URI attribute becomes empty.
func rewrite(body []byte, base *url.URL, secret string, proxied func(abs string) string) []byte {
	to := func(ref string) string {
		abs, ok := resolveURI(base, ref)
		if !ok {
			return ""
		}
		return proxied(abs)
	}
	var out bytes.Buffer
	for _, l := range lines(body) {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			continue
		case strings.HasPrefix(t, "#EXT"):
			if secret != "" && strings.Contains(rewriteTag(t, func(string) string { return "" }), secret) {
				continue
			}
			t = rewriteTag(t, to)
		case t[0] == '#':
			continue
		default:
			if t = to(t); t == "" {
				t = "#"
			}
		}
		out.WriteString(t)
		out.WriteByte('\n')
	}
	return out.Bytes()
}
