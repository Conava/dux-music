package innertube

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/source/ytmusic/link"
)

const (
	// MaxAuthUser bounds the Google account index; the web app signs in a handful at most.
	MaxAuthUser = 9
	// maxAccounts bounds the switcher's list.
	maxAccounts = 24
)

var pageIDPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// ValidPageID says whether s can be a brand account's page id.
func ValidPageID(s string) bool { return pageIDPattern.MatchString(s) }

// Identity says which of the session's accounts requests act as: the Google
// account by its index in the browser's sign-in order, and for a brand account
// the page id of its channel. The zero value is the first account.
type Identity struct {
	AuthUser int
	PageID   string
}

// AccountChoice is one entry of the account switcher.
type AccountChoice struct {
	Identity
	Name   string
	Handle string
	// Email is empty for a brand account, whose line shows its subscribers.
	Email string
	Photo string
	// gaia is the Google account id the service gives, to tell one account from another that repeats it.
	gaia string
}

// Key tells the account from the others of the session when the browser's
// sign-in order changes, which AuthUser follows. The service's id comes first;
// without one the visible name and email stand in.
func (a AccountChoice) Key() string {
	if a.gaia != "" {
		return "g" + a.gaia + ":" + a.PageID
	}
	return "n" + strings.Join([]string{a.Name, a.Handle, a.Email, a.PageID}, "\x00")
}

// accountsBody is empty: the switcher's requestType and callCircumstance make
// the service answer with no accounts at all.
var accountsBody = map[string]any{}

// accountsAs asks the switcher as the Google account at index user.
func (c *Client) accountsAs(ctx context.Context, user int) (Node, error) {
	return c.switcherAs(ctx, accountsBody, user)
}

// switcherAs posts body to the switcher as the Google account at index user.
// The reply may carry no login flag, so only an explicit "0", a refusal or no
// session at all counts as logged out.
func (c *Client) switcherAs(ctx context.Context, body map[string]any, user int) (Node, error) {
	if !c.SignedIn() {
		return Node{}, ErrSignedOut
	}
	n, err := c.postAs(ctx, "account/accounts_list", body, AuthOptional, c.opts.Lang, Identity{AuthUser: user})
	var he HTTPError
	switch {
	case errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden):
		return Node{}, ErrSignedOut
	case err != nil:
		return Node{}, err
	case explicitlyLoggedOut(n):
		return Node{}, ErrSignedOut
	}
	return n, nil
}

func explicitlyLoggedOut(n Node) bool {
	for _, svc := range n.Get("responseContext", "serviceTrackingParams").Arr() {
		for _, p := range svc.Get("params").Arr() {
			if p.Get("key").Str() == "logged_in" {
				return p.Get("value").Str() == "0"
			}
		}
	}
	return false
}

// Accounts lists the accounts of the session. The account list answers for one
// Google account per request, the one at X-Goog-AuthUser, so it is asked for each
// index in turn until one fails, is logged out or adds nothing new.
func (c *Client) Accounts(ctx context.Context) ([]AccountChoice, error) {
	var out []AccountChoice
	seen := map[string]bool{}
	identities := map[Identity]bool{}
	for user := 0; user <= MaxAuthUser; user++ {
		n, err := c.accountsAs(ctx, user)
		if err != nil {
			if user == 0 || ctx.Err() != nil {
				return nil, err
			}
			if !errors.Is(err, ErrSignedOut) {
				log.Infof("account list: stopped at index %d: %v", user, err)
			}
			break
		}
		added := false
		for _, a := range parseAccounts(n, user) {
			key := strings.Join([]string{a.Name, a.Handle, a.Email, a.Photo, a.PageID}, "\x00")
			if a.gaia != "" {
				key = a.gaia + "\x00" + a.PageID
			}
			if seen[key] || identities[a.Identity] {
				continue
			}
			seen[key], identities[a.Identity] = true, true
			added = true
			out = append(out, a)
		}
		if !added || len(out) >= maxAccounts {
			break
		}
	}
	return out[:min(len(out), maxAccounts)], nil
}

// AccountsOnce lists what the client's own Google account can act as, with one
// request and never a second one. retryAfter is the wait a refusal asked for.
func (c *Client) AccountsOnce(ctx context.Context) (list []AccountChoice, retryAfter time.Duration, err error) {
	if !c.SignedIn() {
		return nil, 0, ErrSignedOut
	}
	id := Identity{AuthUser: c.opts.Identity.AuthUser}
	payload, err := json.Marshal(c.withContext(accountsBody, true, c.opts.Lang, id))
	if err != nil {
		return nil, 0, errors.New("couldn't build the request")
	}
	n, retryAfter, err := c.once(link.Once(ctx), "account/accounts_list", payload, true, AuthOptional, id)
	switch {
	case err != nil:
		return nil, retryAfter, err
	case explicitlyLoggedOut(n):
		return nil, 0, ErrSignedOut
	}
	return parseAccounts(n, id.AuthUser), 0, nil
}

// parseAccounts reads the items of an account list reply. The Google
// account's email is in the header of its section list; it goes to the
// account's own item, not to the brand accounts listed beside it.
func parseAccounts(n Node, requestUser int) []AccountChoice {
	var out []AccountChoice
	lists := n.Find("accountSectionListRenderer")
	if len(lists) == 0 {
		lists = []Node{n}
	}
	for _, list := range lists {
		var header string
		for _, w := range strings.Fields(source.Clean(list.Get("header", "googleAccountHeaderRenderer", "email").Runs())) {
			if w = strings.Trim(w, "<>(),;"); looksLikeEmail(w) {
				header = w
				break
			}
		}
		for _, item := range list.Find("accountItem") {
			a, ok := parseAccountItem(item, requestUser)
			if !ok {
				continue
			}
			if a.Email == "" && a.PageID == "" {
				a.Email = header
			}
			out = append(out, a)
		}
	}
	return out
}

func parseAccountItem(item Node, requestUser int) (AccountChoice, bool) {
	name := source.Clean(item.Get("accountName").Runs())
	if name == "" {
		return AccountChoice{}, false
	}
	indexed := false
	a := AccountChoice{
		Identity: Identity{AuthUser: requestUser},
		Name:     name,
		Handle:   source.Clean(item.Get("channelHandle").Runs()),
	}
	if byline := source.Clean(item.Get("accountByline").Runs()); looksLikeEmail(byline) {
		a.Email = byline
	}
	if thumbs := item.Get("accountPhoto", "thumbnails").Arr(); len(thumbs) > 0 {
		if u, err := url.Parse(thumbs[0].Get("url").Str()); err == nil && u.Scheme == "https" && u.Host != "" {
			// A cover id is the address without its size suffix.
			a.Photo, _, _ = strings.Cut(u.String(), "=")
		}
	}
	for _, t := range item.Get("serviceEndpoint", "selectActiveIdentityEndpoint", "supportedTokens").Arr() {
		if g := t.Get("accountStateToken", "obfuscatedGaiaId").Str(); g != "" && len(g) <= 64 {
			a.gaia = g
		}
		if id := t.Get("pageIdToken", "pageId").Str(); ValidPageID(id) {
			a.PageID = id
		}
		if raw := t.Get("accountSigninToken", "signinUrl").Str(); raw != "" {
			if u, err := url.Parse(raw); err == nil {
				if i, err := strconv.Atoi(u.Query().Get("authuser")); err == nil && i >= 0 && i <= MaxAuthUser {
					a.AuthUser = i
					indexed = true
				}
			}
		}
	}
	return a, indexed || a.PageID != "" || item.Get("isSelected").Bool()
}

func looksLikeEmail(s string) bool {
	at := strings.Index(s, "@")
	return at > 0 && at < len(s)-1 && !strings.ContainsAny(s, " \t")
}
