package player

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// replyResolver streams the ids that start with b from a server that sends an
// error reply, and says of them what why says.
type replyResolver struct {
	pathResolver
	url string
	why error

	mu    sync.Mutex
	asked []string
	held  map[string]bool
}

func (r *replyResolver) Stream(ctx context.Context, ref source.Ref) (Stream, error) {
	if strings.HasPrefix(ref.ID, "b") {
		return Stream{URL: r.url + "/" + ref.ID}, nil
	}
	return r.pathResolver.Stream(ctx, ref)
}

func (r *replyResolver) Asks(source.Ref) bool { return true }

func (r *replyResolver) WhyNoStream(_ context.Context, ref source.Ref) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, ref.ID)
	return r.why
}

func (r *replyResolver) StreamFailed(ref source.Ref, err error) bool {
	if source.CodeOf(err, "") != source.ErrNoMusic.Code {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held[ref.Library] = true
	return true
}

func (r *replyResolver) Held(ref source.Ref) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held[ref.Library]
}

func (r *replyResolver) StreamWorked(source.Ref) bool { return false }
func (r *replyResolver) CanAsk(source.Ref) bool       { return false }
func (r *replyResolver) Stamp() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return uint64(len(r.held))
}

type told struct {
	heard
	libraries []string
}

func (f *told) publish(topic string, data any) {
	f.heard.publish(topic, data)
	if e, ok := data.(map[string]string); ok && topic == TopicError {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.libraries = append(f.libraries, e["library"])
	}
}

func TestAStreamThatIsAnErrorReplyIsToldByItsReason(t *testing.T) {
	for _, tt := range []struct {
		name, queue string
		why         error
		codes       []string
		libraries   []string
		asked       []string
		plays       string
	}{
		{"missing files, told once", "b1 b2 a", source.ErrFileMissing, []string{"fileMissing"}, []string{"lib"}, []string{"b1", "b2"}, "a"},
		{"a library that is gone isn't asked song by song", "b1 b2 b3 b4", source.ErrNoMusic, []string{"libraryEmpty"}, []string{"lib"}, []string{"b1"}, ""},
		{"nothing to say, the backend's own word stays", "b1 a", nil, []string{"needsMpv"}, []string{""}, []string{"b1"}, "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed"}}`)
			}))
			defer srv.Close()
			useNull(t)
			ids := strings.Fields(tt.queue)
			res := &replyResolver{pathResolver: wavs(t, 60, "a"), url: srv.URL, why: tt.why, held: map[string]bool{}}
			f := &told{}
			dir := t.TempDir()
			p := New(Config{Binary: dir + "/no-mpv", Socket: dir + "/mpv.sock", Resolver: res, Publish: f.publish})
			ctx := run(t, t.Context(), p)
			queue := tracks(ids...)
			for i := range queue {
				queue[i].Library = "lib"
			}

			_ = p.Play(ctx, queue, 0, Origin{})

			require.Eventually(t, func() bool { return len(f.codes()) > 0 }, 10*time.Second, 10*time.Millisecond)
			var st Status
			require.Eventually(t, func() bool {
				st, _ = p.Status(ctx)
				return !st.Loading && (tt.plays == "" && st.State == StateStopped || st.State == StatePlaying && st.Track.ID == tt.plays)
			}, 10*time.Second, 10*time.Millisecond)
			time.Sleep(300 * time.Millisecond)
			assert.Equal(t, tt.codes, f.codes())
			f.mu.Lock()
			defer f.mu.Unlock()
			assert.Equal(t, tt.libraries, f.libraries)
			res.mu.Lock()
			defer res.mu.Unlock()
			assert.Equal(t, tt.asked, res.asked)
		})
	}
}

// pingingResolver passes a library's tracks over while its server is pinged,
// as the app does.
type pingingResolver struct {
	*replyResolver
	ping    time.Duration
	suspect atomic.Bool
}

func (r *pingingResolver) Skip(ref source.Ref) bool { return ref.Library == "lib" && r.suspect.Load() }

func (r *pingingResolver) Failed(ref source.Ref, recheck func()) bool {
	if r.suspect.Swap(true) {
		return true
	}
	go func() {
		time.Sleep(r.ping)
		r.suspect.Store(false)
		recheck()
	}()
	return true
}

func TestTheReasonIsToldWhetherThePingOrTheReplyComesFirst(t *testing.T) {
	for name, ping := range map[string]time.Duration{"a slow ping": time.Second, "a fast ping": 0} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed"}}`)
			}))
			defer srv.Close()
			useNull(t)
			res := &pingingResolver{ping: ping, replyResolver: &replyResolver{pathResolver: wavs(t, 60, "a"), url: srv.URL, why: source.ErrFileMissing, held: map[string]bool{}}}
			f := &told{}
			dir := t.TempDir()
			p := New(Config{Binary: dir + "/no-mpv", Socket: dir + "/mpv.sock", Resolver: res, Publish: f.publish})
			ctx := run(t, t.Context(), p)
			queue := tracks("b1", "a")
			queue[0].Library, queue[1].Library = "lib", "other"

			_ = p.Play(ctx, queue, 0, Origin{})

			require.Eventually(t, func() bool {
				st, _ := p.Status(ctx)
				return !st.Loading && st.State == StatePlaying && st.Track.ID == "a"
			}, 10*time.Second, 10*time.Millisecond)
			assert.Eventually(t, func() bool { return len(f.codes()) > 0 }, 2*time.Second, 10*time.Millisecond)
			assert.Equal(t, []string{"fileMissing"}, f.codes())
		})
	}
}

// Each song that failed while the ping was out reports on its own.
func TestASlowPingDoesNotRepeatTheSameReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"subsonic-response":{"status":"failed"}}`)
	}))
	defer srv.Close()
	useNull(t)
	res := &pingingResolver{ping: 400 * time.Millisecond, replyResolver: &replyResolver{pathResolver: pathResolver{}, url: srv.URL, why: source.ErrFileMissing, held: map[string]bool{}}}
	f := &told{}
	dir := t.TempDir()
	p := New(Config{Binary: dir + "/no-mpv", Socket: dir + "/mpv.sock", Resolver: res, Publish: f.publish})
	ctx := run(t, t.Context(), p)
	queue := tracks("b1", "b2", "b3")
	for i := range queue {
		queue[i].Library = "lib"
	}

	_ = p.Play(ctx, queue, 0, Origin{})

	require.Eventually(t, func() bool {
		res.mu.Lock()
		defer res.mu.Unlock()
		return len(res.asked) == 3
	}, 10*time.Second, 10*time.Millisecond)
	time.Sleep(time.Second)
	assert.Equal(t, []string{"fileMissing"}, f.codes())
}
