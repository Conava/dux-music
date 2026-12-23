package ytmusic

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
)

func switcherSource(t *testing.T, config map[string]any) (*Source, *http.Request) {
	t.Helper()
	var last http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = *r.Clone(r.Context())
		switch r.URL.Path {
		case "/youtubei/v1/account/accounts_list":
			switch r.Header.Get("X-Goog-AuthUser") {
			case "0":
				_, _ = w.Write(coreFixture(t, "accounts-list.json"))
			case "1":
				_, _ = w.Write(coreFixture(t, "accounts-list-user1.json"))
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		default:
			_, _ = w.Write(coreFixture(t, "account.json"))
		}
	}))
	t.Cleanup(srv.Close)
	secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true, Config: config},
		source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	t.Cleanup(func() { conns.Delete(srv.URL) })
	t.Cleanup(func() { _ = s.Close() })
	return s, &last
}

func TestAccountsListTheSwitcherWithTheCurrentOneMarked(t *testing.T) {
	tests := []struct {
		name     string
		config   map[string]any
		selected string
	}{
		{"no config is the first account", nil, "0"},
		{"a number from the JSON store", map[string]any{"accountIndex": float64(1)}, "1"},
		{"a brand account", map[string]any{"accountIndex": 0, "accountPage": "100000000000000000099"}, "0:100000000000000000099"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := switcherSource(t, tt.config)
			got, err := s.Accounts(t.Context())
			require.NoError(t, err)
			require.Len(t, got, 3, "the person, their brand account and the second Google account")
			var marked []string
			for _, a := range got {
				if a.Selected {
					marked = append(marked, a.ID)
				}
			}
			assert.Equal(t, []string{tt.selected}, marked)
		})
	}
}

func TestAccountChoicesCarryWhatTheLibraryStores(t *testing.T) {
	st := testenv.NewSteps(t)
	s, _ := switcherSource(t, nil)

	st.Step("the person and their brand account can be chosen")
	got, err := s.Accounts(t.Context())
	require.NoError(st, err)

	assert.Equal(st, source.AccountChoice{ID: "0", Name: "Test Account", Handle: "@testaccount", Email: "test.account@example.com",
		Photo: "https://lh3.googleusercontent.com/fixture-c", Selected: true, Key: "g100000000000000000010:",
		Config: map[string]any{"accountIndex": 0, "accountKey": "g100000000000000000010:", "accountPage": nil, "username": "@testaccount", "account": "Test Account"}}, got[0])
	assert.Equal(st, source.AccountChoice{ID: "0:100000000000000000099", Name: "Test Brand", Handle: "@testbrand", Brand: true,
		Key: "g100000000000000000010:100000000000000000099", Photo: "https://lh3.googleusercontent.com/fixture-d",
		Config: map[string]any{"accountIndex": 0, "accountKey": "g100000000000000000010:100000000000000000099", "accountPage": "100000000000000000099", "username": "@testbrand", "account": "Test Brand"}}, got[1])

	st.Step("a second account of the same name shows its own email")
	got, err = s.Accounts(t.Context())
	require.NoError(st, err)
	assert.Equal(st, "1", got[2].ID)
	assert.Equal(st, "second.person@example.com", got[2].Email)
	assert.Equal(st, "@samename", got[2].Config["username"])
}

// A stored account that is out of range falls back to the first.
func TestRequestsActAsTheStoredAccount(t *testing.T) {
	for _, tc := range []struct {
		name       string
		config     map[string]any
		user, page string
	}{
		{"a stored brand account", map[string]any{"accountIndex": float64(1), "accountPage": "100000000000000000099"}, "1", "100000000000000000099"},
		{"a negative index", map[string]any{"accountIndex": float64(-1)}, "0", ""},
		{"an index past the end", map[string]any{"accountIndex": float64(99)}, "0", ""},
		{"an index of the wrong type", map[string]any{"accountIndex": "1"}, "0", ""},
		{"a page id that is none", map[string]any{"accountPage": "bad id"}, "0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, last := switcherSource(t, tc.config)
			_, err := s.Ping(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.user, last.Header.Get("X-Goog-AuthUser"))
			assert.Equal(t, tc.page, last.Header.Get("X-Goog-PageId"))
		})
	}
}

// A library without an account has no accounts, and asking isn't a refusal.
func TestALibraryWithoutAnAccountListsNone(t *testing.T) {
	s, last := switcherSource(t, map[string]any{source.ConfigAnonymous: true})
	_, err := s.Accounts(t.Context())
	require.ErrorIs(t, err, errNoAccounts)
	assert.False(t, s.SignInRefused())
	assert.Empty(t, last.URL)
}

// The browser's sign-in order moves the index of an account; a library that
// stored the account's id still acts as that person, and one that only has an
// index and a username doesn't take whoever sits at that index now.
func TestTheStoredAccountIsFoundByItsIDWhenTheIndexMoved(t *testing.T) {
	first, _ := switcherSource(t, nil)
	all, err := first.Accounts(t.Context())
	require.NoError(t, err)
	second := all[2]
	require.Equal(t, "1", second.ID)

	selected := func(config map[string]any) []string {
		s, _ := switcherSource(t, config)
		got, err := s.Accounts(t.Context())
		require.NoError(t, err)
		var ids []string
		for _, a := range got {
			if a.Selected {
				ids = append(ids, a.ID)
			}
		}
		return ids
	}
	assert.Equal(t, []string{"1"}, selected(map[string]any{"accountIndex": 0, "accountKey": second.Config["accountKey"], "username": "old"}),
		"the id wins over a stale index")
	assert.Empty(t, selected(map[string]any{"accountIndex": 0, "username": "somebody-else"}),
		"without an id, the username has to agree with the index")
	assert.Equal(t, []string{"0"}, selected(map[string]any{"accountIndex": 0, "username": "@testaccount"}))

	same := first.SameAccount
	assert.True(t, same(map[string]any{"accountIndex": 0, "accountKey": "k"}, map[string]any{"accountIndex": 1, "accountKey": "k"}), "moved, not another person")
	assert.False(t, same(map[string]any{"accountIndex": 0, "accountKey": "k"}, map[string]any{"accountIndex": 0, "accountKey": "j"}))
	assert.True(t, same(map[string]any{"accountIndex": 1}, map[string]any{"accountIndex": 1, "accountKey": "k"}), "an old library without an id compares by index")
}
