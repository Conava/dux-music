package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestDiscordCoverRetries(t *testing.T) {
	for _, c := range []struct {
		name  string
		then  player.State // state after the first failure
		calls int
		image string
	}{
		{"asks again while the track plays", player.StatePlaying, 2, "https://covers.example/a.jpg"},
		{"stops when paused", player.StatePaused, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("TMPDIR", dir)
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				p := &presence{lookup: func(context.Context, source.Track, bool) (string, error) {
					if calls++; calls == 1 {
						return "", errors.New("busy")
					}
					return "https://covers.example/a.jpg", nil
				}}
				defer p.close()
				p.apply(settings.Settings{DiscordPresence: true, DiscordCover: true, ServicesSeen: true})
				track := &source.Track{Library: "l", ID: "1", Artist: "Band", Album: "Record"}
				p.status(player.Status{State: player.StatePlaying, Track: track})
				synctest.Wait()
				p.status(player.Status{State: c.then, Track: track})
				time.Sleep(2 * coverRetryWait)
				synctest.Wait()
				p.mu.Lock()
				defer p.mu.Unlock()
				assert.Equal(t, c.calls, calls)
				assert.Equal(t, c.image, p.shownImage())
				assert.Empty(t, p.looking)
			})
		})
	}
}

func TestDiscordCoverFollowsItsSource(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	synctest.Test(t, func(t *testing.T) {
		p := &presence{lookup: func(_ context.Context, tr source.Track, fromServer bool) (string, error) {
			if fromServer {
				return "https://music.example/share/img/" + tr.AlbumID, nil
			}
			return "https://covers.example/a.jpg", nil
		}}
		defer p.close()
		on := settings.Settings{DiscordPresence: true, DiscordCover: true, ServicesSeen: true}
		p.apply(on)
		p.status(player.Status{State: player.StatePlaying, Track: &source.Track{Library: "l", ID: "1", AlbumID: "al-1", Album: "Record"}})
		synctest.Wait()
		image := func() string {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.shownImage()
		}
		assert.Equal(t, "https://covers.example/a.jpg", image())

		on.DiscordCoverServer = true
		p.apply(on)
		synctest.Wait()
		assert.Equal(t, "https://music.example/share/img/al-1", image(), "switching the source looks the cover up again")

		on.DiscordCoverServer = false
		p.apply(on)
		synctest.Wait()
		assert.Equal(t, "https://covers.example/a.jpg", image())
	})
}

// The card's cover is looked up online, so it takes the confirmed notice and a
// Discord to show it to.
func TestDiscordCoverIsSentOnlyWhenItCanShow(t *testing.T) {
	for _, c := range []struct {
		name          string
		seen, running bool
		calls         int
	}{
		{"before the notice", false, true, 0},
		{"without Discord", true, false, 0},
		{"with both", true, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("TMPDIR", dir)
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				p := &presence{present: func() bool { return c.running }, lookup: func(context.Context, source.Track, bool) (string, error) {
					calls++
					return "", nil
				}}
				defer p.close()
				p.apply(settings.Settings{DiscordPresence: true, DiscordCover: true, ServicesSeen: c.seen})
				p.status(player.Status{State: player.StatePlaying, Track: &source.Track{Library: "l", ID: "1", Artist: "Band", Album: "Record"}})
				synctest.Wait()
				p.mu.Lock()
				defer p.mu.Unlock()
				assert.Equal(t, c.calls, calls)
				assert.Empty(t, p.looking)
			})
		})
	}
}

func TestDiscordCardLength(t *testing.T) {
	track := &source.Track{Library: "l", ID: "1", Duration: 200}
	for _, c := range []struct {
		name  string
		steps []any // player.Status or player.Position, in order
		want  time.Duration
	}{
		{"from the track until the player knows", []any{player.Status{State: player.StatePlaying, Track: track}}, 200 * time.Second},
		{"the player's length arrives later", []any{
			player.Status{State: player.StatePlaying, Track: track},
			player.Status{State: player.StatePlaying, Track: track, Duration: 180},
		}, 180 * time.Second},
		{"a position event corrects it", []any{
			player.Status{State: player.StatePlaying, Track: &source.Track{Library: "l", ID: "2"}},
			player.Position{Position: 1, Duration: 240, Playing: true, Speed: 1, At: time.Now().UnixMilli()},
		}, 240 * time.Second},
		{"a stream has none", []any{player.Status{State: player.StatePlaying, Track: &source.Track{Library: "l", ID: "3"}}}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("TMPDIR", dir)
			p := &presence{}
			defer p.close()
			p.apply(settings.Settings{DiscordPresence: true, ServicesSeen: true})
			for _, s := range c.steps {
				switch v := s.(type) {
				case player.Status:
					p.status(v)
				case player.Position:
					p.position(v)
				}
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			assert.Equal(t, c.want, p.length)
		})
	}
}

type ownCovers struct{ source.Source }

func (ownCovers) PublicCoverURL(context.Context, source.Track) (string, error) {
	return "https://music.example/share/img/1", nil
}

type sharedCovers struct{ ownCovers }

func (sharedCovers) SharedCoverHost() {}

// A host everybody's covers are on is always used; a server of the user's only
// when the settings say so, since its address would show.
func TestWhereACoverComesFrom(t *testing.T) {
	for _, c := range []struct {
		name       string
		src        source.Source
		fromServer bool
		url        string
		done       bool
	}{
		{"shared host, server covers off", sharedCovers{}, false, "https://music.example/share/img/1", true},
		{"own server, off", ownCovers{}, false, "", false},
		{"own server, on", ownCovers{}, true, "https://music.example/share/img/1", true},
		{"no library", nil, false, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			url, done, err := coverFromSource(context.Background(), c.src, source.Track{}, c.fromServer)
			require.NoError(t, err)
			assert.Equal(t, c.url, url)
			assert.Equal(t, c.done, done)
		})
	}
}

func TestDiscordCoverOfAnAlbum(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	synctest.Test(t, func(t *testing.T) {
		calls, found := 0, 0
		p := &presence{found: func() { found++ }, lookup: func(_ context.Context, tr source.Track, _ bool) (string, error) {
			calls++
			if tr.Album != "Record" {
				return "", errors.New("busy")
			}
			return "https://covers.example/a.jpg", nil
		}}
		defer p.close()
		p.apply(settings.Settings{DiscordPresence: true, DiscordCover: true, ServicesSeen: true})
		play := func(id, album string) string {
			p.status(player.Status{State: player.StatePlaying, Track: &source.Track{Library: "l", ID: id, Artist: "Band", Album: album}})
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.shownImage()
		}

		play("1", "Record")
		synctest.Wait()
		assert.Equal(t, "https://covers.example/a.jpg", play("2", "Record"), "the album's next track has it at once")
		assert.Equal(t, 1, calls)

		assert.Empty(t, play("3", "Other"))
		synctest.Wait()
		p.remember(source.Track{Library: "l", Artist: "Band", Album: "Other"}, false, "https://covers.example/b.jpg")
		p.mu.Lock()
		assert.Equal(t, "https://covers.example/b.jpg", p.shownImage(), "one a preview found is on the card")
		p.mu.Unlock()
		assert.Equal(t, 2, found)
		p.status(player.Status{State: player.StatePaused})
		time.Sleep(2 * coverRetryMax)
	})
}

func TestACoverLookupForASongThatNoLongerPlaysIsCancelled(t *testing.T) {
	track := func(id string) *source.Track {
		return &source.Track{Library: "l", ID: id, Artist: "Band", Album: "Record " + id}
	}
	for name, then := range map[string]player.Status{
		"another song": {State: player.StatePlaying, Track: track("2")},
		"paused":       {State: player.StatePaused, Track: track("1")},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("TMPDIR", dir)
			synctest.Test(t, func(t *testing.T) {
				var first context.Context
				p := &presence{lookup: func(ctx context.Context, tr source.Track, _ bool) (string, error) {
					if tr.ID != "1" {
						return "", nil
					}
					first = ctx
					<-ctx.Done()
					return "", ctx.Err()
				}}
				defer p.close()
				p.apply(settings.Settings{DiscordPresence: true, DiscordCover: true, ServicesSeen: true})
				p.status(player.Status{State: player.StatePlaying, Track: track("1")})
				synctest.Wait()
				require.NoError(t, first.Err())
				p.status(then)
				synctest.Wait()
				assert.ErrorIs(t, first.Err(), context.Canceled)
			})
		})
	}
}
