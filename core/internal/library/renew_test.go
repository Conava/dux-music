package library

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/source"
)

// renewSource accepts SID=me and SID=me2 (account @me) and SID=other (another account); the rest is refused.
type renewSource struct {
	fakeServer
	cookies string
}

func (s renewSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", Required: []string{"SID"}}
}

func (s renewSource) Ping(context.Context) (source.ServerInfo, error) {
	switch s.cookies {
	case "SID=me", "SID=me2":
		return source.ServerInfo{Account: "Me", AccountID: "@me"}, nil
	case "SID=other":
		return source.ServerInfo{Account: "Other", AccountID: "@other"}, nil
	}
	return source.ServerInfo{}, source.ErrSignInNeeded
}

// A refused session is taken again from its browser once, and only for the same account.
func TestARefusedSessionIsRenewedFromItsBrowser(t *testing.T) {
	for name, tc := range map[string]struct {
		profile string // the remembered browser profile
		browser string // what the profile holds; "" fails the read
		stored  string // the session after the check
		code    string
	}{
		"a new session of the account":  {profile: "firefox:a", browser: "SID=me2", stored: "SID=me2"},
		"the refused session":           {profile: "firefox:a", browser: "SID=stale", stored: "SID=stale", code: CodeSignInExpired},
		"another account":               {profile: "firefox:a", browser: "SID=other", stored: "SID=stale", code: CodeSignInExpired},
		"a session the service refuses": {profile: "firefox:a", browser: "SID=gone", stored: "SID=stale", code: CodeSignInExpired},
		"an unreadable browser":         {profile: "firefox:a", stored: "SID=stale", code: CodeSignInExpired},
		"pasted cookies":                {browser: "SID=me2", stored: "SID=stale", code: CodeSignInExpired},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
			require.NoError(t, err)
			t.Cleanup(func() { store.Close() })
			config := map[string]any{"username": "@me"}
			if tc.profile != "" {
				config[source.ConfigBrowserProfile] = tc.profile
			}
			require.NoError(t, store.AddLibrary(ctx, source.Library{ID: "yt", Kind: "fake", Name: "Music", Enabled: true, Config: config}))
			secrets := &memSecrets{}
			require.NoError(t, secrets.Set("yt", source.SecretCookies, "SID=stale"))
			ping := make(chan struct{})
			close(ping)
			m := NewManager(store, source.Registry{"fake": func(l source.Library, env source.Env) (source.Source, error) {
				cookies, _ := env.Secrets.Get(l.ID, source.SecretCookies)
				return &renewSource{fakeServer{lib: l, ping: ping}, cookies}, nil
			}}, source.Env{Secrets: secrets})
			t.Cleanup(m.Close)
			var reads atomic.Int32
			m.SetSessionReader(func(_ context.Context, profile string, _ source.SessionSpec) (string, error) {
				reads.Add(1)
				assert.Equal(t, tc.profile, profile)
				if tc.browser == "" {
					return "", errors.New("unreadable")
				}
				return tc.browser, nil
			})
			require.NoError(t, m.Load(ctx))
			m.Recheck(ctx)

			infos, err := m.List(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.code, infos[0].ErrorCode)
			stored, _ := secrets.Get("yt", source.SecretCookies)
			assert.Equal(t, tc.stored, stored)
			read := map[bool]int32{true: 1, false: 0}[tc.profile != ""]
			assert.Equal(t, read, reads.Load())

			m.RecheckNetwork(ctx)
			_, _ = m.Get("yt")
			assert.Equal(t, read, reads.Load(), "a network change or a use doesn't read the browser again")
		})
	}
}
