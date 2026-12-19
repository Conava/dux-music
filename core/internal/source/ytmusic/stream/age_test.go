package stream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ageGate    = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm your age","desktopLegacyAgeGateReason":1}}`
	testCookie = "SAPISID=sapisid-secret; __Secure-3PAPISID=3p-secret; SID=sid-secret"
	fakeDeno   = "/opt/fake/bin/deno"
)

// ageYT is a service that age-gates the native player.
func ageYT(t *testing.T) *fakeYT {
	t.Helper()
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) { f.playerBody = ageGate })
	return f
}

// recordingYtDlp is a yt-dlp that keeps what it was given under dir and
// answers with a playable format.
func recordingYtDlp(t *testing.T, f *fakeYT, dir string) string {
	t.Helper()
	return fakeYtDlp(t, fmt.Sprintf(`printf '%%s\n' "$@" > %[1]s/args
file=""; prev=""
for a in "$@"; do [ "$prev" = "--cookies" ] && file="$a"; prev="$a"; done
printf '%%s' "$file" > %[1]s/cookiepath
stat -c %%a "$file" > %[1]s/mode
stat -c %%a "$(dirname "$file")" > %[1]s/dirmode
cat "$file" > %[1]s/content
echo "rotated" >> "$file"
cat <<'EOF'
{"url":"%[2]s","ext":"webm","acodec":"opus","abr":130.5,"asr":48000,"filesize":%[3]d,"duration":318.2}
EOF`, dir, f.mediaURL(251), len(f.data)))
}

// dueCtx is the context of a track that plays now.
func dueCtx(t *testing.T) context.Context { return source.WithUrgency(t.Context(), source.Due) }

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

func TestAgeGatedVideoPlaysThroughYtDlpWithTheSessionInAPrivateFile(t *testing.T) {
	f := ageYT(t)
	dir := t.TempDir()
	r := New(Options{Base: f.URL, YtDlp: recordingYtDlp(t, f, dir), JSRuntime: fakeDeno, Session: func() string { return testCookie }})
	before := time.Now()
	got, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Equal(t, "webm", got.Container)

	args := strings.Split(strings.TrimSpace(readFile(t, dir, "args")), "\n")
	path := readFile(t, dir, "cookiepath")
	assert.Contains(t, args, "--cookies")
	assert.Contains(t, args, "--js-runtimes")
	assert.Contains(t, args, "deno:"+fakeDeno)
	assert.Equal(t, "https://music.youtube.com/watch?v="+testVideoID, args[len(args)-1])
	assert.NotContains(t, strings.Join(args, "\n"), "secret", "the session reaches yt-dlp only through the file")

	assert.Equal(t, "600", strings.TrimSpace(readFile(t, dir, "mode")))
	assert.Equal(t, "700", strings.TrimSpace(readFile(t, dir, "dirmode")))
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "the file is gone after the run")
	_, statErr = os.Stat(filepath.Dir(path))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "and its directory")

	type row struct{ name, value string }
	var rows []row
	lines := strings.Split(strings.TrimRight(readFile(t, dir, "content"), "\n"), "\n")
	require.Equal(t, "# Netscape HTTP Cookie File", lines[0])
	for _, l := range lines[1:] {
		c := strings.Split(l, "\t")
		require.Len(t, c, 7, l)
		assert.Equal(t, []string{".youtube.com", "TRUE", "/", "TRUE"}, c[:4])
		exp, err := strconv.ParseInt(c[4], 10, 64)
		require.NoError(t, err)
		assert.Greater(t, exp, before.Unix(), "a zero expiry would read as expired")
		rows = append(rows, row{c[5], c[6]})
	}
	assert.Equal(t, []row{{"SAPISID", "sapisid-secret"}, {"__Secure-3PAPISID", "3p-secret"}, {"SID", "sid-secret"}}, rows)
}

// yt-dlp's rotated session cookies reach Rotated; other cookies don't.
func TestYtDlpRotationsReachTheSession(t *testing.T) {
	for name, tc := range map[string]struct {
		edit string // shell run on the cookies file as $file
		want []string
	}{
		"a rotated cookie": {edit: `sed -i 's/\tsid-secret$/\tsid-rotated/' "$file"
printf '.google.com\tTRUE\t/\tTRUE\t0\tSAPISID\tgoogle\n.youtube.com\tTRUE\t/\tTRUE\t0\tNEW\tx\n' >> "$file"`,
			want: []string{"SID=sid-rotated"}},
		"nothing changed": {edit: ":"},
	} {
		t.Run(name, func(t *testing.T) {
			f := ageYT(t)
			ytdlp := fakeYtDlp(t, fmt.Sprintf(`file=""; prev=""
for a in "$@"; do [ "$prev" = "--cookies" ] && file="$a"; prev="$a"; done
%s
cat <<'EOF'
{"url":"%s","ext":"webm","acodec":"opus","abr":130.5,"asr":48000,"filesize":%d,"duration":318.2}
EOF`, tc.edit, f.mediaURL(251), len(f.data)))
			var got []string
			r := New(Options{Base: f.URL, YtDlp: ytdlp, JSRuntime: fakeDeno, Session: func() string { return testCookie },
				Rotated: func(h string) { got = append(got, h) }})
			_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAgeGatedVideoWithoutASessionNeverRunsYtDlp(t *testing.T) {
	for name, session := range map[string]func() string{"no hook": nil, "anonymous library": func() string { return "" }} {
		t.Run(name, func(t *testing.T) {
			f := ageYT(t)
			ran := filepath.Join(t.TempDir(), "ran")
			r := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "touch "+ran+"; exit 1"), JSRuntime: fakeDeno, Session: session})
			_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.ErrorIs(t, err, source.ErrAgeRestricted)
			assert.NoFileExists(t, ran)
		})
	}
}

func TestAgeGatedVideoWithoutAJSRuntimeSaysWhatIsMissing(t *testing.T) {
	f := ageYT(t)
	ran := filepath.Join(t.TempDir(), "ran")
	r := New(Options{Base: f.URL, YtDlp: fakeYtDlp(t, "touch "+ran+"; exit 1"), Session: func() string { return testCookie }})
	_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
	require.Error(t, err)
	assert.ErrorIs(t, err, source.ErrNeedsJSRuntime)
	assert.NotErrorIs(t, err, source.ErrAgeRestricted)
	assert.NoFileExists(t, ran)
}

func TestAgeGatedVideoWithoutYtDlpAsksForIt(t *testing.T) {
	r := New(Options{Base: ageYT(t).URL, JSRuntime: fakeDeno, Session: func() string { return testCookie }})
	_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
	assert.ErrorIs(t, err, source.ErrNeedsYtDlp)
}

func TestOtherFailuresStillRunYtDlpWithoutTheSession(t *testing.T) {
	f := blockedYT(t)
	dir := t.TempDir()
	script := fakeYtDlp(t, fmt.Sprintf(`printf '%%s\n' "$@" > %s/args
echo '{"url":"%s","ext":"webm","filesize":%d}'`, dir, f.mediaURL(251), len(f.data)))
	r := New(Options{Base: f.URL, YtDlp: script, JSRuntime: fakeDeno, Session: func() string { return testCookie }})
	_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
	require.NoError(t, err)
	args := readFile(t, dir, "args")
	assert.NotContains(t, args, "--cookies")
	assert.NotContains(t, args, "--js-runtimes")
}

func TestAgeGatedFailuresAndTimeoutsLeaveNoFileAndNoCookieInTheError(t *testing.T) {
	tests := []struct {
		name, script string
		timeout      time.Duration
	}{
		{"fails", `echo "SAPISID=sapisid-secret" >&2; exit 1`, 0},
		{"hangs", `exec sleep 30`, 300 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen := filepath.Join(t.TempDir(), "path")
			script := fakeYtDlp(t, `prev=""; for a in "$@"; do [ "$prev" = "--cookies" ] && printf '%s' "$a" > `+seen+`; prev="$a"; done
`+tt.script)
			r := New(Options{Base: ageYT(t).URL, YtDlp: script, JSRuntime: fakeDeno, Session: func() string { return testCookie }})
			if tt.timeout > 0 {
				r.ytdlpTimeout = tt.timeout
			}
			_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret")
			assert.False(t, errors.Is(err, ErrUnavailable))
			path, rerr := os.ReadFile(seen)
			require.NoError(t, rerr)
			assert.NoFileExists(t, string(path))
		})
	}
}

func TestSessionWithUnusableCookiesIsNotPassedOn(t *testing.T) {
	for name, c := range map[string]string{"tab in a value": "SAPISID=a\tb", "newline": "SAPISID=a\nSID=b", "no pair": "nonsense"} {
		t.Run(name, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			r := New(Options{Base: ageYT(t).URL, YtDlp: fakeYtDlp(t, "touch "+ran), JSRuntime: fakeDeno, Session: func() string { return c }})
			_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
			assert.ErrorIs(t, err, source.ErrStreamRefused)
			assert.NoFileExists(t, ran)
		})
	}
}

func TestCookieFileLivesUnderTheRuntimeDirWhenThereIsOne(t *testing.T) {
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	path, remove, err := writeCookieFile("x")
	require.NoError(t, err)
	defer remove()
	assert.Equal(t, run, filepath.Dir(filepath.Dir(path)))

	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(run, "missing"))
	path, remove2, err := writeCookieFile("x")
	require.NoError(t, err)
	defer remove2()
	assert.Equal(t, os.TempDir(), filepath.Dir(filepath.Dir(path)), "falls back to the temp directory")
}

func TestStaleCookieDirsAreThoseWithoutTheirProcess(t *testing.T) {
	root := t.TempDir()
	self, started := os.Getpid(), startTime(os.Getpid())
	require.NotZero(t, started)
	dirs := map[string]bool{ // name: kept
		fmt.Sprintf("%s%d-%d-1", cookieDirPrefix, self, started):   true,
		fmt.Sprintf("%s%d-%d-2", cookieDirPrefix, self, started-1): false, // the id is in use again
		fmt.Sprintf("%s%d-%d-3", cookieDirPrefix, 1<<30, started):  false,
		cookieDirPrefix + "old-name":                               false,
		"unrelated":                                                true,
	}
	for name := range dirs {
		require.NoError(t, os.Mkdir(filepath.Join(root, name), 0o700))
	}
	removeStaleIn(root)
	for name, kept := range dirs {
		_, err := os.Stat(filepath.Join(root, name))
		assert.Equal(t, kept, err == nil, name)
	}
}

func TestAgeGatedRunUsesTheSessionAsItIsNow(t *testing.T) {
	f := ageYT(t)
	dir := t.TempDir()
	cookie := "SAPISID=first"
	r := New(Options{Base: f.URL, YtDlp: recordingYtDlp(t, f, dir), JSRuntime: fakeDeno, Session: func() string { return cookie }})
	r.conn.signed.gap = 0
	_, err := r.Resolve(dueCtx(t), testVideoID, PreferOpus)
	require.NoError(t, err)
	assert.Contains(t, readFile(t, dir, "content"), "\tSAPISID\tfirst\n")

	cookie = "SAPISID=rotated"
	_, err = r.Resolve(dueCtx(t), "AAAAAAAAAAA", PreferOpus)
	require.NoError(t, err)
	assert.Contains(t, readFile(t, dir, "content"), "\tSAPISID\trotated\n")
}
