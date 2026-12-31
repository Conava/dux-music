package player

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// loadedLog records TopicLoaded as "id whole" or "id part".
type loadedLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *loadedLog) publish(topic string, data any) {
	if topic != TopicLoaded {
		return
	}
	ev := data.(Loaded)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, ev.Track.ID+map[bool]string{true: " whole", false: " part"}[ev.Whole])
}

func (l *loadedLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.seen...)
}

func (l *loadedLog) wait(t *testing.T, want string) {
	t.Helper()
	require.Eventually(t, func() bool {
		got := l.all()
		return len(got) > 0 && got[len(got)-1] == want
	}, testenv.Wait, 10*time.Millisecond, "never told %q", want)
}

// streams serves the files of a folder: /slow/ in small pieces until it is asked
// again, as for a seek, /cut/ only the first half and without saying so.
type streams struct {
	dir    string
	mu     sync.Mutex
	hits   int
	slowed bool
}

func (s *streams) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	mode, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	s.mu.Lock()
	s.hits++
	slow := mode == "slow" && !s.slowed
	s.slowed = s.slowed || slow
	s.mu.Unlock()
	path := filepath.Join(s.dir, name)
	switch {
	case mode == "cut":
		data, _ := os.ReadFile(path)
		_, _ = w.Write(data[:len(data)/2])
	case slow:
		http.ServeFile(slowWriter{w}, r, path)
	default:
		http.ServeFile(w, r, path)
	}
}

func (s *streams) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits
}

type slowWriter struct{ http.ResponseWriter }

func (w slowWriter) Write(p []byte) (int, error) {
	for n := 0; n < len(p); n += 8 << 10 {
		if _, err := w.ResponseWriter.Write(p[n:min(n+8<<10, len(p))]); err != nil {
			return n, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return len(p), nil
}

func realMPV(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	return bin
}

// playStreams plays the ids as streams of srv, each served by the path it names.
func playStreams(t *testing.T, cfg Config, srv *httptest.Server, seconds float64, ids ...string) (context.Context, *Player, *loadedLog) {
	t.Helper()
	seen := &loadedLog{}
	res := pathResolver{}
	var tracks []source.Track
	for _, id := range ids {
		res[id] = srv.URL + "/" + id
		tracks = append(tracks, source.Track{Library: "l", ID: id, Title: id, Duration: seconds})
	}
	cfg.Socket, cfg.Resolver, cfg.Publish = filepath.Join(testenv.SocketDir(t), "mpv.sock"), res, seen.publish
	if cfg.Binary != "" {
		cfg.ExtraArgs = append(cfg.ExtraArgs, "--ao=null")
	}
	p := New(cfg)
	ctx := run(t, t.Context(), p)
	require.NoError(t, p.Play(ctx, tracks, 0, Origin{Kind: "tracks"}))
	return ctx, p, seen
}

func samples(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-i", path, "-map", "0:a", "-f", "md5", "-").Output()
	require.NoError(t, err)
	return string(out)
}

// A stream's copy holds the same audio as the stream, in every format, and
// making it neither asks the server for anything nor disturbs playback.
func TestCopyLoadedKeepsTheAudio(t *testing.T) {
	t.Parallel()
	bin := realMPV(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	for _, tt := range []struct{ name, codec string }{
		{"a.mp3", "libmp3lame"}, {"a.flac", "flac"}, {"opus.ogg", "libopus"}, {"a.webm", "libopus"}, {"aac.m4a", "aac"},
		{"alac.m4a", "alac"}, {"a.wav", "pcm_s16le"}, {"a.aiff", "pcm_s16be"}, {"a.aac", "aac"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &streams{dir: t.TempDir()}
			file := filepath.Join(s.dir, tt.name)
			if err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=d=30:r=44100:a=0.2:seed=1",
				"-c:a", tt.codec, file).Run(); err != nil {
				t.Skipf("ffmpeg has no %s", tt.codec)
			}
			srv := httptest.NewServer(s)
			t.Cleanup(srv.Close)
			id := "plain/" + tt.name
			ctx, p, seen := playStreams(t, Config{Binary: bin}, srv, 30, id)
			seen.wait(t, id+" whole")
			asked := s.count()
			before, err := p.Status(ctx)
			require.NoError(t, err)

			path, err := p.CopyLoaded(ctx, source.Ref{Library: "l", ID: id}, filepath.Join(t.TempDir(), "copy"))
			require.NoError(t, err)
			assert.Equal(t, samples(t, file), samples(t, path))
			assert.Equal(t, asked, s.count(), "requests to the server")
			require.Eventually(t, func() bool {
				st, err := p.Status(ctx)
				return err == nil && st.State == StatePlaying && st.Position > before.Position+0.3
			}, testenv.Wait, 20*time.Millisecond, "playback stopped")
			assert.Equal(t, []string{id + " whole"}, seen.all())

			_, err = p.CopyLoaded(ctx, source.Ref{Library: "l", ID: "other"}, filepath.Join(t.TempDir(), "copy"))
			assert.Error(t, err, "another track")
		})
	}
}

// Only a stream loaded without a hole up to where it should end is whole.
func TestLoadedSaysWhatIsMissing(t *testing.T) {
	bin := realMPV(t)
	s := &streams{dir: t.TempDir()}
	writeWAV(t, filepath.Join(s.dir, "a.wav"), 60)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)

	t.Run("a skipped part, until it is played", func(t *testing.T) {
		ctx, p, seen := playStreams(t, Config{Binary: bin}, srv, 60, "slow/a.wav")
		require.NoError(t, p.Seek(ctx, 40, false))
		seen.wait(t, "slow/a.wav part")
		_, err := p.CopyLoaded(ctx, source.Ref{Library: "l", ID: "slow/a.wav"}, filepath.Join(t.TempDir(), "copy"))
		require.ErrorIs(t, err, errNotLoaded)
		// From the very start: the first seek may have come before any of it loaded.
		require.NoError(t, p.Seek(ctx, 0, false))
		seen.wait(t, "slow/a.wav whole")
	})
	t.Run("a stream that broke off", func(t *testing.T) {
		_, _, seen := playStreams(t, Config{Binary: bin}, srv, 60, "cut/a.wav")
		seen.wait(t, "cut/a.wav part")
	})
	t.Run("larger than the cache", func(t *testing.T) {
		_, _, seen := playStreams(t, Config{Binary: bin, ExtraArgs: []string{"--demuxer-max-bytes=200KiB"}}, srv, 60, "plain/a.wav")
		seen.wait(t, "plain/a.wav part")
	})
	t.Run("the built-in player", func(t *testing.T) {
		useNull(t)
		_, _, seen := playStreams(t, Config{Backend: BackendBuiltin}, srv, 60, "plain/a.wav")
		seen.wait(t, "plain/a.wav part")
	})
	t.Run("a local file", func(t *testing.T) {
		seen := &loadedLog{}
		p := New(Config{Binary: bin, ExtraArgs: []string{"--ao=null"}, Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"),
			Resolver: pathResolver{"a": filepath.Join(s.dir, "a.wav")}, Publish: seen.publish})
		ctx := run(t, t.Context(), p)
		require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a"}}, 0, Origin{}))
		require.Eventually(t, func() bool { st, err := p.Status(ctx); return err == nil && st.Position > 0.3 }, testenv.Wait, 10*time.Millisecond)
		assert.Empty(t, seen.all())
	})
}

// The copy goes to the end of the audio, also while mpv's estimate of the
// length is still short of it.
func TestCopyLoadedPastAShortEstimate(t *testing.T) {
	const estimate, end = 29.0, 30.0
	props := map[any]any{
		"demuxer-cache-state": json.RawMessage(`{"seekable-ranges":[{"start":0,"end":30}],"bof-cached":true,"eof-cached":true,"eof":true}`),
		"duration":            estimate, "file-size": 480044, "file-format": "wav",
	}
	seen := &loadedLog{}
	p := New(Config{Socket: filepath.Join(testenv.SocketDir(t), "mpv.sock"), Resolver: pathResolver{"a": "http://localhost/a"}, Publish: seen.publish})
	useFake(p, func(c net.Conn) {
		enc := json.NewEncoder(c)
		for req := range fakeRequests(c) {
			reply := map[string]any{"request_id": req.RequestID, "error": "success"}
			switch req.Command[0] {
			case "loadfile":
				reply["data"] = map[string]int{"playlist_entry_id": 1}
			case "get_property":
				reply["data"] = props[req.Command[1]]
			case "dump-cache":
				writeWAV(t, req.Command[3].(string), min(req.Command[2].(float64), end))
			}
			_ = enc.Encode(reply)
			if req.Command[0] == "loadfile" {
				_ = enc.Encode(map[string]any{"event": "file-loaded"})
			}
		}
	})
	ctx := run(t, t.Context(), p)
	require.NoError(t, p.Play(ctx, []source.Track{{Library: "l", ID: "a", Duration: end}}, 0, Origin{Kind: "tracks"}))
	seen.wait(t, "a whole")
	path, err := p.CopyLoaded(ctx, source.Ref{Library: "l", ID: "a"}, filepath.Join(t.TempDir(), "copy"))
	require.NoError(t, err)
	length, err := engine.Length(ctx, path)
	require.NoError(t, err)
	assert.InDelta(t, end, length.Seconds(), 0.05)
}

// A full disk fails the copy, though mpv reports success, and leaves nothing.
func TestCopyLoadedOnAFullDisk(t *testing.T) {
	t.Parallel()
	bin := realMPV(t)
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("no /dev/full")
	}
	s := &streams{dir: t.TempDir()}
	writeWAV(t, filepath.Join(s.dir, "a.wav"), 60)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	ctx, p, seen := playStreams(t, Config{Binary: bin}, srv, 60, "plain/a.wav")
	seen.wait(t, "plain/a.wav whole")
	base := filepath.Join(t.TempDir(), "copy")
	require.NoError(t, os.Symlink("/dev/full", base+".wav"))
	_, err := p.CopyLoaded(ctx, source.Ref{Library: "l", ID: "plain/a.wav"}, base)
	require.Error(t, err)
	_, err = os.Lstat(base + ".wav")
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// The next track is told as well when the player moves on by itself, gapless
// or through a crossfade, and its copy is of that track.
func TestLoadedFollowsTheQueue(t *testing.T) {
	t.Parallel()
	bin := realMPV(t)
	s := &streams{dir: t.TempDir()}
	writeWAV(t, filepath.Join(s.dir, "a.wav"), 8)
	writeWAV(t, filepath.Join(s.dir, "b.wav"), 9)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	for name, crossfade := range map[string]float64{"gapless": 0, "crossfade": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opts := DefaultOptions()
			opts.Crossfade = crossfade
			ctx, p, seen := playStreams(t, Config{Binary: bin, Options: opts}, srv, 0, "plain/a.wav", "plain/b.wav")
			seen.wait(t, "plain/a.wav whole")
			// Playing all of it takes most of what wait allows.
			require.NoError(t, p.Seek(ctx, 3, false))
			seen.wait(t, "plain/b.wav whole")
			path, err := p.CopyLoaded(ctx, source.Ref{Library: "l", ID: "plain/b.wav"}, filepath.Join(t.TempDir(), "copy"))
			require.NoError(t, err)
			length, err := engine.Length(ctx, path)
			require.NoError(t, err)
			assert.InDelta(t, 9, length.Seconds(), 0.05)
			assert.Equal(t, []string{"plain/a.wav whole", "plain/b.wav whole"}, seen.all())
		})
	}
}

func TestWhole(t *testing.T) {
	const full = `{"seekable-ranges":[{"start":-0.025,"end":199.99}],"bof-cached":true,"eof-cached":true}`
	for _, tt := range []struct {
		name, state  string
		length, want float64
		sized, whole bool
	}{
		{"complete", full, 200, 200, true, true},
		{"the library rounds", full, 200, 201, true, true},
		{"unknown length, size told", full, 200, 0, true, true},
		{"unknown length and size", full, 200, 0, false, false},
		{"endless", full, 0, 0, false, false},
		{"broke off before the file's end", full, 240, 0, true, false},
		{"broke off, length from what came", full, 200, 240, false, false},
		{"start missing", `{"seekable-ranges":[{"start":20,"end":199.99}],"bof-cached":false,"eof-cached":true}`, 200, 200, true, false},
		{"still loading", `{"seekable-ranges":[{"start":0,"end":199.99}],"bof-cached":true,"eof-cached":false}`, 200, 200, true, false},
		{"a hole", `{"seekable-ranges":[{"start":0,"end":199.99},{"start":0,"end":20}],"bof-cached":true,"eof-cached":true}`, 200, 200, true, false},
		{"nothing", `{}`, 200, 200, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var s cacheState
			require.NoError(t, json.Unmarshal([]byte(tt.state), &s))
			assert.Equal(t, tt.whole, s.whole(tt.length, tt.want, tt.sized))
		})
	}
}
