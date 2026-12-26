package transfer

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/source"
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
		items  []Ref
		tracks []source.Ref
		fails  bool
	}{
		{name: "nothing asked", params: map[string]any{}, items: []Ref{}},
		{name: "a playlist of this device and a track", params: map[string]any{"items": []any{item("", source.ItemPlaylist, "p")}, "tracks": "l:1"},
			items: []Ref{{"", source.ItemPlaylist, "p"}}, tracks: []source.Ref{{Library: "l", ID: "1"}}},
		{name: "items that are no list", params: map[string]any{"items": "all"}, fails: true},
		{name: "a track without a library", params: map[string]any{"tracks": "1"}, fails: true},
		{name: "too many items", params: items(many...), fails: true},
		{name: "an item that is no object", params: items("l:1"), fails: true},
		{name: "an unknown kind", params: items(item("l", "everything", "x")), fails: true},
		{name: "no id", params: items(item("l", source.ItemAlbum, "")), fails: true},
		{name: "a control character in the id", params: items(item("l", source.ItemAlbum, "a\nb")), fails: true},
		{name: "an endless id", params: items(item("l", source.ItemAlbum, strings.Repeat("x", maxID+1))), fails: true},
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

func TestAnItemIsAsFarAsItsTracks(t *testing.T) {
	ref := Ref{"l", source.ItemAlbum, "A"}
	track := func(state, code string) Track { return Track{State: state, Code: code} }
	for _, c := range []struct {
		name   string
		tracks []Track
		want   Item
	}{
		{"all there or left out", []Track{track(Done, ""), track(Skipped, "big"), track(Skipped, "age"), track(Skipped, "big")},
			Item{State: Done, Done: 1, Total: 4, Skipped: []Skip{{"big", 2}, {"age", 1}}}},
		{"waiting gives the first reason", []Track{track(Pending, "offline"), track(Pending, "metered")},
			Item{State: Waiting, Code: "offline", Total: 2}},
		{"one that can go on makes it active", []Track{track(Pending, "offline"), track(Pending, ""), track(Pending, "metered")},
			Item{State: Active, Total: 3}},
		{"a running one too", []Track{track(Active, ""), track(Pending, "offline")}, Item{State: Active, Total: 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Item{Ref: ref, State: Idle, Total: len(c.tracks)}
			for _, tr := range c.tracks {
				got.Add(tr)
			}
			got.Settle()
			c.want.Ref = ref
			assert.Equal(t, c.want, got)
		})
	}
}
