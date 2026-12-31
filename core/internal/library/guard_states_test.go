package library

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// cabin is a library with a plain http server at home and https addresses
// beside it: the server's own and a wrong one. Who the server is may be known
// from either address.
type cabin struct {
	t                 *testing.T
	m                 *Manager
	network           string
	home, away, wrong *reached
}

var cabinEvents = map[string]func(c *cabin){
	"save the second":  func(c *cabin) { c.second(c.away.URL) },
	"save a wrong one": func(c *cabin) { c.second(c.wrong.URL) },
	"remove it":        func(c *cabin) { c.second("") },
	"change the first": func(c *cabin) {
		lib, err := c.m.library(c.t.Context(), "srv")
		require.NoError(c.t, err)
		next := abroad(c.home)
		if lib.Config["url"] == next {
			next += "/music"
		}
		_, err = c.m.Update(c.t.Context(), "srv", "", map[string]any{"url": next}, map[string]string{})
		require.NoError(c.t, err)
	},
	// Refused when the server doesn't answer as the one known.
	"use here": func(c *cabin) { _ = c.m.SetConnection(c.t.Context(), "srv", ConnectionChange{UseHere: true}) },
	"go home":  func(c *cabin) { c.goTo("home") },
	"go away":  func(c *cabin) { c.goTo("cafe") },
	"lose what is known": func(c *cabin) {
		if err := os.Remove(reach.StateFile(c.m.env.CacheDir, "srv")); !os.IsNotExist(err) {
			require.NoError(c.t, err)
		}
	},
	"another server at the first address": func(c *cabin) {
		c.home.other.Store(true)
		c.home.down.Store(false)
	},
}

func newCabin(t *testing.T) *cabin {
	c := &cabin{t: t, network: "home", home: newReached(t, "navidrome", false), away: newReached(t, "navidrome", true), wrong: newReached(t, "gonic", true)}
	onNetwork(t, &c.network)
	c.m, _ = subsonicManager(t, abroad(c.home))
	for _, s := range []*reached{c.away, c.wrong} {
		require.NoError(t, c.m.SetConnection(t.Context(), "srv", trustOf(s)))
	}
	return c
}

func (c *cabin) second(address string) {
	require.NoError(c.t, c.m.SetConnection(c.t.Context(), "srv", ConnectionChange{SecondAddress: &address}))
}

func (c *cabin) goTo(network string) {
	c.network = network
	c.home.down.Store(network != "home")
	c.m.forgetAddresses("srv")
}

func (c *cabin) ping() error {
	src, err := c.m.get("srv")
	require.NoError(c.t, err)
	_, err = src.(source.Pinger).Ping(c.t.Context())
	return err
}

func (c *cabin) do(events ...string) {
	for _, name := range events {
		event, ok := cabinEvents[name]
		require.True(c.t, ok, name)
		known, second, signIns := c.known(), c.secondAddress(), c.home.strangerSignIns.Load()
		event(c)
		// Using the library is what learns who the server is.
		_ = c.ping()
		// While an https address says who the server is, only Use here, or
		// an event that forgets it, hands another one the sign-in.
		forgets := second != c.secondAddress() || name == "change the first" || name == "lose what is known"
		if strings.HasSuffix(known, "second") && !forgets && name != "use here" {
			require.Equal(c.t, signIns, c.home.strangerSignIns.Load(), "a stranger got the sign-in: %s", name)
		}
	}
}

func (c *cabin) secondAddress() string {
	lib, err := c.m.library(c.t.Context(), "srv")
	require.NoError(c.t, err)
	address, _ := lib.Config[source.ConfigSecondURL].(string)
	return address
}

// known is which address said who the server is, and whether that was the
// server.
func (c *cabin) known() string {
	var k struct{ Identity, From string }
	data, err := os.ReadFile(reach.StateFile(c.m.env.CacheDir, "srv"))
	if err != nil || json.Unmarshal(data, &k) != nil || k.Identity == "" {
		return "nothing"
	}
	from := "first"
	if k.From != "" {
		from = "second"
	}
	if strings.Contains(k.Identity, "gonic") || strings.Contains(k.Identity, "stranger") {
		return "wrong " + from
	}
	return from
}

// works says the right server is reached at home over the first address and
// away over the second.
func (c *cabin) works() bool {
	c.goTo("home")
	before := c.home.count()
	if c.ping() != nil || c.home.count() == before {
		return false
	}
	c.goTo("cafe")
	before, plain := c.away.count(), c.home.count()
	return c.ping() == nil && c.away.count() > before && c.home.count() == plain
}

// correct is what the user does with the right addresses at hand, at home.
func (c *cabin) correct() {
	c.home.other.Store(false)
	c.do("go home", "save the second", "use here")
}

var cabinStarts = map[string][]string{
	"nothing known":           nil,
	"known from the first":    {"go home", "save the second"},
	"known from the second":   {"go away", "save the second"},
	"wrong one from a second": {"go away", "save a wrong one"},
}

func TestWhoTheServerIsThroughEveryEvent(t *testing.T) {
	for _, row := range []struct {
		start, events, want string
		// removing says correcting the addresses isn't enough: the second one
		// has to be removed and added again.
		removing bool
	}{
		{start: "nothing known", events: "go home, save the second", want: "first"},
		{start: "nothing known", events: "go away, save the second", want: "second"},
		{start: "nothing known", events: "go away, save a wrong one", want: "wrong second"},
		{start: "nothing known", events: "change the first", want: "nothing"},
		{start: "nothing known", events: "lose what is known", want: "nothing"},

		{start: "known from the first", events: "go away, save a wrong one", want: "first"},
		{start: "known from the first", events: "remove it", want: "nothing"},
		{start: "known from the first", events: "go away, change the first", want: "second"},
		{start: "known from the first", events: "change the first", want: "first"},
		{start: "known from the first", events: "another server at the first address, use here", want: "first"},
		{start: "known from the first", events: "go away, use here", want: "first"},
		{start: "known from the first", events: "lose what is known, go away", want: "second"},

		{start: "known from the second", events: "go away, save a wrong one", want: "wrong second"},
		{start: "known from the second", events: "remove it", want: "nothing"},
		{start: "known from the second", events: "change the first", want: "second"},
		{start: "known from the second", events: "go home", want: "second"},
		{start: "known from the second", events: "go home, use here", want: "first"},
		{start: "known from the second", events: "lose what is known, go away", want: "second"},
		{start: "known from the second", events: "another server at the first address, save the second", want: "second"},
		{start: "known from the second", events: "another server at the first address, go home", want: "second"},
		// The user's word on a network with something else at that name.
		{start: "known from the second", events: "another server at the first address, go home, use here", want: "wrong first", removing: true},

		{start: "wrong one from a second", events: "go away, save the second", want: "second"},
		{start: "wrong one from a second", events: "remove it", want: "nothing"},
		{start: "wrong one from a second", events: "remove it, save a wrong one", want: "wrong second"},
		{start: "wrong one from a second", events: "go home, use here", want: "first"},
		{start: "wrong one from a second", events: "use here", want: "wrong second"},
		{start: "wrong one from a second", events: "change the first", want: "wrong second"},
		{start: "wrong one from a second", events: "lose what is known, go away", want: "wrong second"},

		{start: "nothing known", events: "another server at the first address, go home, save the second", want: "wrong first", removing: true},
	} {
		t.Run(row.start+": "+row.events, func(t *testing.T) {
			c := newCabin(t)
			c.do(cabinStarts[row.start]...)
			c.do(strings.Split(row.events, ", ")...)
			assert.Equal(t, row.want, c.known())
			c.correct()
			if row.removing {
				require.False(t, c.works())
				c.do("go home", "remove it")
				c.correct()
			}
			assert.True(t, c.works())
		})
	}
}
