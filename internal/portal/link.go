// Package portal speaks to an IPTV provider's video library: the link that
// names it, the JSON requests it answers, and how its titles match the
// films and series the server knows.
package portal

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"unicode"
)

// A link: portal::[key:<KEY>]<http(s) URL>.
const (
	linkPrefix = "portal::[key:"
	maxKey     = 256
	maxURL     = 2048
)

// ErrLink: the text is not a link to a library. It never repeats the text.
var ErrLink = errors.New("not a portal link")

// Link is the library's address and the subscriber's key. Both are secret:
// printing a Link prints it masked.
type Link struct {
	Key, URL string
}

// ParseLink reads a link as the provider gives it.
func ParseLink(s string) (Link, error) {
	s = strings.TrimSpace(s)
	if len(s) < len(linkPrefix) || !strings.EqualFold(s[:len(linkPrefix)], linkPrefix) {
		return Link{}, ErrLink
	}
	key, raw, ok := strings.Cut(s[len(linkPrefix):], "]")
	if !ok || key == "" || len(key) > maxKey || len(raw) > maxURL || hasSpace(key) || hasSpace(raw) {
		return Link{}, ErrLink
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return Link{}, ErrLink
	}
	return Link{Key: key, URL: raw}, nil
}

func hasSpace(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0
}

// Raw is the link as it was given, to be kept by the store.
func (l Link) Raw() string { return linkPrefix + l.Key + "]" + l.URL }

// HostPort is the API's lower-cased host:port.
func (l Link) HostPort() string {
	u, err := url.Parse(l.URL)
	if err != nil {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return strings.ToLower(net.JoinHostPort(u.Hostname(), port))
}

// Masked is the link as it may be shown: the host, no key, no path.
func (l Link) Masked() string {
	u, err := url.Parse(l.URL)
	if err != nil || u.Host == "" {
		return ""
	}
	return linkPrefix + "••••]" + u.Scheme + "://" + u.Host + "/…"
}

func (l Link) String() string   { return l.Masked() }
func (l Link) GoString() string { return l.Masked() }
