package innertube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccountsReadAPersonAndTheirBrandAccount(t *testing.T) {
	data := fixtureBytes(t, "accounts-list.json")
	var path string
	var body map[string]any
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write(data)
	}), Options{})

	got, err := c.Accounts(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "/youtubei/v1/account/accounts_list", path)
	assert.NotContains(t, body, "requestType", "the switcher's request type makes the service list nothing")
	assert.NotContains(t, body, "callCircumstance")
	require.Len(t, got, 2)
	// The header's email belongs to the person, not to the brand account.
	assert.Equal(t, AccountChoice{Identity: Identity{}, Name: "Test Account", Handle: "@testaccount", Email: "test.account@example.com",
		Photo: "https://lh3.googleusercontent.com/fixture-c", gaia: "100000000000000000010"}, got[0])
	assert.Equal(t, AccountChoice{Identity: Identity{PageID: "100000000000000000099"}, Name: "Test Brand", Handle: "@testbrand",
		Photo: "https://lh3.googleusercontent.com/fixture-d", gaia: "100000000000000000010"}, got[1])
}

func TestAccountsListsOnlyEntriesThatNameAnAccount(t *testing.T) {
	t.Run("an item without a name or a usable token is left out", func(t *testing.T) {
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"1"}]}]},"a":{"accountItem":{"accountByline":{"simpleText":"x@example.com"}}},"b":{"accountItem":{"accountName":{"simpleText":"Ok"},"serviceEndpoint":{"selectActiveIdentityEndpoint":{"supportedTokens":[{"pageIdToken":{"pageId":"bad id!"}},{"accountSigninToken":{"signinUrl":"/signin?authuser=99"}}]}}}}}`))
		}), Options{})
		got, err := c.Accounts(context.Background())
		require.NoError(t, err)
		// A page id with odd characters and an out-of-range index are ignored,
		// which leaves an entry that names no account.
		assert.Empty(t, got)
	})
	// An entry without its own index or page id counts only when it is the account the request acted as.
	t.Run("an account is listed once, and one without an index only when current", func(t *testing.T) {
		item := func(name, user string, selected bool) string {
			token := ""
			if user != "" {
				token = `{"accountSigninToken":{"signinUrl":"/signin?authuser=` + user + `"}}`
			}
			return `{"accountItem":{"accountName":{"simpleText":"` + name + `"},"isSelected":` + strconv.FormatBool(selected) +
				`,"serviceEndpoint":{"selectActiveIdentityEndpoint":{"supportedTokens":[` + token + `]}}}}`
		}
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"1"}]}]},"l":[` +
				item("Unknown", "", false) + `,` + item("Current", "", true) + `,` + item("Second", "1", false) + `,` + item("Second again", "1", false) + `]}`))
		}), Options{})
		got, err := c.Accounts(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []AccountChoice{{Name: "Current"}, {Identity: Identity{AuthUser: 1}, Name: "Second"}}, got)
	})
}

func TestIdentityIsSentOnEveryRequestAndNoPageWithoutAPageID(t *testing.T) {
	t.Run("a brand account sends its index and page", func(t *testing.T) {
		var got *http.Request
		var body map[string]any
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(loggedIn))
		}), Options{Identity: Identity{AuthUser: 2, PageID: "123"}})

		_, err := c.Browse(context.Background(), "FEmusic_liked_videos", "")
		require.NoError(t, err)

		assert.Equal(t, "2", got.Header.Get("X-Goog-AuthUser"))
		assert.Equal(t, "123", got.Header.Get("X-Goog-PageId"))
		assert.Equal(t, "123", Node{body}.Get("context", "user", "onBehalfOfUser").Str())
	})
	t.Run("without a page id no page is named", func(t *testing.T) {
		var got *http.Request
		var body map[string]any
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(loggedIn))
		}), Options{})
		_, err := c.Browse(context.Background(), "FEmusic_home", "")
		require.NoError(t, err)
		assert.Empty(t, got.Header.Values("X-Goog-PageId"))
		assert.False(t, Node{body}.Get("context", "user").Get("onBehalfOfUser").Has())
	})
}

func fixtureBytes(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../testdata/" + name)
	require.NoError(t, err)
	return data
}

func TestAccountsAskEachAuthUserUntilThereIsNothingNew(t *testing.T) {
	// Each AuthUser answers for its own account only; two accounts of one name are told apart by their emails.
	t.Run("until one is logged out", func(t *testing.T) {
		var asked []string
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := r.Header.Get("X-Goog-AuthUser")
			asked = append(asked, user)
			switch user {
			case "0", "1":
				_, _ = w.Write(fixtureBytes(t, "accounts-list-user"+user+".json"))
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		}), Options{})

		got, err := c.Accounts(context.Background())
		require.NoError(t, err)

		assert.Equal(t, []string{"0", "1", "2"}, asked)
		require.Len(t, got, 2)
		assert.Equal(t, "Same Name", got[0].Name)
		assert.Equal(t, "Same Name", got[1].Name)
		assert.Equal(t, Identity{AuthUser: 0}, got[0].Identity)
		assert.Equal(t, "first.person@example.com", got[0].Email)
		assert.Empty(t, got[0].Handle)
		assert.Equal(t, Identity{AuthUser: 1}, got[1].Identity)
		assert.Equal(t, "second.person@example.com", got[1].Email)
		assert.Equal(t, "@samename", got[1].Handle)
	})
	// The index of the request stands in when an item names none.
	t.Run("an item without a sign-in address takes the index asked", func(t *testing.T) {
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Goog-AuthUser") != "0" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			data := strings.ReplaceAll(string(fixtureBytes(t, "accounts-list-user0.json")), "authuser=0", "x=0")
			_, _ = w.Write([]byte(data))
		}), Options{})
		got, err := c.Accounts(context.Background())
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, Identity{}, got[0].Identity)
	})
	// A service that answers every index with the first account lists it once.
	t.Run("until an answer repeats the first", func(t *testing.T) {
		var asked int
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			user := r.Header.Get("X-Goog-AuthUser")
			data := strings.ReplaceAll(string(fixtureBytes(t, "accounts-list-user0.json")), "authuser=0", "authuser="+user)
			_, _ = w.Write([]byte(data))
		}), Options{})

		got, err := c.Accounts(context.Background())
		require.NoError(t, err)
		assert.Len(t, got, 1, "the same Google account id is one account")
		assert.Equal(t, 2, asked, "the second answer has nothing new")
	})
}

func TestAccountsTellASignedOutSessionFromAReplyWithoutAFlag(t *testing.T) {
	var tree map[string]any
	require.NoError(t, json.Unmarshal(fixtureBytes(t, "accounts-list-user0.json"), &tree))
	delete(tree, "responseContext")
	bare, err := json.Marshal(tree)
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		status  int
		body    []byte
		want    int
		wantErr error
		noLogin bool // the client has no cookies, so nothing may be asked
	}{
		{"the first index is refused", http.StatusUnauthorized, nil, 0, ErrSignedOut, false},
		{"the reply says logged out", http.StatusOK, []byte(loggedOut), 0, ErrSignedOut, false},
		// The switcher's reply may carry no login flag.
		{"a reply without a login flag", http.StatusOK, bare, 1, nil, false},
		{"no session at all", http.StatusOK, bare, 0, ErrSignedOut, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			})
			c := testClient(t, h, Options{})
			if tc.noLogin {
				srv := httptest.NewServer(h)
				t.Cleanup(srv.Close)
				c, err = New(Options{Base: srv.URL})
				require.NoError(t, err)
			}
			got, err := c.Accounts(context.Background())
			assert.ErrorIs(t, err, tc.wantErr)
			assert.Len(t, got, tc.want)
			if tc.noLogin {
				assert.Zero(t, hits.Load())
			}
		})
	}
}

func TestAccountShapeHoldsNoTextAndNamesASignedOutIndex(t *testing.T) {
	t.Run("the shape holds no text of the account", func(t *testing.T) {
		data := fixtureBytes(t, "accounts-list.json")
		var users []string
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			users = append(users, r.Header.Get("X-Goog-AuthUser"))
			_, _ = w.Write(data)
		}), Options{})

		text, ok := c.AccountShape(context.Background(), 1)

		assert.True(t, ok)
		assert.Equal(t, []string{"1"}, users)
		assert.Contains(t, text, "accountItem=2")
		assert.Contains(t, text, "googleAccountHeaderRenderer=1")
		assert.Contains(t, text, "logged_in: 1")
		assert.Contains(t, text, "accountByline: {")
		assert.Contains(t, text, "<email>")
		assert.Contains(t, text, "<url authuser=0>")
		assert.Contains(t, text, "pageId: <pageid>")
		for _, leak := range []string{"Test Account", "Test Brand", "example.com", "testaccount", "100000000000000000010", "100000000000000000099", "googleusercontent", "fixture-"} {
			assert.NotContains(t, text, leak)
		}
	})
	t.Run("a signed-out index says so", func(t *testing.T) {
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), Options{})
		text, ok := c.AccountShape(context.Background(), 2)
		assert.False(t, ok)
		assert.Contains(t, text, "signed out")
	})
}
