package innertube

import "strconv"

// Lang is the hl a call that doesn't pick one sends.
func (c *Client) Lang() string { return c.opts.Lang }

// AuthUser is the X-Goog-AuthUser index a signed call sends.
func (c *Client) AuthUser() string { return strconv.Itoa(c.opts.Identity.AuthUser) }

// ActsAsPage says whether signed calls act as a brand account's page.
func (c *Client) ActsAsPage() bool { return c.opts.Identity.PageID != "" }

// LoggedIn reads the login flag of a reply's responseContext: "1", "0", or
// "absent" when the reply has none.
func LoggedIn(n Node) string {
	for _, svc := range n.Get("responseContext", "serviceTrackingParams").Arr() {
		for _, p := range svc.Get("params").Arr() {
			if p.Get("key").Str() == "logged_in" {
				return p.Get("value").Str()
			}
		}
	}
	return "absent"
}
