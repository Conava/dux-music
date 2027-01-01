package ytmusic

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

// The library config keys of the account a session acts as. A library
// without them acts as the first account, as every library did before.
const (
	configAccountIndex = "accountIndex"
	configAccountPage  = "accountPage"
	// configAccountKey is the account's own id, which survives a change in the
	// browser's sign-in order that moves its index.
	configAccountKey = "accountKey"
)

var (
	_ source.AccountPicker = (*Source)(nil)
	_ source.AccountShaper = (*Source)(nil)
)

// AccountShape implements source.AccountShaper: the switcher's reply as each
// Google account index sees it, up to the first one that is refused.
func (s *Source) AccountShape(ctx context.Context) string {
	var out strings.Builder
	for user := 0; user <= innertube.MaxAuthUser; user++ {
		text, ok := s.client.AccountShape(ctx, user)
		out.WriteString(text)
		if !ok {
			break
		}
	}
	return out.String()
}

var errNoAccounts = errors.New("a source without an account has no accounts to choose from")

// identityOf reads the account a library acts as. Stored values are checked,
// as the file can be edited; anything out of range means the first account.
func identityOf(config map[string]any) innertube.Identity {
	var id innertube.Identity
	if f, ok := config[configAccountIndex].(float64); ok && f >= 0 && f <= innertube.MaxAuthUser && f == float64(int(f)) {
		id.AuthUser = int(f)
	}
	if i, ok := config[configAccountIndex].(int); ok && i >= 0 && i <= innertube.MaxAuthUser {
		id.AuthUser = i
	}
	if p, ok := config[configAccountPage].(string); ok && innertube.ValidPageID(p) {
		id.PageID = p
	}
	return id
}

// accountMark names the account a library acts as without saying who it is:
// what SameAccount goes by, hashed.
func accountMark(config map[string]any) string {
	anonymous, _ := config[source.ConfigAnonymous].(bool)
	user, _ := config["username"].(string)
	key, _ := config[configAccountKey].(string)
	id := identityOf(config)
	if key != "" {
		// the index follows the browser's sign-in order
		id = innertube.Identity{}
	}
	return hashed(fmt.Sprint(anonymous, "\x00", strings.ToLower(user), "\x00", key, "\x00", choiceID(id)))
}

func choiceID(id innertube.Identity) string {
	s := strconv.Itoa(id.AuthUser)
	if id.PageID != "" {
		s += ":" + id.PageID
	}
	return s
}

// SameAccount implements source.AccountPicker: by the account's id when both
// configs have one, else by index and page.
func (s *Source) SameAccount(a, b map[string]any) bool {
	ka, _ := a[configAccountKey].(string)
	kb, _ := b[configAccountKey].(string)
	if ka != "" && kb != "" {
		return ka == kb
	}
	return identityOf(a) == identityOf(b)
}

// isCurrent says whether a is the account a library config acts as. With the
// config's account id that is the id; without one (a library made before it
// was kept) it is the stored index and page together with the username, so an
// index the browser has moved on to another person doesn't match.
func isCurrent(config map[string]any, a innertube.AccountChoice) bool {
	if key, _ := config[configAccountKey].(string); key != "" {
		return a.Key() == key
	}
	if a.Identity != identityOf(config) {
		return false
	}
	user, _ := config["username"].(string)
	return user == "" || strings.EqualFold(user, cmp.Or(a.Handle, a.Name))
}

// Accounts lists the accounts the session can act as, the library's own marked.
func (s *Source) Accounts(ctx context.Context) ([]source.AccountChoice, error) {
	// Asked without a session, the service would answer as signed out, which
	// must not read as a refused sign-in.
	if isAnonymous(s.lib) {
		return nil, errNoAccounts
	}
	list, err := s.client.Accounts(ctx)
	if err != nil {
		return nil, s.fail(err)
	}
	out := make([]source.AccountChoice, 0, len(list))
	for _, a := range list {
		var page any
		if a.PageID != "" {
			page = a.PageID
		}
		out = append(out, source.AccountChoice{
			ID: choiceID(a.Identity), Name: a.Name, Handle: a.Handle, Email: a.Email, Photo: a.Photo,
			Brand: a.PageID != "", Selected: isCurrent(s.lib.Config, a), Key: a.Key(),
			Config: map[string]any{
				configAccountIndex: a.AuthUser,
				configAccountPage:  page,
				configAccountKey:   a.Key(),
				// The identity Ping reports, so choosing an account is a change of account.
				"username": cmp.Or(a.Handle, a.Name),
				"account":  a.Name,
			},
		})
	}
	return out, nil
}
