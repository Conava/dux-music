package stream

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixturePlayer(t *testing.T, mutate func(formats []map[string]any)) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "player-visionos.json"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	var fs []map[string]any
	for _, f := range doc["streamingData"].(map[string]any)["adaptiveFormats"].([]any) {
		fs = append(fs, f.(map[string]any))
	}
	if mutate != nil {
		mutate(fs)
	}
	all := make([]any, len(fs))
	for i, f := range fs {
		all[i] = f
	}
	doc["streamingData"].(map[string]any)["adaptiveFormats"] = all
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	return out
}

func drop(itags ...int) func([]map[string]any) {
	return func(fs []map[string]any) {
		for i := range fs {
			for _, it := range itags {
				if int(fs[i]["itag"].(float64)) == it {
					fs[i]["mimeType"] = "video/mp4; codecs=\"avc1\""
				}
			}
		}
	}
}

func TestPickFormat(t *testing.T) {
	tests := []struct {
		name      string
		prefer    Prefer
		mutate    func([]map[string]any)
		itag      int
		container string
		codec     string
		wantErr   bool
	}{
		{"opus preferred takes the best opus", PreferOpus, nil, 251, "webm", "opus", false},
		{"aac preferred takes the best aac", PreferAAC, nil, 140, "m4a", "aac", false},
		{"opus asked but only aac offered", PreferOpus, drop(249, 250, 251), 140, "m4a", "aac", false},
		{"aac asked but only opus offered", PreferAAC, drop(139, 140), 251, "webm", "opus", false},
		{"drc variant skipped", PreferOpus, func(fs []map[string]any) {
			for _, f := range fs {
				if int(f["itag"].(float64)) == 251 {
					f["isDrc"] = true
				}
			}
		}, 250, "webm", "opus", false},
		{"ciphered format skipped", PreferOpus, func(fs []map[string]any) {
			for _, f := range fs {
				if int(f["itag"].(float64)) == 251 {
					delete(f, "url")
					f["signatureCipher"] = "s=abc&url=x"
				}
			}
		}, 250, "webm", "opus", false},
		{"n challenge skipped", PreferOpus, func(fs []map[string]any) {
			for _, f := range fs {
				if int(f["itag"].(float64)) == 251 {
					f["url"] = f["url"].(string) + "&n=abcdef"
				}
			}
		}, 250, "webm", "opus", false},
		{"original language wins over a dub", PreferOpus, func(fs []map[string]any) {
			for _, f := range fs {
				if int(f["itag"].(float64)) == 251 {
					f["audioTrack"] = map[string]any{"id": "fr.4", "displayName": "French"}
				}
				if int(f["itag"].(float64)) == 250 {
					f["audioTrack"] = map[string]any{"id": "en.4", "displayName": "English original", "audioIsDefault": true}
				}
			}
		}, 250, "webm", "opus", false},
		{"no audio at all", PreferOpus, drop(139, 140, 249, 250, 251), 0, "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := parsePlayer(fixturePlayer(t, tt.mutate), testVideoID, time.Now())
			if err == nil {
				var f *audioFormat
				f, err = info.pick(tt.prefer)
				if err == nil {
					assert.Equal(t, tt.itag, f.itag)
					assert.Equal(t, tt.container, f.container)
					assert.Equal(t, tt.codec, f.codec)
				}
			}
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestResolve(t *testing.T) {
	st := testenv.NewSteps(t)
	f := newFakeYT(t, 2_000_000)
	r := New(Options{Base: f.URL})
	hits := func() int { return f.get(func(f *fakeYT) int { return f.playerHits }) }

	st.Step("what is not a video id is never asked")
	for _, id := range []string{"", "short", "has space!!", "../etc/pass", "AAAAAAAAAAAA"} {
		_, err := r.Resolve(t.Context(), id, PreferOpus)
		assert.Error(st, err, id)
	}
	_, ok := r.Loudness(testVideoID)
	assert.False(st, ok)
	assert.Zero(st, hits())

	st.Step("plays of one video share one extraction")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			assert.NoError(st, err)
		})
	}
	wg.Wait()
	assert.Equal(st, 1, hits())
	assert.Equal(st, 1, f.get(func(f *fakeYT) int { return f.visitorHits }))

	st.Step("the format has what the proxy needs, asked with a visitor")
	got, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(st, err)
	assert.Equal(st, 251, got.Itag)
	assert.Equal(st, "webm", got.Container)
	assert.Equal(st, int64(2_000_000), got.Length)
	assert.Equal(st, 48000, got.SampleRate)
	assert.InDelta(st, 318.2, got.Duration, 0.1)
	assert.WithinDuration(st, time.Now().Add(5*time.Hour), got.Expires, time.Minute)
	require.NotNil(st, got.LoudnessDB)
	assert.Equal(st, []string{"CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D"}, f.visitorSeen)
	db, ok := r.Loudness(testVideoID)
	require.True(st, ok)
	assert.InDelta(st, *got.LoudnessDB, db, 0.001)
	assert.Equal(st, 1, hits())

	st.Step("a URL the media host refuses gets a new visitor")
	f.set(func(f *fakeYT) { f.fail403 = 1 })
	_, err = r.Resolve(t.Context(), "AAAAAAAAAAA", PreferOpus)
	require.NoError(st, err)
	assert.Equal(st, 3, hits())
	assert.Equal(st, 2, f.get(func(f *fakeYT) int { return f.visitorHits }))

	st.Step("the cache stays bounded")
	r.mu.Lock()
	full := r.cache[cacheKey{testVideoID, PreferOpus}]
	for i := range maxCacheItems {
		r.cache[cacheKey{fmt.Sprintf("filler%05d", i), PreferOpus}] = full
	}
	r.mu.Unlock()
	aac, err := r.Resolve(t.Context(), "BBBBBBBBBBB", PreferAAC)
	require.NoError(st, err)
	assert.Equal(st, "m4a", aac.Container)
	r.mu.Lock()
	defer r.mu.Unlock()
	assert.LessOrEqual(st, len(r.cache), maxCacheItems)
}

// What yt-dlp can't help with isn't given to it.
func TestYtDlpRunsOnlyWhenItMayHelp(t *testing.T) {
	tests := []struct {
		name, body string
		is         error
		runs       bool
		asked      int // player requests
	}{
		{"removed", `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable\u0007"}}`, ErrUnavailable, false, 1},
		// The shape the visionos client gets for an age-restricted song, scrubbed.
		{"age gate", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age","desktopLegacyAgeGateReason":1,"errorScreen":{"playerErrorMessageRenderer":{"reason":{"simpleText":"Sign in to confirm your age"}}}},"videoDetails":{"videoId":"` + testVideoID + `"}}`, source.ErrAgeRestricted, false, 1},
		{"age gate without its reason", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","desktopLegacyAgeGateReason":1}}`, source.ErrAgeRestricted, false, 1},
		{"age verification", `{"playabilityStatus":{"status":"AGE_VERIFICATION_REQUIRED","reason":"Age verification required"}}`, source.ErrAgeRestricted, false, 1},
		{"bot check", botCheck, source.ErrBotCheck, true, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeYT(t, 2_000_000)
			f.set(func(f *fakeYT) { f.playerBody = tt.body })
			ran := filepath.Join(t.TempDir(), "ran")
			_, err := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "touch "+ran+"; exit 1")}).Resolve(t.Context(), testVideoID, PreferOpus)
			require.ErrorIs(t, err, tt.is)
			assert.NotContains(t, err.Error(), "\a")
			_, statErr := os.Stat(ran)
			assert.Equal(t, tt.runs, statErr == nil)
			assert.Equal(t, tt.asked, f.get(func(f *fakeYT) int { return f.playerHits }))
		})
	}
	t.Run("without it, it is asked for", func(t *testing.T) {
		f := blockedYT(t)
		f.set(func(f *fakeYT) { f.playerBody = signInWall })
		_, err := New(Options{Base: f.URL}).Resolve(t.Context(), testVideoID, PreferOpus)
		require.ErrorIs(t, err, source.ErrNeedsYtDlp)
		assert.Equal(t, 3, f.get(func(f *fakeYT) int { return f.playerHits }), "one retry with a new session, then the second client")
	})
	t.Run("network trouble is not asked of it", func(t *testing.T) {
		_, err := New(Options{Base: "http://127.0.0.1:1"}).Resolve(t.Context(), testVideoID, PreferOpus)
		require.Error(t, err)
		assert.NotErrorIs(t, err, source.ErrNeedsYtDlp)
		assert.NotContains(t, err.Error(), "127.0.0.1:1/")
	})
}

// fakeYtDlp writes an executable that stands in for yt-dlp.
func fakeYtDlp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "yt-dlp")
	require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	return p
}

// signInWall refuses the native path for a reason that says nothing about the connection.
const signInWall = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Please sign in"}}`

const botCheck = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`

// blockedYT is a service whose player endpoint refuses, so the native path fails.
func blockedYT(t *testing.T) *fakeYT {
	t.Helper()
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) { f.playerBody = botCheck })
	return f
}

func TestResolveFallsBackToYtDlpWithArgvOnly(t *testing.T) {
	f := blockedYT(t)
	args := filepath.Join(t.TempDir(), "args")
	script := fakeYtDlp(t, fmt.Sprintf(`printf '%%s\n' "$@" > %s
cat <<'EOF'
{"url":"%s","ext":"webm","acodec":"opus","abr":130.5,"asr":48000,"filesize":%d,"duration":318.2,"http_headers":{"User-Agent":"ua-from-ytdlp"}}
EOF`, args, f.mediaURL(251), len(f.data)))
	got, err := New(Options{Base: f.URL, YtDlp: script}).Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Equal(t, "webm", got.Container)
	assert.Equal(t, "opus", got.Codec)
	assert.Equal(t, 130500, got.Bitrate)
	assert.Equal(t, "ua-from-ytdlp", got.UserAgent)
	assert.Equal(t, int64(len(f.data)), got.Length)
	raw, err := os.ReadFile(args)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	assert.Equal(t, "bestaudio[ext=m4a]/bestaudio", ytdlpSelector(PreferAAC))
	assert.Equal(t, []string{"--ignore-config", "-J", "--no-warnings", "--no-playlist", "-f", "bestaudio[acodec=opus]/bestaudio", "--", "https://music.youtube.com/watch?v=" + testVideoID}, lines, "no cookies and nothing else of an account")
}

func TestResolveYtDlpFailuresAreCodedAndBounded(t *testing.T) {
	f := blockedYT(t)
	f.set(func(f *fakeYT) { f.playerBody = signInWall })
	tests := []struct {
		name        string
		script      string
		timeout     time.Duration
		unavailable bool
	}{
		{"exits with an error", `exit 1`, 0, false},
		{"not json", `echo nope`, 0, false},
		{"output over the cap", `head -c 9000000 /dev/zero | tr '\0' 'a'`, 0, false},
		{"hangs", `exec sleep 30`, 300 * time.Millisecond, false},
		{"url on a foreign host", `echo '{"url":"https://evil.example/x?clen=2000000","ext":"webm","filesize":2000000}'`, 0, false},
		{"no URL at all", `echo '{"ext":"webm","filesize":2000000}'`, 0, false},
		{"length unknown", fmt.Sprintf(`echo '{"requested_formats":[{"url":"%s/videoplayback"}],"ext":"m4a"}'`, f.URL), 0, false},
		{"format the app can't read", fmt.Sprintf(`echo '{"url":"%s","ext":"flac","filesize":2000000}'`, f.mediaURL(251)), 0, false},
		{"video removed", `echo 'ERROR: [youtube] x: Video unavailable' >&2; exit 1`, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, tt.script)})
			if tt.timeout > 0 {
				r.ytdlpTimeout = tt.timeout
			}
			start := time.Now()
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.Less(t, time.Since(start), 10*time.Second)
			assert.Equal(t, tt.unavailable, errors.Is(err, ErrUnavailable), err.Error())
			assert.Equal(t, !tt.unavailable, errors.Is(err, source.ErrStreamRefused), err.Error())
		})
	}
}

func TestParsePlayerReadsLooseFields(t *testing.T) {
	body := func(audio string) []byte {
		return []byte(`{"playabilityStatus":{"status":"OK"},"playerConfig":{"audioConfig":` + audio + `},"streamingData":{"adaptiveFormats":[` +
			`{"itag":140,"mimeType":"audio/mp4; codecs=\"mp4a\"","url":"https://x.googlevideo.com/v?clen=9&dur=12.5","bitrate":null,"contentLength":"1.5e6","audioSampleRate":{}}]}}`)
	}
	for audio, want := range map[string]float64{
		`{"perceptualLoudnessDb":-7}`:                          7,
		`{"perceptualLoudnessDb":-7,"loudnessTargetLkfs":-10}`: 3,
		`{"loudnessDb":2,"perceptualLoudnessDb":-7}`:           2,
	} {
		info, err := parsePlayer(body(audio), testVideoID, time.Now())
		require.NoError(t, err, audio)
		f, err := info.pick(PreferOpus)
		require.NoError(t, err, audio)
		assert.Equal(t, int64(1_500_000), f.length, "a number in an unexpected shape still reads")
		assert.Equal(t, nominalBitrate[140], f.bitrate)
		assert.Zero(t, f.sampleRate, "and a field of an unexpected type is absent")
		assert.InDelta(t, 12.5, f.duration, 0.01)
		require.NotNil(t, f.loudness, audio)
		assert.InDelta(t, want, *f.loudness, 0.001, audio)
	}
}

// A limited account is told so, though the line starts like a removed video's.
func TestARateLimitIsNotAnUnavailableVideo(t *testing.T) {
	err := ytdlpFailure("ERROR: [youtube] x: Video unavailable. This content isn't available, try again later. Your account has been rate-limited by YouTube for up to an hour.\n")
	assert.ErrorIs(t, err, source.ErrTooManyRequests)
	assert.NotErrorIs(t, err, ErrUnavailable)
}
