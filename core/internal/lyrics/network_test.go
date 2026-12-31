package lyrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// awayLib is a server that can't be reached while away is set.
type awayLib struct {
	serverLib
	away  *atomic.Bool
	asked *atomic.Int32
}

func (l awayLib) Lyrics(ctx context.Context, id string) (*duxlyrics.Lyrics, error) {
	l.asked.Add(1)
	if l.away.Load() {
		return nil, errors.New("no route to host")
	}
	return l.serverLib.Lyrics(ctx, id)
}

// A lookup that couldn't reach anything is made again when the network is back;
// a real "no lyrics" is not.
func TestLyricsNotFoundAreLookedUpAgainWithTheNetwork(t *testing.T) {
	for _, c := range []struct {
		name, id string
		away     bool
		watching bool
		found    bool
		again    bool
	}{
		{"the server was away", "song", true, true, true, true},
		{"the server was away and the view is closed", "song", true, false, true, true},
		{"the server has none", "other", false, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var away atomic.Bool
			var asked atomic.Int32
			var got published
			var last atomic.Pointer[Event]
			var watching atomic.Bool
			watching.Store(true)
			svc := quietService(t, t.TempDir(), func(topic string, data any) {
				got.add(topic, data)
				ev := data.(Event)
				last.Store(&ev)
			}, nil)
			svc.cfg.Libraries = libs{"srv": awayLib{away: &away, asked: &asked}}
			svc.cfg.HasSubscriber = func(string) bool { return watching.Load() }
			away.Store(c.away)

			svc.TrackChanged(&source.Track{Library: "srv", ID: c.id, Title: "t", Artist: "a"})
			svc.work.Wait()
			require.False(t, last.Load().Result.Found)

			away.Store(false)
			asked.Store(0)
			watching.Store(c.watching)
			before := len(got.all())
			svc.NetworkChanged()
			svc.work.Wait()
			if !c.watching {
				assert.Zero(t, asked.Load(), "nobody watches")
				watching.Store(true)
				svc.Subscribed()
				svc.work.Wait()
			} else {
				assert.NotContains(t, got.all()[before:], "loading", "no spinner for a second look")
			}
			assert.Equal(t, c.again, asked.Load() > 0)
			assert.Equal(t, c.found, last.Load().Result.Found)
		})
	}
}

// dux-go runs a lookup on when it is cancelled, so what it would still send
// after the service closed is stopped on the way out.
func TestNoRequestIsSentAfterClose(t *testing.T) {
	var requests atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		if requests.Add(1) == 1 {
			close(entered)
			<-release
		}
	}))
	defer server.Close()
	done := make(chan error, 1)
	svc := quietService(t, t.TempDir(), func(string, any) {}, nil)
	svc.cfg.Libraries = libs{"srv": twoStepLib{url: server.URL, done: done}}

	go func() {
		_, _ = svc.Lookup(svc.baseCtx, source.Track{Library: "srv", ID: "song", Title: "t", Artist: "a"})
	}()
	<-entered
	svc.Close()
	close(release)

	assert.Error(t, <-done)
	assert.EqualValues(t, 1, requests.Load())
}

// twoStepLib asks its server twice, as a provider that searches and then
// downloads does.
type twoStepLib struct {
	serverLib
	url  string
	done chan error
}

func (l twoStepLib) Lyrics(ctx context.Context, _ string) (*duxlyrics.Lyrics, error) {
	var err error
	for range 2 {
		var req *http.Request
		var res *http.Response
		if req, err = http.NewRequestWithContext(ctx, http.MethodGet, l.url, nil); err != nil {
			break
		}
		if res, err = http.DefaultClient.Do(req); err != nil {
			break
		}
		_ = res.Body.Close()
	}
	l.done <- err
	return &duxlyrics.Lyrics{}, err
}
