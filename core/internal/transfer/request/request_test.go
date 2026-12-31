package request

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

func TestARequestNamesOnlyWhatCanExist(t *testing.T) {
	item := func(lib, kind, id string) map[string]any {
		return map[string]any{"library": lib, "kind": kind, "id": id}
	}
	items := func(v ...any) map[string]any { return map[string]any{"items": v} }
	many := make([]any, maxAsked+1)
	for _, c := range []struct {
		name   string
		params map[string]any
		items  []transfer.Ref
		tracks []source.Ref
		fails  bool
	}{
		{name: "nothing asked", params: map[string]any{}, items: []transfer.Ref{}},
		{name: "a playlist of this device and a track", params: map[string]any{"items": []any{item("", source.ItemPlaylist, "p")}, "tracks": "l:1"},
			items: []transfer.Ref{{Library: "", Kind: source.ItemPlaylist, ID: "p"}}, tracks: []source.Ref{{Library: "l", ID: "1"}}},
		{name: "items that are no list", params: map[string]any{"items": "all"}, fails: true},
		{name: "a track without a library", params: map[string]any{"tracks": "1"}, fails: true},
		{name: "too many items", params: items(many...), fails: true},
		{name: "an item that is no object", params: items("l:1"), fails: true},
		{name: "an unknown kind", params: items(item("l", "everything", "x")), fails: true},
		{name: "no id", params: items(item("l", source.ItemAlbum, "")), fails: true},
		{name: "a control character in the id", params: items(item("l", source.ItemAlbum, "a\nb")), fails: true},
		{name: "an endless id", params: items(item("l", source.ItemAlbum, strings.Repeat("x", 513))), fails: true},
		{name: "a control character in the library", params: items(item("l\x00", source.ItemArtist, "a")), fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, tracks, err := Params(c.params)
			assert.Equal(t, c.fails, err != nil, err)
			assert.Equal(t, c.items, got)
			assert.Equal(t, c.tracks, tracks)
		})
	}
}
