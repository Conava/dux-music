package source

import (
	"bytes"
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SniffLen is how much of a file tells whether it is media.
const SniffLen = 512

// Document says that a file starting with head is no media at all: it is empty,
// or a JSON, XML or HTML document.
func Document(head []byte) bool {
	s := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	if len(s) == 0 {
		return true
	}
	switch s[0] {
	case '{', '[':
		rest := bytes.TrimLeft(s[1:], " \t\r\n")
		return len(rest) > 0 && bytes.IndexByte([]byte(`"{}]`), rest[0]) >= 0
	case '<':
		low := strings.ToLower(string(s[:min(len(s), 32)]))
		for _, start := range []string{"<?xml", "<!doctype", "<!--", "<html", "<head", "<body", "<subsonic-response"} {
			if strings.HasPrefix(low, start) {
				return true
			}
		}
	}
	return false
}

// NoMedia judges a reply by its content type and first bytes. Servers send
// wrong types both ways, so audio under a text type passes as long as it isn't
// readable text.
func NoMedia(contentType string, head []byte) bool {
	if len(head) == 0 {
		return false // a length of its own, which the caller sees
	}
	if Document(head) {
		return true
	}
	kind, _, _ := mime.ParseMediaType(contentType)
	textual := strings.HasPrefix(kind, "text/") || strings.Contains(kind, "json") || strings.Contains(kind, "xml")
	return textual && readable(head)
}

// readable says that head is text; its last rune may be cut off.
func readable(head []byte) bool {
	for len(head) > 0 {
		r, n := utf8.DecodeRune(head)
		if r == utf8.RuneError && n == 1 {
			return !utf8.FullRune(head)
		}
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return false
		}
		head = head[n:]
	}
	return true
}
