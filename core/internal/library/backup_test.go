package library

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/source"
)

func TestOtherData(t *testing.T) {
	yt := func(c map[string]any) source.Library { return source.Library{Kind: "ytmusic", Config: c} }
	server := func(url, user string) source.Library {
		return source.Library{Kind: "subsonic", Config: map[string]any{"url": url, "username": user}}
	}
	for name, c := range map[string]struct {
		a, b  source.Library
		other bool
	}{
		"index 0 written later":    {yt(map[string]any{"username": "me", "accountIndex": 0.0, "accountPage": ""}), yt(map[string]any{"username": "me"}), false},
		"username learned later":   {yt(map[string]any{"username": "@me", "accountKey": "k"}), yt(map[string]any{"accountKey": "k"}), false},
		"handle changed, same key": {yt(map[string]any{"username": "@new", "accountKey": "k"}), yt(map[string]any{"username": "@old", "accountKey": "k", "accountIndex": 1.0}), false},
		"another key":              {yt(map[string]any{"accountKey": "k"}), yt(map[string]any{"accountKey": "l"}), true},
		"another index":            {yt(map[string]any{}), yt(map[string]any{"accountIndex": 1.0}), true},
		"slash at the end":         {server("https://m.example", "me"), server("https://m.example/", "me"), false},
		"another user":             {server("https://m.example", "me"), server("https://m.example", "her"), true},
		"a key, then a user":       {server("https://m.example", ""), server("https://m.example", "her"), true},
		"a user, then a key":       {server("https://m.example", "her"), server("https://m.example", ""), true},
		"a key on both":            {server("https://m.example", ""), server("https://m.example", ""), false},
		"another server":           {server("https://m.example", "me"), server("https://n.example", "me"), true},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, c.other, OtherData(c.a, c.b)) })
	}
}
