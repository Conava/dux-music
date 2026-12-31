package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// copySource is a library whose streams are the URLs it is given.
type copySource struct {
	lib  source.Library
	urls map[string]string
	errs map[string]error
}

func (s copySource) Library() source.Library                             { return s.lib }
func (s copySource) Track(context.Context, string) (source.Track, error) { return source.Track{}, nil }
func (s copySource) Close() error                                        { return nil }
func (s copySource) StreamURL(_ context.Context, id string) (string, error) {
	if err := s.errs[id]; err != nil {
		return "", err
	}
	if u, ok := s.urls[id]; ok {
		return u, nil
	}
	return "https://" + s.lib.ID + "/" + id, nil
}

type copyServer struct{ copySource }

func (copyServer) Ping(context.Context) (source.ServerInfo, error) { return source.ServerInfo{}, nil }

type copyStream struct{ copyServer }

func (copyStream) StreamsWait() time.Duration { return 0 }

type copyRig struct {
	t     *testing.T
	m     *Manager
	store *Store
	files map[string]string
	urls  map[string]string
	errs  map[string]error
	dir   string
}

// newCopyRig has a folder "disk", a server "home" and a streaming service "yt".
func newCopyRig(t *testing.T) *copyRig {
	ctx := context.Background()
	store, err := Open(ctx, dbPath(t))
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	rig := &copyRig{t: t, store: store, files: map[string]string{}, urls: map[string]string{}, errs: map[string]error{}, dir: t.TempDir()}
	for _, id := range []string{"disk", "home", "yt"} {
		require.NoError(t, store.AddLibrary(ctx, source.Library{ID: id, Kind: id, Name: id, Enabled: true}))
	}
	rig.m = NewManager(store, source.Registry{
		"disk": func(l source.Library, _ source.Env) (source.Source, error) {
			return copySource{lib: l, urls: rig.files}, nil
		},
		"home": func(l source.Library, _ source.Env) (source.Source, error) {
			return &copyServer{copySource{l, rig.urls, rig.errs}}, nil
		},
		"yt": func(l source.Library, _ source.Env) (source.Source, error) {
			return &copyStream{copyServer{copySource{l, nil, rig.errs}}}, nil
		},
	}, source.Env{})
	t.Cleanup(rig.m.Close)
	require.NoError(t, rig.m.Load(ctx))
	rig.m.awaitAll(ctx)
	return rig
}

// add indexes a song in lib; on "disk" it also has a file.
func (r *copyRig) add(lib string, t source.Track) source.Track {
	ctx := context.Background()
	t.Library = lib
	if t.Artists == nil {
		t.Artists = []source.ArtistRef{{ID: "ar-" + t.Artist, Name: t.Artist}}
	}
	if lib != "disk" {
		require.NoError(r.t, r.store.AddServerTrack(ctx, lib, t))
		return t
	}
	path := filepath.Join(r.dir, t.ID)
	require.NoError(r.t, os.WriteFile(path, []byte("x"), 0o600))
	r.files[t.ID] = path
	b, err := r.store.Begin(ctx, lib, 1)
	require.NoError(r.t, err)
	require.NoError(r.t, b.PutTrack(ctx, IndexedTrack{Track: t, Path: path, MTime: 1}, ""))
	require.NoError(r.t, b.Commit())
	return t
}

// plays is the library the entry's stream comes from.
func (r *copyRig) plays(entry source.Track) string {
	ctx := player.WithEntry(context.Background(), entry)
	st, err := r.m.Stream(ctx, entry.Ref())
	require.NoError(r.t, err)
	if st.Copy != nil {
		return st.Copy.Library
	}
	return entry.Library
}

func heard(id, format string, bitrate int) source.Track {
	return source.Track{ID: id, Title: "Lantern Season", Artist: "Paper Lanterns", Album: "Lantern Season", Duration: 187, Format: format, Bitrate: bitrate}
}

// streamed is the song as YouTube Music names it, in no index.
func streamed() source.Track {
	return source.Track{Library: "yt", ID: "v1", Title: "Lantern Season (Official Audio)", Artist: "Paper Lanterns", Duration: 188}
}

// Which copy of a song plays when several libraries hold it.
func TestWhichCopyIsPlayed(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"the best copy", func(t *testing.T) {
			type have struct {
				lib     string
				format  string
				bitrate int
			}
			tests := []struct {
				name      string
				entry     string
				have      []have
				preferred string
				pick      string
				gone      bool
				want      string
			}{
				{name: "nothing else", entry: "yt", want: "yt"},
				{name: "a file before the stream", entry: "yt", have: []have{{"disk", "MP3", 128}}, want: "disk"},
				{name: "a server before the stream", entry: "yt", have: []have{{"home", "MP3", 320}}, want: "home"},
				{name: "a file before a server, lossless or not", entry: "yt", have: []have{{"disk", "MP3", 128}, {"home", "FLAC", 1000}}, want: "disk"},
				{name: "the server's file before the server's own copy", entry: "home", have: []have{{"home", "FLAC", 900}, {"disk", "MP3", 128}}, want: "disk"},
				{name: "the file that is gone", entry: "yt", have: []have{{"disk", "FLAC", 900}}, gone: true, want: "yt"},
				{name: "the preferred library", entry: "yt", have: []have{{"disk", "FLAC", 900}, {"home", "MP3", 320}}, preferred: "home", want: "home"},
				{name: "the preferred library is the entry's own", entry: "yt", have: []have{{"disk", "FLAC", 900}}, preferred: "yt", want: "yt"},
				{name: "the preferred library lacks the song", entry: "yt", have: []have{{"disk", "FLAC", 900}}, preferred: "home", want: "disk"},
				{name: "a choice beats the preference", entry: "yt", have: []have{{"disk", "FLAC", 900}, {"home", "MP3", 320}}, preferred: "disk", pick: "home", want: "home"},
				{name: "the stream chosen over a file", entry: "yt", have: []have{{"disk", "FLAC", 900}}, pick: "yt", want: "yt"},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					rig := newCopyRig(t)
					entry := streamed()
					for _, h := range tt.have {
						added := rig.add(h.lib, heard(h.lib+"1", h.format, h.bitrate))
						if h.lib == tt.entry {
							entry = added
						}
					}
					rig.m.SetPreferred(tt.preferred)
					if tt.pick != "" {
						require.NoError(t, rig.m.PickCopy(context.Background(), entry, tt.pick))
					}
					if tt.gone {
						require.NoError(t, os.Remove(rig.files["disk1"]))
					}
					assert.Equal(t, tt.want, rig.plays(entry))
					assert.Equal(t, tt.want != tt.entry, rig.m.PlaysCopy(context.Background(), entry), "downloaded ahead only for its own stream")
				})
			}
		}},
		{"a near match is another song", func(t *testing.T) {
			for name, change := range map[string]func(*source.Track){
				"live":           func(t *source.Track) { t.Title = "Lantern Season (Live)" },
				"live on album":  func(t *source.Track) { t.Album = "Lantern Season (Live)" },
				"remix":          func(t *source.Track) { t.Title = "Lantern Season (Night Remix)" },
				"20 s longer":    func(t *source.Track) { t.Duration = 207 },
				"no length":      func(t *source.Track) { t.Duration = 0 },
				"another artist": func(t *source.Track) { t.Artist = "Juno Vale" },
			} {
				t.Run(name, func(t *testing.T) {
					rig := newCopyRig(t)
					s := heard("disk1", "FLAC", 900)
					change(&s)
					rig.add("disk", s)
					assert.Equal(t, "yt", rig.plays(streamed()))
				})
			}
		}},
		// The queue names artists as a list or as one string; both find the file.
		{"every way of naming artists", func(t *testing.T) {
			rig := newCopyRig(t)
			s := heard("disk1", "FLAC", 900)
			s.Artist = "Earth, Wind & Fire"
			rig.add("disk", s)
			q := streamed()
			q.Artist = "Earth, Wind & Fire"
			assert.Equal(t, "disk", rig.plays(q))
			q.Artists = []source.ArtistRef{{Name: "Earth, Wind & Fire"}, {Name: "The Emotions"}}
			q.Artist = "Earth, Wind & Fire, The Emotions"
			assert.Equal(t, "disk", rig.plays(q))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A copy that fails is set aside, and another stands in where one can.
func TestACopyThatCantPlay(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(t *testing.T)
	}{
		// A copy that failed is left alone, and a changed preference forgets the choices.
		{"failed copies and forgotten choices", func(t *testing.T) {
			ctx := context.Background()
			rig := newCopyRig(t)
			local := rig.add("disk", heard("disk1", "FLAC", 900))
			entry := streamed()
			require.NoError(t, rig.m.PickCopy(ctx, entry, "yt"))
			assert.Equal(t, "yt", rig.plays(entry))
			assert.Equal(t, "disk", rig.plays(local), "the choice doesn't move an entry that is not in its group")
			require.NoError(t, rig.m.ForgetPicks(ctx))
			assert.Equal(t, "disk", rig.plays(entry))

			rig.m.CopyFailed(local.Ref())
			assert.Equal(t, "yt", rig.plays(entry))
		}},
		// A song whose own library can't play goes on from a copy, whatever was chosen.
		{"a copy stands in", func(t *testing.T) {
			for name, stop := range map[string]func(*Manager){
				"server down":          func(m *Manager) { m.down["yt"] = true },
				"server being checked": func(m *Manager) { m.suspect["yt"] = true },
				"rate limited":         func(m *Manager) { m.held["yt"] = &streamHold{until: time.Now().Add(time.Hour)} },
			} {
				t.Run(name, func(t *testing.T) {
					rig := newCopyRig(t)
					rig.add("disk", heard("disk1", "FLAC", 900))
					entry := streamed()
					other := streamed()
					other.ID, other.Title = "v2", "Nowhere Else"
					require.NoError(t, rig.m.PickCopy(context.Background(), entry, "yt"))
					assert.False(t, rig.m.StandsIn(entry), "its own library plays it")

					rig.m.mu.Lock()
					stop(rig.m)
					rig.m.mu.Unlock()
					rig.m.changes.Add(1)

					assert.True(t, rig.m.StandsIn(entry))
					assert.Equal(t, "disk", rig.plays(entry))
					assert.False(t, rig.m.StandsIn(other), "nothing stands in for it")
					rig.m.mu.Lock()
					rig.m.down["disk"] = true
					rig.m.mu.Unlock()
					rig.m.changes.Add(1)
					assert.False(t, rig.m.StandsIn(entry), "a copy whose library is down")
					rig.m.mu.Lock()
					delete(rig.m.down, "disk")
					rig.m.mu.Unlock()
					rig.m.changes.Add(1)
					rig.m.CopyFailed(source.Ref{Library: "disk", ID: "disk1"})
					assert.False(t, rig.m.StandsIn(entry), "the copy can't play either")
				})
			}
		}},
		// A copy is banned only when it can't be opened, and a cast device gets none it
		// can't open while the song's own stream would do.
		{"when a copy's stream fails", func(t *testing.T) {
			for name, tt := range map[string]struct {
				url          string
				err          error
				cast, banned bool
				want         string
			}{
				"limited":                 {err: source.ErrRateLimited, want: "yt"},
				"no connection":           {err: source.ErrNoConnection, want: "yt"},
				"relayed only, on a cast": {err: source.ErrNotForReceiver, cast: true, want: "yt"},
				"unknown to the server":   {err: source.ErrNotFound, banned: true, want: "yt"},
				"public http on a cast":   {url: "http://music.example.com/s", cast: true, want: "yt"},
				"public http played here": {url: "http://music.example.com/s", want: "home"},
				"home network on a cast":  {url: "http://192.168.1.5/s", cast: true, want: "home"},
			} {
				t.Run(name, func(t *testing.T) {
					rig := newCopyRig(t)
					rig.add("home", heard("home1", "FLAC", 900))
					rig.urls["home1"], rig.errs["home1"] = tt.url, tt.err
					if tt.url == "" {
						delete(rig.urls, "home1")
					}
					entry := streamed()
					ctx := player.WithEntry(context.Background(), entry)
					if tt.cast {
						ctx = source.ForReceiver(ctx)
					}
					st, err := rig.m.Stream(ctx, entry.Ref())
					require.NoError(t, err)
					got := "yt"
					if st.Copy != nil {
						got = st.Copy.Library
					}
					assert.Equal(t, tt.want, got)
					assert.Equal(t, tt.banned, rig.m.badCopy[source.Ref{Library: "home", ID: "home1"}])
					assert.Equal(t, tt.err == source.ErrNoConnection, rig.m.copyHolds["home"] != nil, "left out for a while")
				})
			}
		}},
		// A server that didn't deliver is left out for a while, not for good.
		{"a server that was away", func(t *testing.T) {
			rig := newCopyRig(t)
			rig.add("home", heard("home1", "FLAC", 900))
			home := source.Ref{Library: "home", ID: "home1"}
			entry := streamed()
			hold := func() *copyHold { return rig.m.copyHolds["home"] }
			over := func(since time.Duration) {
				rig.m.mu.Lock()
				hold().until = time.Now().Add(-since)
				rig.m.mu.Unlock()
				rig.m.changes.Add(1)
			}
			require.Equal(t, "home", rig.plays(entry))
			for _, want := range []time.Duration{1, 2, 4, 8, 15, 15} {
				rig.m.CopyBroke(home)
				rig.m.CopyBroke(home) // another song of the same outage
				assert.Equal(t, want*time.Minute, hold().wait)
				assert.Equal(t, "yt", rig.plays(entry))
				over(0)
				assert.Equal(t, "home", rig.plays(entry))
			}
			over(time.Hour)
			rig.m.CopyBroke(home)
			assert.Equal(t, time.Minute, hold().wait, "a later outage starts short again")
			rig.m.NetworkChanged()
			rig.m.RecheckNetwork(context.Background())
			assert.Equal(t, "home", rig.plays(entry))
			assert.Empty(t, rig.m.badCopy)
		}},
		// With neither its own library nor a copy to open, the song is passed over.
		{"no copy to open", func(t *testing.T) {
			rig := newCopyRig(t)
			rig.add("home", heard("home1", "FLAC", 900))
			rig.errs["home1"] = source.ErrNoConnection
			rig.errs["v1"] = source.ErrNoConnection
			rig.m.mu.Lock()
			rig.m.down["yt"] = true
			rig.m.mu.Unlock()
			entry := streamed()
			_, err := rig.m.Stream(player.WithEntry(context.Background(), entry), entry.Ref())
			assert.ErrorIs(t, err, player.ErrNoCopy)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
		})
	}
}

// A search through a long queue asks the index once, not for every song.
func TestStandInsAheadAnswersWithoutAnotherQuery(t *testing.T) {
	rig := newCopyRig(t)
	rig.add("disk", heard("disk1", "FLAC", 900))
	entry := streamed()
	other := entry
	other.ID, other.Title = "v2", "Ash Meadow"
	rig.m.mu.Lock()
	rig.m.down["yt"] = true
	rig.m.mu.Unlock()

	known := func(ref source.Ref, want bool) bool {
		has, ok := rig.m.standIns.get(rig.m.standInStamp(), ref)
		return ok && has == want
	}
	// What the library does at startup may throw the answers away once.
	require.Eventually(t, func() bool {
		rig.m.StandInsAhead([]source.Track{entry, other})
		return known(entry.Ref(), true) && known(other.Ref(), false)
	}, testenv.Wait, time.Millisecond)
}
