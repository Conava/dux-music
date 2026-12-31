package ytmusic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/stream"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

const (
	coreSignedIn  = `"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"1"}]}]}`
	coreSignedOut = `{"responseContext":{"serviceTrackingParams":[{"service":"GFEEDBACK","params":[{"key":"logged_in","value":"0"}]}]}}`
)

// coreServer stands in for music.youtube.com: it answers browse, next and
// account requests from recorded responses and counts what it was asked.
type coreServer struct {
	*httptest.Server

	mu      sync.Mutex
	browse  map[string][]byte // by browse id
	cont    map[string][]byte // by continuation token
	next    map[string][]byte // by video id
	account []byte
	queue   []byte // music/get_queue
	asked   []string
	assets  map[string][]byte // plain files by path, such as covers
	moved   map[string]string // redirects by path
	stall   string            // a continuation token that gets no answer
	gate    chan struct{}     // when set, continuation requests wait until it is closed
	rotate  int               // when set, each reply rotates a session cookie to the next value
	hits    []string
}

func newCoreServer(t *testing.T) *coreServer {
	t.Helper()
	s := &coreServer{browse: map[string][]byte{}, cont: map[string][]byte{}, next: map[string][]byte{},
		assets: map[string][]byte{}, moved: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *coreServer) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	str := func(k string) string { v, _ := body[k].(string); return v }
	if s.stall != "" && str("continuation") == s.stall {
		<-r.Context().Done()
		return
	}
	if s.gate != nil && str("continuation") != "" {
		select {
		case <-s.gate:
		case <-r.Context().Done():
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(r.URL.Path, "/youtubei/") {
		s.hits = append(s.hits, "asset:"+r.URL.Path)
		if to, ok := s.moved[r.URL.Path]; ok {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		if data, ok := s.assets[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
		return
	}
	if s.rotate > 0 {
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: fmt.Sprint("v", s.rotate), Domain: ".youtube.com"})
		s.rotate++
	}
	var out []byte
	switch strings.TrimPrefix(r.URL.Path, "/youtubei/v1/") {
	case "browse":
		if tok := str("continuation"); tok != "" {
			s.hits = append(s.hits, "continue:"+tok)
			out = s.cont[tok]
		} else {
			s.hits = append(s.hits, "browse:"+str("browseId"))
			out = s.browse[str("browseId")]
		}
	case "music/get_queue":
		s.hits = append(s.hits, "queue")
		for _, v := range body["videoIds"].([]any) {
			s.asked = append(s.asked, v.(string))
		}
		out = s.queue
	case "next":
		s.hits = append(s.hits, "next:"+str("videoId"))
		out = s.next[str("videoId")]
	case "like/like", "like/removelike", "browse/edit_playlist":
		out = coreWithLoggedIn(`{"status":"STATUS_SUCCEEDED"}`)
	case "account/account_menu":
		s.hits = append(s.hits, "account")
		out = s.account
	}
	if out == nil {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(out)
}

func (s *coreServer) count(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, h := range s.hits {
		if strings.HasPrefix(h, prefix) {
			n++
		}
	}
	return n
}

func coreFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return data
}

// coreWithLoggedIn gives a response the signed-in marker the client wants for
// library lists.
func coreWithLoggedIn(body string) []byte {
	return []byte(`{` + coreSignedIn + `,` + strings.TrimPrefix(strings.TrimSpace(body), `{`))
}

type coreSecrets struct {
	mu   sync.Mutex
	vals map[string]string
}

func (c *coreSecrets) Get(lib, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.vals[lib+"/"+key]; ok {
		return v, nil
	}
	return "", source.ErrNoSecret
}

func (c *coreSecrets) Set(lib, key, value string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vals[lib+"/"+key] = value
	return nil
}

func (c *coreSecrets) Delete(string) error { return nil }

// coreSource builds a signed-in source against srv, with a private cache.
func coreSource(t *testing.T, srv *coreServer) *Source {
	t.Helper()
	secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
	s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true},
		source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	// The port may serve another test later.
	t.Cleanup(func() { conns.Delete(srv.URL) })
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func coreCtx(t *testing.T) context.Context { return t.Context() }

// coreEdit changes a recorded response by hand, the way the fixtures'
// README allows for shapes the recording lacks.
func coreEdit(t *testing.T, data []byte, edit func(root map[string]any)) []byte {
	t.Helper()
	var root map[string]any
	require.NoError(t, json.Unmarshal(data, &root))
	edit(root)
	out, err := json.Marshal(root)
	require.NoError(t, err)
	return out
}

// corePath walks maps and arrays of decoded JSON.
func corePath(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			require.True(t, ok, "no object at %v", k)
			v = m[k]
		case int:
			a, ok := v.([]any)
			require.True(t, ok && k < len(a), "no element %d", k)
			v = a[k]
		}
	}
	return v
}

// Close keeps a rotation the once-a-minute limit held back, unless a sign-in replaced the session.
func TestCloseKeepsTheLastRotation(t *testing.T) {
	for name, tc := range map[string]struct {
		signIn string // stored by a sign-in before the close
		want   string
	}{
		"the last rotation":   {want: "SID=s; SAPISID=abc; __Secure-1PSIDTS=v2"},
		"a sign-in meanwhile": {signIn: "SID=new; SAPISID=new", want: "SID=new; SAPISID=new"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newCoreServer(t)
			srv.account = coreFixture(t, "account.json")
			srv.rotate = 1
			secrets := &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}}
			s, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true},
				source.Env{Secrets: secrets, CacheDir: t.TempDir()}, srv.URL)
			require.NoError(t, err)
			t.Cleanup(func() { conns.Delete(srv.URL) })
			for range 2 {
				_, err = s.Ping(coreCtx(t))
				require.NoError(t, err)
			}
			stored, _ := secrets.Get("yt", source.SecretCookies)
			require.Equal(t, "SID=s; SAPISID=abc; __Secure-1PSIDTS=v1", stored, "the second rotation waits for its minute")
			if tc.signIn != "" {
				require.NoError(t, secrets.Set("yt", source.SecretCookies, tc.signIn))
			}
			require.NoError(t, s.Close())
			stored, _ = secrets.Get("yt", source.SecretCookies)
			assert.Equal(t, tc.want, stored)
		})
	}
}

func TestPingWithALoggedOutReplyNeedsASignIn(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.account = []byte(coreSignedOut)
	src := coreSource(t, srv)
	assert.False(t, src.SignInRefused())

	_, err := src.Ping(coreCtx(t))

	assert.ErrorIs(t, err, source.ErrSignInNeeded)
	assert.ErrorIs(t, err, source.ErrSignInRefused)
	assert.True(t, src.SignInRefused())

	// The user signs in again: the same source works and stops reporting.
	srv.mu.Lock()
	srv.account = coreFixture(t, "account.json")
	srv.mu.Unlock()
	info, err := src.Ping(coreCtx(t))
	require.NoError(t, err)
	assert.Equal(t, "YouTube Music", info.Type)
	assert.Equal(t, "Test Account", info.Account)
	assert.False(t, src.SignInRefused())
}

func TestWithoutASessionTheLibraryAsksForASignInAndMakesNoRequest(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	// Like the manager's throwaway build for the sign-in spec: no config, no secrets.
	src, err := build(source.Library{ID: "probe-1", Kind: Kind, Name: "probe", Enabled: true, Config: map[string]any{}},
		source.Env{Secrets: &coreSecrets{vals: map[string]string{}}, CacheDir: t.TempDir()}, srv.URL)
	require.NoError(t, err)
	defer src.Close()

	spec := src.Session()
	assert.Equal(t, "https://music.youtube.com", spec.SignInURL)
	assert.Equal(t, []string{"youtube.com"}, spec.Domains)
	assert.Equal(t, []string{"SAPISID"}, spec.Required)
	assert.Equal(t, "YouTube Music", spec.DefaultName)
	assert.True(t, spec.SingleLibrary, "an account has one library")

	_, err = src.Ping(coreCtx(t))
	assert.ErrorIs(t, err, source.ErrSignInNeeded)
	_, _, err = src.CatalogChanged(coreCtx(t), "")
	assert.ErrorIs(t, err, source.ErrSignInNeeded)
	_, err = src.Artists(coreCtx(t))
	assert.ErrorIs(t, err, source.ErrSignInNeeded)
	assert.Empty(t, srv.hits)
}

func TestAKeyringThatCantBeReadFailsTheBuildInsteadOfSigningOut(t *testing.T) {
	t.Parallel()
	_, err := build(source.Library{ID: "yt", Name: "YT"}, source.Env{Secrets: &coreBrokenSecrets{}, CacheDir: t.TempDir()}, "")
	assert.ErrorContains(t, err, "keyring locked")
}

type coreBrokenSecrets struct{ coreSecrets }

func (*coreBrokenSecrets) Get(string, string) (string, error) {
	return "", errors.New("keyring locked")
}

// coreStreams records what the source asked the proxy for.
type coreStreams struct {
	asked []stream.Prefer
	// ext is the container served per preference; a missing one fails.
	ext map[stream.Prefer]string
	err error
	// loud is the loudness of resolved videos, in dB above YouTube's target.
	loud map[string]float64
}

func (c *coreStreams) URL(_ context.Context, id string, p stream.Prefer) (string, error) {
	c.asked = append(c.asked, p)
	if c.err != nil {
		return "", c.err
	}
	return "http://127.0.0.1:1/token/" + id + "." + c.ext[p] + "?p=" + p.String(), nil
}

func (c *coreStreams) SetDue([]string)            {}
func (c *coreStreams) Failure(string) error       { return nil }
func (c *coreStreams) StreamsWait() time.Duration { return 0 }
func (c *coreStreams) Close() error               { return nil }

func (c *coreStreams) Resolve(_ context.Context, _ string, p stream.Prefer) (stream.Format, error) {
	return stream.Format{Container: c.ext[p], Codec: p.String(), Bitrate: 130_500, SampleRate: 48000, Length: 4_200_000}, c.err
}

func (c *coreStreams) Loudness(id string) (float64, bool) {
	db, ok := c.loud[id]
	return db, ok
}

const coreVideo = "IluRBvnYMoY"

func TestLoudnessGainComesFromYouTubesLoudness(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		loud   map[string]float64
		want   float64
		wantOK bool
	}{
		{"at the target", map[string]float64{coreVideo: 0}, -4, true},
		{"louder than the target", map[string]float64{coreVideo: 6.84}, -10.84, true},
		{"quieter than the target", map[string]float64{coreVideo: -3}, -1, true},
		{"not resolved", nil, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := coreSource(t, newCoreServer(t))
			src.formats = &coreStreams{loud: tt.loud}
			l, ok := any(src).(source.Loudness)
			require.True(t, ok, "the player gets no gain before the stream starts")

			got, ok := l.LoudnessGain(coreCtx(t), coreVideo)

			assert.Equal(t, tt.wantOK, ok)
			assert.InDelta(t, tt.want, got, 0.001)
		})
	}
}

func TestStreamURLForPicksTheFormatThePlayerCanOpen(t *testing.T) {
	t.Parallel()
	normal := map[stream.Prefer]string{stream.PreferOpus: "webm", stream.PreferAAC: "m4a"}
	tests := []struct {
		name       string
		containers []string
		ext        map[stream.Prefer]string
		want       stream.Prefer
		wantErr    string
	}{
		{"webm first", []string{"flac", "webm", "m4a"}, normal, stream.PreferOpus, ""},
		{"m4a only", []string{"mp3", "m4a"}, normal, stream.PreferAAC, ""},
		{"case and dots", []string{".WEBM"}, normal, stream.PreferOpus, ""},
		{"neither", []string{"flac", "mp3", "ogg"}, normal, 0, "webm, m4a"},
		{"no list", nil, normal, 0, "webm, m4a"},
		{"proxy fell back to a format the player lacks", []string{"webm"}, map[stream.Prefer]string{stream.PreferOpus: "m4a"}, stream.PreferOpus, "m4a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := coreSource(t, newCoreServer(t))
			fake := &coreStreams{ext: tt.ext}
			src.streams = fake

			got, err := src.StreamURLFor(coreCtx(t), coreVideo, tt.containers)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []stream.Prefer{tt.want}, fake.asked)
			assert.Contains(t, got, coreVideo+"."+tt.ext[tt.want])
		})
	}
}

func TestACastDeviceGetsAAC(t *testing.T) {
	t.Parallel()
	src := coreSource(t, newCoreServer(t))
	src.streams = &coreStreams{ext: map[stream.Prefer]string{stream.PreferOpus: "webm", stream.PreferAAC: "m4a"}}
	ctx := source.ForReceiver(coreCtx(t))

	plain, err := src.StreamURL(ctx, coreVideo)
	require.NoError(t, err)
	picked, err := src.StreamURLFor(ctx, coreVideo, []string{"webm", "m4a"})
	require.NoError(t, err)
	assert.Equal(t, []string{"m4a", "m4a"}, []string{containerOf(plain), containerOf(picked)})
}

func TestStreamErrorsPassThroughAndIdsAreChecked(t *testing.T) {
	t.Parallel()
	src := coreSource(t, newCoreServer(t))
	src.streams = &coreStreams{err: errors.Join(source.ErrNeedsYtDlp, errors.New("player: refused"))}

	_, err := src.StreamURL(coreCtx(t), coreVideo)
	assert.ErrorIs(t, err, source.ErrNeedsYtDlp)
	_, err = src.StreamURLFor(coreCtx(t), coreVideo, []string{"webm"})
	assert.ErrorIs(t, err, source.ErrNeedsYtDlp)
	_, _, err = src.FormatStreamURL(coreCtx(t), coreVideo, source.FormatOpus)
	assert.ErrorIs(t, err, source.ErrNeedsYtDlp)

	for _, bad := range []string{"", "short", "has space!!", "way/too/long/for/an/id"} {
		_, err = src.StreamURL(coreCtx(t), bad)
		assert.ErrorIs(t, err, source.ErrNotFound, bad)
	}
}

func TestAStreamIsDescribedByTheContainerAndCodecItHas(t *testing.T) {
	t.Parallel()
	st := testenv.NewSteps(t)
	src := coreSource(t, newCoreServer(t))
	fake := &coreStreams{ext: map[stream.Prefer]string{stream.PreferOpus: "webm", stream.PreferAAC: "m4a"}}
	src.streams, src.formats = fake, fake

	st.Step("a format URL names the container it serves")
	src.streams = &coreStreams{ext: map[stream.Prefer]string{stream.PreferOpus: "webm", stream.PreferAAC: "m4a"}}

	u, container, err := src.FormatStreamURL(coreCtx(t), coreVideo, source.FormatOpus)
	require.NoError(st, err)
	assert.Equal(st, "webm", container)
	assert.Contains(st, u, "p=opus")

	u, container, err = src.FormatStreamURL(coreCtx(t), coreVideo, source.FormatAAC)
	require.NoError(st, err)
	assert.Equal(st, "m4a", container)
	assert.Contains(st, u, "p=aac")

	_, _, err = src.FormatStreamURL(coreCtx(t), coreVideo, "flac")
	assert.Error(st, err)

	st.Step("details give the stream and no path")
	src.formats = &coreStreams{ext: map[stream.Prefer]string{stream.PreferOpus: "webm"}}

	d, err := src.Details(coreCtx(t), source.ItemTrack, coreVideo)
	require.NoError(st, err)
	assert.Equal(st, "WEBM", d.Format)
	assert.Equal(st, "opus", d.Codec)
	assert.Equal(st, 130, d.Bitrate)
	assert.Equal(st, 48000, d.SampleRate)
	assert.Empty(st, d.Path)

	d, err = src.Details(coreCtx(t), source.ItemAlbum, "MPREbSavedAlbum1")
	require.NoError(st, err)
	assert.Empty(st, d.Format)
}

func TestTrackOfAnUnseenVideoComesFromItsUpNextListOnce(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.next[coreVideo] = coreFixture(t, "next-radio.json")
	src := coreSource(t, srv)

	tr, err := src.Track(coreCtx(t), coreVideo)
	require.NoError(t, err)
	assert.Equal(t, coreVideo, tr.ID)
	assert.Equal(t, "yt", tr.Library)
	assert.NotEmpty(t, tr.Title)

	again, err := src.Track(coreCtx(t), coreVideo)
	require.NoError(t, err)
	assert.Equal(t, tr, again)
	assert.Equal(t, 1, srv.count("next:"), "the second lookup comes from the cache")

	// Everything the up-next list showed is known now.
	other, err := src.Track(coreCtx(t), "IuwwuuvnvCs")
	require.NoError(t, err)
	assert.Equal(t, "IuwwuuvnvCs", other.ID)
	assert.Equal(t, 1, srv.count("next:"))

	_, err = src.Track(coreCtx(t), "AAAAAAAAAAA")
	assert.ErrorIs(t, err, source.ErrNotFound)
	_, err = src.Track(coreCtx(t), "not an id")
	assert.ErrorIs(t, err, source.ErrNotFound)
}

func TestTheClientAsksInTheLanguageOfTheLocale(t *testing.T) {
	tests := []struct {
		name, all, messages, lang, want string
	}{
		{"nothing set", "", "", "", "en"},
		{"lang", "", "", "de_DE.UTF-8", "de"},
		{"messages over lang", "", "fr_FR.UTF-8", "de_DE.UTF-8", "fr"},
		{"all over the rest", "pt_BR.UTF-8", "fr_FR.UTF-8", "de_DE.UTF-8", "pt"},
		{"C", "", "", "C", "en"},
		{"C with a codeset", "", "", "C.UTF-8", "en"},
		{"POSIX", "", "", "POSIX", "en"},
		{"C all leaves lang", "C.UTF-8", "", "de_DE.UTF-8", "de"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LC_ALL", tc.all)
			t.Setenv("LC_MESSAGES", tc.messages)
			t.Setenv("LANG", tc.lang)
			assert.Equal(t, tc.want, coreSource(t, newCoreServer(t)).client.Lang())
		})
	}
}

func TestAMusicVideoIsToldFromASong(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.next[coreVideo] = coreFixture(t, "next-radio.json")
	src := coreSource(t, srv)

	_, err := src.Track(coreCtx(t), coreVideo)
	require.NoError(t, err)

	assert.True(t, src.MusicVideo(coreVideo))
	assert.False(t, src.MusicVideo("AAAAAAAAAAA"), "nothing known, nothing claimed")
}

func TestALibraryWithoutAnAccountTellsVideosFromSongsToo(t *testing.T) {
	t.Parallel()
	src := coreSource(t, newCoreServer(t))
	_, ok := any(newAnonymous(src)).(source.MusicVideos)
	assert.True(t, ok, "without it nothing is ever skipped")
}

func TestNothingIsAskedToFindOutWhetherATrackIsAVideo(t *testing.T) {
	t.Parallel()
	srv := newCoreServer(t)
	srv.next[coreVideo] = coreFixture(t, "next-radio.json")
	src := coreSource(t, srv)

	assert.False(t, src.MusicVideo(coreVideo), "not seen yet, so not known")
	assert.Zero(t, srv.count("next:"), "a song must cost no request")
}
