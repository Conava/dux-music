package ytmusic

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// keptDiscovery is a German kindDiscovery keeping its kinds in path.
func keptDiscovery(t *testing.T, k *kindTube, path, account string) (*discovery, *kindClock) {
	t.Helper()
	d, clock := kindDiscovery(t, k, "de", "")
	d.kinds.keepIn(path, account, "de")
	d.loadWait = testenv.Wait
	return d, clock
}

func TestKindsOutlastARestart(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	s := testenv.NewSteps(t)
	k := &kindTube{routes: recordedHome, localize: germanHome}
	srv := httptest.NewServer(k)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	env := source.Env{Secrets: &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=s; SAPISID=abc"}},
		CacheDir: t.TempDir(), StateDir: state}
	start := func() *Source {
		src, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true,
			Config: map[string]any{source.ConfigHideAI: false, "username": "dani@example.org"}}, env, srv.URL)
		require.NoError(s, err)
		t.Cleanup(func() { _ = src.Close() })
		src.refGrace, src.loadWait = testenv.Wait, testenv.Wait
		return src
	}

	s.Step("what is learned is kept, without header texts or account data")
	first := start()
	require.Equal(s, recordedKinds, shelfKindList(recommend(t, first.discovery)))
	require.NoError(s, first.Close())
	path := filepath.Join(state, "servers", "yt.kinds.json")
	info, err := os.Stat(path)
	require.NoError(s, err)
	assert.Equal(s, os.FileMode(0o600), info.Mode().Perm())
	data, err := os.ReadFile(path)
	require.NoError(s, err)
	for _, secret := range []string{"dani", "@", "SAPISID", "abc", "Songmixe", "Vergessene"} {
		assert.NotContains(s, string(data), secret)
	}

	s.Step("the first answer after a restart has the kinds without asking in English")
	read := k.english()
	second := start()
	assert.Equal(s, recordedKinds, shelfKindList(recommend(t, second.discovery)))
	assert.Equal(s, read, k.english())
	require.NoError(s, second.Close())

	s.Step("closing keeps a read that taught nothing, as saving the library does")
	k.set(func() {
		k.routes = map[string]string{"browse FEmusic_home": homeJSON(t, testShelf{title: "Neu", items: []string{"n"}})}
		k.failEn = true
	})
	third := start()
	recommend(t, third.discovery)
	require.Equal(s, read+1, k.english())
	require.NoError(s, third.Close())
	k.set(func() { k.failEn = false })
	recommend(t, start().discovery)
	assert.Equal(s, read+1, k.english(), "its back-off still holds")
}

func TestAnUnusableKindsFileCountsAsAbsent(t *testing.T) {
	good := filepath.Join(t.TempDir(), "good.json")
	d, _ := keptDiscovery(t, &kindTube{routes: recordedHome, localize: germanHome}, good, "mine")
	recommend(t, d)
	d.work.Close(testenv.Wait)
	valid, err := os.ReadFile(good)
	require.NoError(t, err)
	edit := func(old, new string) []byte {
		require.Contains(t, string(valid), old)
		return []byte(strings.Replace(string(valid), old, new, 1))
	}

	for _, tt := range []struct {
		name string
		data []byte
		// kept says the file is still as it was afterwards.
		usable, kept bool
	}{
		{"as written", valid, true, true},
		{"damaged", valid[:len(valid)/2], false, true},
		{"oversized", append([]byte(strings.Repeat(" ", maxKindsFile)), valid...), false, true},
		{"from a newer version", edit(`"version":1`, `"version":2`), false, true},
		{"without a version", edit(`"version":1`, `"version":0`), false, true},
		{"of another account", edit(`"account":"mine"`, `"account":"theirs"`), false, false},
		{"of another language", edit(`"lang":"de"`, `"lang":"fr"`), false, false},
		{"names that are no kinds", []byte(strings.ReplaceAll(string(valid), `":"song-mixes"`, `":"Song <mixes>"`)), false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "k.json")
			require.NoError(t, os.WriteFile(path, tt.data, 0o600))
			// failing, so nothing new is written over the file
			k := &kindTube{routes: recordedHome, localize: germanHome, failEn: true}
			d, _ := keptDiscovery(t, k, path, "mine")
			got := recommend(t, d)
			assert.Equal(t, tt.usable, got[0].Kind == "song-mixes", "kind %q", got[0].Kind)
			assert.Equal(t, !tt.usable, k.english() > 0)
			d.work.Close(testenv.Wait)
			after, err := os.ReadFile(path)
			if !tt.kept {
				assert.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			assert.Equal(t, string(tt.data), string(after))
			if tt.name == "from a newer version" {
				d.kinds.flush()
				after, err = os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, string(tt.data), string(after), "a newer file is never written over")
			}
		})
	}
}

func TestTheDaysReadsAndPausesOutlastARestart(t *testing.T) {
	s := testenv.NewSteps(t)
	path := filepath.Join(t.TempDir(), "k.json")
	titled := func(title string) string { return homeJSON(t, testShelf{title: title, items: []string{"a"}}) }
	k := &kindTube{
		routes: map[string]string{"browse FEmusic_home": titled("Nur hier")},
		en:     map[string]string{"browse FEmusic_home": homeJSON(t, testShelf{title: "Only there", items: []string{"b"}})},
	}
	first, clock := keptDiscovery(t, k, path, "mine")

	s.Step("a read that taught nothing writes nothing")
	recommend(t, first)
	require.Equal(s, 1, k.english())
	first.work.Wait()
	assert.NoFileExists(s, path)

	s.Step("closing keeps its pause")
	first.kinds.flush()
	second, later := keptDiscovery(t, k, path, "mine")
	later.advance(11 * time.Minute)
	recommend(t, second)
	assert.Equal(s, 1, k.english())

	s.Step("closing keeps the day's count")
	for i := 1; i < maxDailyReferenceReads; i++ {
		k.set(func() { k.routes["browse FEmusic_home"] = titled("Titel " + strconv.Itoa(i)) })
		clock.advance(11 * time.Minute)
		recommend(t, first)
	}
	require.Equal(s, maxDailyReferenceReads, k.english())
	first.work.Wait()
	first.kinds.flush()
	k.set(func() { k.routes["browse FEmusic_home"] = titled("Noch einer") })
	third, latest := keptDiscovery(t, k, path, "mine")
	latest.advance(2 * time.Hour)
	recommend(t, third)
	assert.Equal(s, maxDailyReferenceReads, k.english())
}

func TestAHangingDiskDoesNotHoldTheShelvesBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.json")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	k := &kindTube{routes: recordedHome, localize: germanHome}
	d, _ := keptDiscovery(t, k, path, "mine")
	// lets the stuck read end before the discovery closes
	t.Cleanup(func() {
		w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if assert.NoError(t, err) {
			_ = w.Close()
		}
	})
	d.loadWait = time.Millisecond

	got := recommend(t, d)
	require.Len(t, got, len(recordedKinds))
	assert.Empty(t, got[0].Kind)
	assert.Zero(t, k.english(), "the day's count isn't known yet")
}

func TestAccountMarkTellsAccountsApartWithoutNamingThem(t *testing.T) {
	base := map[string]any{"username": "dani@example.org", configAccountKey: "g1:", configAccountIndex: 0.0}
	with := func(key string, v any) map[string]any {
		out := map[string]any{"username": "dani@example.org", configAccountKey: "g1:", configAccountIndex: 0.0}
		out[key] = v
		return out
	}
	mark := accountMark(base)
	assert.Equal(t, mark, accountMark(with(configAccountIndex, 2.0)), "the browser's sign-in order moved")
	assert.NotEqual(t, mark, accountMark(with(configAccountKey, "g2:")))
	assert.NotEqual(t, mark, accountMark(with("username", "robin")))
	assert.NotEqual(t, mark, accountMark(with(source.ConfigAnonymous, true)))
	assert.NotEqual(t, accountMark(map[string]any{configAccountIndex: 0.0}), accountMark(map[string]any{configAccountIndex: 1.0}))
	assert.Regexp(t, "^[0-9a-f]{32}$", mark)
}

// An unlisted title's slug may appear; an artist's name from an artist's shelf
// and account data don't.
func TestTheKindsFileNamesNoArtistShelfAndNoAccount(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	shelves := func(mixes, mix, similar string) string {
		return homeJSON(t,
			testShelf{title: "Radiohead", browseID: "UCradio", pageType: "MUSIC_PAGE_TYPE_ARTIST", items: []string{"r"}},
			testShelf{title: mix, items: []string{"m"}},
			testShelf{title: mixes, items: []string{"s"}},
			testShelf{title: "Muse", strapline: similar, items: []string{"u"}},
		)
	}
	k := &kindTube{
		routes: map[string]string{"browse FEmusic_home": shelves("Songmixe", "Dein Mix", "ÄHNLICH WIE")},
		en:     map[string]string{"browse FEmusic_home": shelves("Song mixes", "Your mix", "SIMILAR TO")},
	}
	srv := httptest.NewServer(k)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	env := source.Env{Secrets: &coreSecrets{vals: map[string]string{"yt/" + source.SecretCookies: "SID=sess1; SAPISID=sess2"}},
		CacheDir: t.TempDir(), StateDir: state}
	want := []string{"artist", "your-mix", "song-mixes", "similar"}
	start := func() *Source {
		src, err := build(source.Library{ID: "yt", Kind: Kind, Name: "YouTube Music", Enabled: true, Config: map[string]any{
			source.ConfigHideAI: false, "username": "dani@example.org", configAccountKey: "g12345:"}}, env, srv.URL)
		require.NoError(t, err)
		t.Cleanup(func() { _ = src.Close() })
		src.refGrace, src.loadWait = testenv.Wait, testenv.Wait
		return src
	}
	first := start()
	require.Equal(t, want, shelfKindList(recommend(t, first.discovery)))
	require.NoError(t, first.Close())

	data, err := os.ReadFile(filepath.Join(state, "servers", "yt.kinds.json"))
	require.NoError(t, err)
	for _, secret := range []string{"radiohead", "muse", "dani", "example.org", "g12345", "sess1", "sess2", "SAPISID"} {
		assert.NotContains(t, strings.ToLower(string(data)), strings.ToLower(secret))
	}
	var st kindsState
	require.NoError(t, json.Unmarshal(data, &st))
	assert.ElementsMatch(t, []string{"artist", "your-mix", "song-mixes", "similar"}, slices.Collect(maps.Values(st.Headers)))

	read := k.english()
	assert.Equal(t, want, shelfKindList(recommend(t, start().discovery)))
	assert.Equal(t, read, k.english())
}
