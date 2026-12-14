package innertube

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// origin is what the web app sends as Origin and what the SAPISIDHASH signs,
// whatever Options.Base says.
const origin = "https://music.youtube.com"

// consentCookie accepts the EU cookie consent so the API answers instead of
// redirecting to a consent page.
const consentCookie = "SOCS=CAISAiAD"

// maxCookieInput caps what ParseCookies reads; a browser's whole YouTube jar is a few KiB.
const maxCookieInput = 64 << 10

// Cookies is a signed-in browser session in Cookie header order.
type Cookies struct {
	pairs [][2]string
}

// ParseCookies reads a Cookie header (with or without "Cookie:") or a
// Netscape cookies.txt. Only youtube.com and its subdomains count. The
// session needs SAPISID or __Secure-3PAPISID. Errors never quote the input.
func ParseCookies(text string) (Cookies, error) {
	var c Cookies
	if len(text) > maxCookieInput {
		return c, errors.New("the cookies are too large")
	}
	text = strings.TrimSpace(text)
	for _, r := range text {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return c, errors.New("the cookies contain a control character")
		}
	}
	var err error
	if strings.Contains(text, "\t") {
		err = c.parseNetscape(text)
	} else {
		err = c.parseHeader(text)
	}
	if err != nil {
		return Cookies{}, err
	}
	if c.sapisid() == "" {
		return Cookies{}, errors.New("no SAPISID cookie: sign in to YouTube Music first")
	}
	return c, nil
}

func (c *Cookies) parseHeader(text string) error {
	if strings.ContainsAny(text, "\r\n") {
		return errors.New("a cookie header is one line")
	}
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "Cookie:"), "cookie:"))
	for _, part := range strings.Split(text, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return errors.New("a cookie is not name=value")
		}
		if err := c.set(strings.TrimSpace(k), strings.TrimSpace(v)); err != nil {
			return err
		}
	}
	return nil
}

func (c *Cookies) parseNetscape(text string) error {
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, ok := strings.CutPrefix(line, "#HttpOnly_"); ok {
			line = rest
		} else if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			return fmt.Errorf("cookies.txt line %d: expected 7 tab-separated fields", i+1)
		}
		domain := strings.TrimPrefix(f[0], ".")
		if domain != "youtube.com" && !strings.HasSuffix(domain, ".youtube.com") {
			continue
		}
		if err := c.set(f[5], f[6]); err != nil {
			return err
		}
	}
	return nil
}

// set stores a pair. Names and values that could break out of a header are refused.
func (c *Cookies) set(name, value string) error {
	if name == "" || strings.ContainsAny(name, ";=, \"\\\t\r\n") {
		return errors.New("a cookie name is not valid")
	}
	if strings.ContainsAny(value, ";\r\n") {
		return errors.New("a cookie value is not valid")
	}
	for i := range c.pairs {
		if c.pairs[i][0] == name {
			c.pairs[i][1] = value
			return nil
		}
	}
	c.pairs = append(c.pairs, [2]string{name, value})
	return nil
}

func (c *Cookies) remove(name string) bool {
	for i := range c.pairs {
		if c.pairs[i][0] == name {
			c.pairs = append(c.pairs[:i:i], c.pairs[i+1:]...)
			return true
		}
	}
	return false
}

func (c Cookies) get(name string) string {
	for _, p := range c.pairs {
		if p[0] == name {
			return p[1]
		}
	}
	return ""
}

func (c Cookies) clone() Cookies {
	return Cookies{pairs: append([][2]string(nil), c.pairs...)}
}

func (c Cookies) sapisid() string {
	if v := c.get("SAPISID"); v != "" {
		return v
	}
	return c.get("__Secure-3PAPISID")
}

// Header is the Cookie header value.
func (c Cookies) Header() string {
	var b strings.Builder
	for i, p := range c.pairs {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(p[0] + "=" + p[1])
	}
	return b.String()
}

// authorization is the header the web app sends: SAPISIDHASH, plus the 1P and
// 3P variants when those cookies exist.
func (c Cookies) authorization(unix int64) string {
	parts := []string{sapisidHash("SAPISIDHASH", c.sapisid(), unix)}
	if v := c.get("__Secure-1PAPISID"); v != "" {
		parts = append(parts, sapisidHash("SAPISID1PHASH", v, unix))
	}
	if v := c.get("__Secure-3PAPISID"); v != "" {
		parts = append(parts, sapisidHash("SAPISID3PHASH", v, unix))
	}
	return strings.Join(parts, " ")
}

func sapisidHash(scheme, sid string, unix int64) string {
	ts := strconv.FormatInt(unix, 10)
	sum := sha1.Sum([]byte(ts + " " + sid + " " + origin))
	return scheme + " " + ts + "_" + hex.EncodeToString(sum[:])
}
