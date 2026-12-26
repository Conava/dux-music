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

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/Conava/dux-music/core/internal/testenv"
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

func TestParsePlayerUnplayableVideos(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		unavailable bool
	}{
		{"removed", `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`, true},
		{"region", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"The uploader has not made this video available in your country"}}`, true},
		{"bot check", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`, false},
		{"another video answered", `{"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"AAAAAAAAAAA"},"streamingData":{"adaptiveFormats":[]}}`, false},
		{"not json", `<html>`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePlayer([]byte(tt.body), testVideoID, time.Now())
			require.Error(t, err)
			assert.Equal(t, tt.unavailable, errors.Is(err, ErrUnavailable))
		})
	}
}

func TestResolveNativeReturnsAFormatTheProxyCanUseAndRemembersItsLoudness(t *testing.T) {
	st := testenv.NewSteps(t)
	f := newFakeYT(t, 2_000_000)
	r := New(Options{Base: f.URL})

	st.Step("loudness is unknown before the video is resolved")
	_, ok := r.Loudness(testVideoID)
	assert.False(st, ok)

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

	st.Step("its loudness is known without asking again")
	db, ok := r.Loudness(testVideoID)
	require.True(st, ok)
	assert.InDelta(st, *got.LoudnessDB, db, 0.001)
	assert.Equal(st, 1, f.get(func(f *fakeYT) int { return f.playerHits }))
}

func TestResolveSharesOneExtractionAndCachesIt(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	r := New(Options{Base: f.URL})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Equal(t, 1, f.get(func(f *fakeYT) int { return f.playerHits }))
	assert.Equal(t, 1, f.get(func(f *fakeYT) int { return f.visitorHits }))
}

func TestResolveRejectsAnIdThatIsNotAVideoId(t *testing.T) {
	r := New(Options{Base: "http://127.0.0.1:1"})
	for _, id := range []string{"", "short", "has space!!", "../etc/pass", "AAAAAAAAAAAA"} {
		_, err := r.Resolve(t.Context(), id, PreferOpus)
		assert.Error(t, err, id)
	}
}

func TestResolveRotatesTheVisitorWhenTheProbeIsRefused(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) { f.fail403 = 1 }) // the first probe
	r := New(Options{Base: f.URL})
	_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Equal(t, 2, f.get(func(f *fakeYT) int { return f.playerHits }))
	assert.Equal(t, 2, f.get(func(f *fakeYT) int { return f.visitorHits }))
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

func TestResolveWithoutYtDlpAsksForIt(t *testing.T) {
	f := blockedYT(t)
	f.set(func(f *fakeYT) { f.playerBody = signInWall })
	_, err := New(Options{Base: f.URL}).Resolve(t.Context(), testVideoID, PreferOpus)
	require.Error(t, err)
	assert.True(t, errors.Is(err, source.ErrNeedsYtDlp), err.Error())
	assert.Equal(t, 3, f.get(func(f *fakeYT) int { return f.playerHits }), "one retry with a new session, then the second client")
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

func TestResolveNetworkTroubleIsNotAskedOfYtDlp(t *testing.T) {
	r := New(Options{Base: "http://127.0.0.1:1"})
	_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
	require.Error(t, err)
	assert.False(t, errors.Is(err, source.ErrNeedsYtDlp))
	assert.NotContains(t, err.Error(), "127.0.0.1:1/")
}

func TestResolveUnavailableVideoIsAPlainError(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) {
		f.playerBody = `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable\u0007"}}`
	})
	_, err := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "exit 9")}).Resolve(t.Context(), testVideoID, PreferOpus)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUnavailable))
	assert.NotContains(t, err.Error(), "\a")
	assert.Equal(t, 1, f.get(func(f *fakeYT) int { return f.playerHits }), "no retry and no yt-dlp")
}

func TestResolveAgeRestrictedVideoIsCodedWithoutYtDlp(t *testing.T) {
	tests := []struct {
		name string
		body string
		age  bool
	}{
		// The shape the visionos client gets for an age-restricted song, scrubbed.
		{"age gate", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age","desktopLegacyAgeGateReason":1,"errorScreen":{"playerErrorMessageRenderer":{"reason":{"simpleText":"Sign in to confirm your age"}}}},"videoDetails":{"videoId":"` + testVideoID + `"}}`, true},
		{"age gate without its reason", `{"playabilityStatus":{"status":"LOGIN_REQUIRED","desktopLegacyAgeGateReason":1}}`, true},
		{"age verification", `{"playabilityStatus":{"status":"AGE_VERIFICATION_REQUIRED","reason":"Age verification required"}}`, true},
		{"bot check", botCheck, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeYT(t, 2_000_000)
			f.set(func(f *fakeYT) { f.playerBody = tt.body })
			ran := filepath.Join(t.TempDir(), "ran")
			_, err := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "touch "+ran+"; exit 1")}).Resolve(t.Context(), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.Equal(t, tt.age, errors.Is(err, source.ErrAgeRestricted), err.Error())
			_, statErr := os.Stat(ran)
			assert.Equal(t, tt.age, errors.Is(statErr, os.ErrNotExist), "yt-dlp runs only when it may help")
			if tt.age {
				assert.Equal(t, 1, f.get(func(f *fakeYT) int { return f.playerHits }), "a new visitor gets the same gate")
			}
		})
	}
}
