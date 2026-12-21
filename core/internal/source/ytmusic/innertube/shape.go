package innertube

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// maxShapeItems bounds how many elements of one array the shape lists.
const maxShapeItems = 6

// AccountShape describes what the account switcher answers for the Google
// account at index user, as a key tree. Every string is reduced to its kind
// and length, so the text holds no name, email, id or address. ok is false
// once the index is refused or logged out, which ends the probe of a session.
func (c *Client) AccountShape(ctx context.Context, user int) (text string, ok bool) {
	var b strings.Builder
	ok = true
	fmt.Fprintf(&b, "AuthUser %d\n", user)
	n, err := c.accountsAs(ctx, user)
	if err != nil {
		fmt.Fprintf(&b, "  error: %v\n", err)
		ok = false
	} else {
		fmt.Fprintf(&b, "  logged_in: %s\n", loginFlag(n))
		fmt.Fprintf(&b, "  counts: accountItem=%d accountItemSectionRenderer=%d googleAccountHeaderRenderer=%d accountSectionListRenderer=%d multiPageMenuSectionRenderer=%d\n",
			len(n.Find("accountItem")), len(n.Find("accountItemSectionRenderer")), len(n.Find("googleAccountHeaderRenderer")),
			len(n.Find("accountSectionListRenderer")), len(n.Find("multiPageMenuSectionRenderer")))
		writeShape(&b, n.v, "", 1)
	}
	return b.String(), ok
}

func loginFlag(n Node) string {
	for _, svc := range n.Get("responseContext", "serviceTrackingParams").Arr() {
		for _, p := range svc.Get("params").Arr() {
			if p.Get("key").Str() == "logged_in" {
				return p.Get("value").Str()
			}
		}
	}
	return "absent"
}

func writeShape(b *strings.Builder, v any, key string, depth int) {
	pad := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case map[string]any:
		fmt.Fprintf(b, "%s%s{\n", pad, label(key))
		for _, k := range slices.Sorted(maps.Keys(x)) {
			writeShape(b, x[k], k, depth+1)
		}
		fmt.Fprintf(b, "%s}\n", pad)
	case []any:
		fmt.Fprintf(b, "%s%s[%d]\n", pad, label(key), len(x))
		for i, e := range x {
			if i == maxShapeItems {
				fmt.Fprintf(b, "%s  ... %d more\n", pad, len(x)-i)
				break
			}
			writeShape(b, e, "", depth+1)
		}
	case string:
		fmt.Fprintf(b, "%s%s%s\n", pad, label(key), redact(key, x))
	case bool:
		fmt.Fprintf(b, "%s%s%t\n", pad, label(key), x)
	case float64:
		fmt.Fprintf(b, "%s%s<number>\n", pad, label(key))
	default:
		fmt.Fprintf(b, "%s%snull\n", pad, label(key))
	}
}

func label(key string) string {
	if key == "" {
		return ""
	}
	return key + ": "
}

// redact reduces a string to its kind; only the authuser value of a sign-in address survives.
func redact(key, s string) string {
	switch {
	case looksLikeEmail(s) && !strings.HasPrefix(s, "@"):
		return "<email>"
	case strings.Contains(s, "@") && slices.ContainsFunc(strings.Fields(s), looksLikeEmail):
		return fmt.Sprintf("<text with email, len=%d>", len(s))
	case key == "pageId" || isLongDigits(s):
		return "<pageid>"
	case strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "/signin") || strings.HasPrefix(s, "/"):
		if u, err := url.Parse(s); err == nil {
			if au := u.Query().Get("authuser"); au != "" {
				if _, err := strconv.Atoi(au); err == nil {
					return "<url authuser=" + au + ">"
				}
			}
		}
		return "<url>"
	}
	return fmt.Sprintf("<string len=%d>", len(s))
}

func isLongDigits(s string) bool {
	if len(s) < 15 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
