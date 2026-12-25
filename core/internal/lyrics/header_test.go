package lyrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// LyricsPlus names the song in the first line or two of some lyrics. Those go;
// everything that could be sung stays.
func TestTheSongsNameBeforeTheLyricsGoes(t *testing.T) {
	const title, artist = "Saturday Night’s Alright for Fighting", "Elton John"
	sung := []string{"It's getting late have you seen my mates", "Ma tell me when the boys get here"}
	tests := []struct {
		name          string
		title, artist string
		source        duxlyrics.Provider
		head          []string
		cut           bool
	}{
		{name: "as sent", head: []string{"Saturday Night's Alright For Fighting (2014 Remaster) - Elton John (艾尔顿·约翰)"}, cut: true},
		{name: "artist first", head: []string{"Elton John - Saturday Night's Alright for Fighting"}, cut: true},
		{name: "a line each", head: []string{"Saturday Night's Alright (for Fighting)", "Elton John"}, title: "Saturday Night's Alright (for Fighting)", cut: true},
		{name: "a dash in the title", title: "Song - Part 2", head: []string{"Song - Part 2 - Elton John"}, cut: true},
		{name: "the title alone", head: []string{"Saturday Night's Alright for Fighting"}},
		{name: "the artist alone", head: []string{"Elton John"}},
		{name: "the title twice", head: []string{"Saturday Night's Alright for Fighting", "Saturday Night's Alright for Fighting"}},
		{name: "a band singing its name", title: "Iron Maiden", artist: "Iron Maiden", head: []string{"Iron Maiden", "Iron Maiden"}},
		{name: "another artist", head: []string{"Saturday Night's Alright for Fighting - The Who"}},
		{name: "more than the names", head: []string{"Saturday Night's Alright for Fighting - Elton John wrote this"}},
		{name: "not at the start", head: []string{"Well", "Saturday Night's Alright for Fighting - Elton John"}},
		{name: "no artist known", artist: " ", head: []string{"Saturday Night's Alright for Fighting - "}},
		{name: "another source", source: duxlyrics.LRCLIB, head: []string{"Saturday Night's Alright for Fighting - Elton John"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.title == "" {
				tt.title = title
			}
			if tt.artist == "" {
				tt.artist = artist
			}
			if tt.source == "" {
				tt.source = duxlyrics.LyricsPlus
			}
			all := append(append([]string{}, tt.head...), sung...)
			res := &duxlyrics.Result{Found: true, Source: tt.source}
			res.Plain = strings.Join(all, "\n")
			for i, text := range all {
				res.Synced = append(res.Synced, duxlyrics.Line{Start: duxlyrics.Seconds(i), Text: text})
			}
			got := withoutHeader(res, tt.title, tt.artist)
			want := all
			if tt.cut {
				want = sung
			}
			var texts []string
			for _, l := range got.Synced {
				texts = append(texts, l.Text)
			}
			assert.Equal(t, want, texts)
			assert.Equal(t, strings.Join(want, "\n"), got.Plain)
			assert.Len(t, res.Synced, len(all), "the answer itself is untouched")
		})
	}
}

// What is shown for a track has the header gone, from the sources as from a
// match kept from before.
func TestAFoundTrackShowsNoHeader(t *testing.T) {
	p := newPlayer(t, t.TempDir(), t.TempDir())
	raw := byWords(duxlyrics.LyricsPlus, p.starts)
	raw.Synced = append([]duxlyrics.Line{{Text: "t - a"}}, raw.Synced...)
	req := duxlyrics.Request{Title: "t", Artist: "a", CacheOnly: true, Providers: []duxlyrics.Provider{duxlyrics.LyricsPlus}}
	path := filepath.Join(p.cacheDir(), cacheEntry(duxlyrics.LyricsPlus, req))
	data, err := json.Marshal(map[string]any{"v": 7, "fetched": time.Now().Unix(), "source": raw.Source, "synced": raw.Synced})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, data, 0o600))

	res, _, err := find(context.Background(), p.client, req, "", false)
	require.NoError(t, err)
	require.True(t, res.Found)
	assert.Len(t, res.Synced, len(raw.Synced)-1)

	p.cfg.AudioTiming = func() bool { return true }
	p.writeFit(p.matchedName(p.track), matched{Result: raw, Auto: &Auto{}})
	m, ok := p.matchedFor(p.track)
	require.True(t, ok)
	assert.Len(t, m.Result.Synced, len(raw.Synced)-1)
}
