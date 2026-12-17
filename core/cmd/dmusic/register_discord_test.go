package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/settings"
	"github.com/Conava/dux-music/core/internal/source"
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
				p.apply(settings.Settings{DiscordPresence: true, DiscordCover: true})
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
		on := settings.Settings{DiscordPresence: true, DiscordCover: true}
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
