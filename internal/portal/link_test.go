package portal

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	l, err := ParseLink("  portal::[key:abc123-def]http://video.example.test:8080/api/v1/  ")
	if err != nil {
		t.Fatal(err)
	}
	if l.Key != "abc123-def" || l.URL != "http://video.example.test:8080/api/v1/" || l.HostPort() != "video.example.test:8080" {
		t.Fatalf("parsed %q %q %q", l.Key, l.URL, l.HostPort())
	}
	l, err = ParseLink("portal::[key:k1]https://example.test/api")
	if err != nil || l.HostPort() != "example.test:443" {
		t.Fatalf("https: %v %q", err, l.HostPort())
	}
}

func TestParseLinkRefuses(t *testing.T) {
	for _, s := range []string{
		"", "http://example.test/api", "portal::http://example.test/api", "portal::[key:]http://example.test/",
		"portal::[key:abc]", "portal::[key:abc]ftp://example.test/", "portal::[key:abc]http://",
		"portal::[key:abc]http://user:pass@example.test/", "portal::[key:a b]http://example.test/",
		"portal::[key:abc]http://example.test/a b", "portal::[key:abc]http://example.test/\nx",
		"portal::[key:abc", "portal::[key:" + strings.Repeat("a", 300) + "]http://example.test/",
		"portal::[key:abc]http://example.test/" + strings.Repeat("a", 3000),
	} {
		if _, err := ParseLink(s); err == nil {
			t.Errorf("%q: accepted", s)
		} else if strings.Contains(err.Error(), "abc") {
			t.Errorf("%q: the error repeats the key: %v", s, err)
		}
	}
}

func TestLinkNeverPrintsTheKey(t *testing.T) {
	l, err := ParseLink("portal::[key:SECRETKEY]http://example.test/api/v1/?token=SECRETKEY")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{l.Masked(), l.String(), fmt.Sprintf("%v %+v %#v %s", l, l, l, &l)} {
		if strings.Contains(s, "SECRET") {
			t.Errorf("leaks: %s", s)
		}
	}
	if want := "portal::[key:••••]http://example.test/…"; l.Masked() != want {
		t.Errorf("masked = %q, want %q", l.Masked(), want)
	}
}
