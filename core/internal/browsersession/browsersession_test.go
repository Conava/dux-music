package browsersession

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-player/core/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.ShortTempDir()
	os.Exit(m.Run())
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func testEnv(t *testing.T) Env {
	home := t.TempDir()
	return Env{Home: home, ConfigHome: filepath.Join(home, ".config"), DataHome: filepath.Join(home, ".local/share"), TempDir: t.TempDir()}
}

type ffCookie struct {
	host, name, value, origin string
	expiry                    int64
}

// firefoxDB writes a cookie database in WAL mode and leaves the writer open,
// so the rows only exist in the -wal file, as with a running browser.
func firefoxDB(t *testing.T, dir string, cookies []ffCookie) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "cookies.sqlite")+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE moz_cookies (host TEXT, name TEXT, value TEXT, path TEXT, expiry INTEGER, isSecure INTEGER, isHttpOnly INTEGER, originAttributes TEXT NOT NULL DEFAULT '')`)
	require.NoError(t, err)
	for _, c := range cookies {
		_, err = db.Exec(`INSERT INTO moz_cookies (host, name, value, path, expiry, isSecure, isHttpOnly, originAttributes) VALUES (?, ?, ?, '/', ?, 1, 0, ?)`,
			c.host, c.name, c.value, c.expiry, c.origin)
		require.NoError(t, err)
	}
}

func profilesIni(t *testing.T, root, dirName string) {
	write(t, filepath.Join(root, "profiles.ini"), fmt.Sprintf("[Profile0]\nName=main\nIsRelative=1\nPath=%s\nDefault=1\n\n[General]\nVersion=2\n", dirName))
}

func names(cs []Cookie) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

// Cookies come out of a running browser's WAL, for the asked domains only,
// from the default container, unexpired; the profile files stay untouched.
func TestFirefoxFamilyProfilesAndCookies(t *testing.T) {
	future := time.Now().Add(time.Hour)
	rows := []ffCookie{
		{".youtube.com", "SID", "s1", "", future.Unix()},
		{"music.youtube.com", "SAPISID", "s2", "", future.UnixMilli()},
		{".youtube.com", "OLD", "x", "", time.Now().Add(-time.Hour).Unix()},
		{".youtube.com", "BOX", "x", "^userContextId=2", future.Unix()},
		{".example.com", "OTHER", "x", "", future.Unix()},
		{".notyoutube.com", "LOOKALIKE", "x", "", future.Unix()},
	}
	for _, tc := range []struct{ browser, rel string }{
		{"zen", ".zen"},
		{"zen", ".config/zen"},
		{"librewolf", ".librewolf"},
		{"firefox", ".var/app/org.mozilla.firefox/.mozilla/firefox"},
		{"floorp", ".floorp"},
		{"waterfox", ".waterfox"},
	} {
		t.Run(tc.browser+" "+tc.rel, func(t *testing.T) {
			env := testEnv(t)
			root := filepath.Join(env.Home, tc.rel)
			profilesIni(t, root, "abc.Default")
			firefoxDB(t, filepath.Join(root, "abc.Default"), rows)
			before, err := os.ReadFile(filepath.Join(root, "abc.Default", "cookies.sqlite-wal"))
			require.NoError(t, err)

			ps, err := Profiles(env)
			require.NoError(t, err)
			require.Len(t, ps, 1)
			assert.Equal(t, tc.browser, ps[0].Browser)
			assert.Equal(t, "firefox", ps[0].Family)
			assert.Equal(t, tc.browser+":abc.Default", ps[0].ID)

			got, err := Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{"SID", "SAPISID"}, names(got))
			assert.True(t, HasSession(context.Background(), ps[0], []string{"youtube.com"}, []string{"SID", "SAPISID"}, env))
			assert.False(t, HasSession(context.Background(), ps[0], []string{"youtube.com"}, []string{"SID", "OLD"}, env))

			after, err := os.ReadFile(filepath.Join(root, "abc.Default", "cookies.sqlite-wal"))
			require.NoError(t, err)
			assert.Equal(t, before, after)
			left, err := os.ReadDir(env.TempDir)
			require.NoError(t, err)
			assert.Empty(t, left, "the private copy is removed")
		})
	}
}

func TestFirefoxRelativeAndAbsolutePaths(t *testing.T) {
	env := testEnv(t)
	root := filepath.Join(env.Home, ".mozilla/firefox")
	abs := filepath.Join(env.Home, "elsewhere")
	write(t, filepath.Join(root, "profiles.ini"), fmt.Sprintf("[Profile0]\nName=rel\nIsRelative=1\nPath=r.one\n\n[Profile1]\nName=abs\nIsRelative=0\nPath=%s\n\n[Install4F96D1932A9F858E]\nDefault=r.one\n\n[Profile2]\nName=nocookies\nIsRelative=1\nPath=none\n", abs))
	firefoxDB(t, filepath.Join(root, "r.one"), nil)
	firefoxDB(t, abs, nil)
	ps, err := Profiles(env)
	require.NoError(t, err)
	require.Len(t, ps, 2)
	assert.Equal(t, "rel", ps[0].Name)
	assert.Equal(t, "abs", ps[1].Name)
	assert.Equal(t, abs, ps[1].Path)
}

func pad(b []byte) []byte {
	n := aes.BlockSize - len(b)%aes.BlockSize
	return append(b, bytes.Repeat([]byte{byte(n)}, n)...)
}

func encrypt(t *testing.T, prefix, password, value string, hostHash bool) []byte {
	t.Helper()
	plain := []byte(value)
	if hostHash {
		sum := sha256.Sum256([]byte("youtube.com"))
		plain = append(sum[:], plain...)
	}
	block, err := aes.NewCipher(deriveKey(password))
	require.NoError(t, err)
	data := pad(plain)
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(data, data)
	return append([]byte(prefix), data...)
}

func chromiumDB(t *testing.T, path string, version int, rows func(insert func(host, name string, enc []byte, expires int64))) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	db, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE meta (key TEXT, value TEXT); CREATE TABLE cookies (host_key TEXT, name TEXT, value TEXT, encrypted_value BLOB, path TEXT, expires_utc INTEGER, is_secure INTEGER, is_httponly INTEGER)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO meta VALUES ('version', ?)`, fmt.Sprint(version))
	require.NoError(t, err)
	rows(func(host, name string, enc []byte, expires int64) {
		_, err := db.Exec(`INSERT INTO cookies VALUES (?, ?, '', ?, '/', ?, 1, 1)`, host, name, enc, expires)
		require.NoError(t, err)
	})
}

func chromeTime(t time.Time) int64 {
	return t.UnixMicro() + windowsEpochMicros
}

func TestChromiumCookiesDecryptV10AndV11(t *testing.T) {
	future := chromeTime(time.Now().Add(time.Hour))
	past := chromeTime(time.Now().Add(-time.Hour))
	secret := func(attrs map[string]string) (string, bool, error) {
		if attrs["application"] == "chrome" && attrs["xdg:schema"] == "chrome_libsecret_os_crypt_password_v2" {
			return "safe-storage-secret", true, nil
		}
		return "", false, nil
	}
	for _, version := range []int{23, 24} {
		t.Run(fmt.Sprintf("meta %d", version), func(t *testing.T) {
			env := testEnv(t)
			env.Secret = secret
			hash := version >= 24
			chromiumDB(t, filepath.Join(env.ConfigHome, "google-chrome/Profile 2/Network/Cookies"), version, func(insert func(string, string, []byte, int64)) {
				insert(".youtube.com", "V10", encrypt(t, "v10", "peanuts", "ten", hash), future)
				insert(".youtube.com", "V11", encrypt(t, "v11", "safe-storage-secret", "eleven", hash), future)
				insert(".youtube.com", "EXPIRED", encrypt(t, "v10", "peanuts", "x", hash), past)
				insert(".example.com", "OTHER", encrypt(t, "v10", "peanuts", "x", hash), future)
			})
			ps, err := Profiles(env)
			require.NoError(t, err)
			require.Len(t, ps, 1)
			assert.Equal(t, "chrome:Profile 2", ps[0].ID)

			got, err := Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
			require.NoError(t, err)
			require.Len(t, got, 2)
			assert.Equal(t, "ten", got[0].Value)
			assert.Equal(t, "eleven", got[1].Value)
			assert.Equal(t, "V10=ten; V11=eleven", Header(got))
		})
	}
}

func TestChromiumKeyFailures(t *testing.T) {
	future := chromeTime(time.Now().Add(time.Hour))
	for name, secret := range map[string]func(map[string]string) (string, bool, error){
		"no keyring":  nil,
		"no item":     func(map[string]string) (string, bool, error) { return "", false, nil },
		"locked":      func(map[string]string) (string, bool, error) { return "", false, errors.New("locked") },
		"wrong key":   func(map[string]string) (string, bool, error) { return "another-secret", true, nil },
		"empty value": func(map[string]string) (string, bool, error) { return "", true, nil },
	} {
		t.Run(name, func(t *testing.T) {
			env := testEnv(t)
			env.Secret = secret
			chromiumDB(t, filepath.Join(env.ConfigHome, "chromium/Default/Cookies"), 23, func(insert func(string, string, []byte, int64)) {
				insert(".youtube.com", "V11", encrypt(t, "v11", "real-secret", "eleven", false), future)
			})
			ps, err := Profiles(env)
			require.NoError(t, err)
			require.Len(t, ps, 1)
			_, err = Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
			require.ErrorIs(t, err, ErrKeyUnavailable)
			assert.True(t, HasSession(context.Background(), ps[0], []string{"youtube.com"}, []string{"V11"}, env), "presence needs no key")
		})
	}
}

// Listing profiles must not touch the keyring or read values: the check
// answers from names alone, leaves no copy behind and skips expired cookies.
func TestHasSessionNeverAsksTheKeyring(t *testing.T) {
	future := chromeTime(time.Now().Add(time.Hour))
	past := chromeTime(time.Now().Add(-time.Hour))
	env := testEnv(t)
	env.Secret = func(map[string]string) (string, bool, error) {
		t.Error("the keyring was asked")
		return "", false, errors.New("asked")
	}
	chromiumDB(t, filepath.Join(env.ConfigHome, "google-chrome/Default/Network/Cookies"), 24, func(insert func(string, string, []byte, int64)) {
		insert(".youtube.com", "SID", encrypt(t, "v11", "secret", "x", true), future)
		insert(".youtube.com", "GONE", encrypt(t, "v11", "secret", "x", true), past)
	})
	ps, err := Profiles(env)
	require.NoError(t, err)
	require.Len(t, ps, 1)
	ctx := context.Background()
	assert.True(t, HasSession(ctx, ps[0], []string{"youtube.com"}, []string{"SID"}, env))
	assert.False(t, HasSession(ctx, ps[0], []string{"youtube.com"}, []string{"SID", "GONE"}, env))
	assert.False(t, HasSession(ctx, ps[0], []string{"example.com"}, []string{"SID"}, env))
	left, err := os.ReadDir(env.TempDir)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A profile whose files haven't changed isn't copied again while the dialog polls.
func TestHasSessionSkipsUnchangedProfiles(t *testing.T) {
	env := testEnv(t)
	root := filepath.Join(env.Home, ".zen")
	profilesIni(t, root, "p")
	firefoxDB(t, filepath.Join(root, "p"), []ffCookie{{".youtube.com", "SID", "x", "", time.Now().Add(time.Hour).Unix()}})
	ps, err := Profiles(env)
	require.NoError(t, err)
	ctx := context.Background()
	require.True(t, HasSession(ctx, ps[0], []string{"youtube.com"}, []string{"SID"}, env))

	// A copy would fail now; only the cached answer can say yes.
	env.TempDir = filepath.Join(env.TempDir, "missing")
	assert.True(t, HasSession(ctx, ps[0], []string{"youtube.com"}, []string{"SID"}, env))

	// A changed log is read again.
	wal := filepath.Join(ps[0].Path, "cookies.sqlite-wal")
	f, err := os.OpenFile(wal, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString("x")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assert.False(t, HasSession(ctx, ps[0], []string{"youtube.com"}, []string{"SID"}, env))
}

func TestRemoveStaleCopies(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, copyPrefix+"old")
	fresh := filepath.Join(dir, copyPrefix+"fresh")
	other := filepath.Join(dir, "keep-me")
	for _, d := range []string{old, fresh, other} {
		require.NoError(t, os.Mkdir(d, 0o700))
	}
	longAgo := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(old, longAgo, longAgo))
	require.NoError(t, os.Chtimes(other, longAgo, longAgo))
	removeStale(dir)
	assert.NoDirExists(t, old)
	assert.DirExists(t, fresh)
	assert.DirExists(t, other)
}

func TestUnreadableDatabase(t *testing.T) {
	env := testEnv(t)
	write(t, filepath.Join(env.ConfigHome, "chromium/Default/Cookies"), "not a database")
	ps, err := Profiles(env)
	require.NoError(t, err)
	require.Len(t, ps, 1)
	_, err = Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
	require.ErrorIs(t, err, ErrUnreadable)

	require.NoError(t, os.Remove(ps[0].Path+"/Cookies"))
	_, err = Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
	require.ErrorIs(t, err, ErrUnreadable)
}

func TestValuesWithControlCharactersAreDropped(t *testing.T) {
	env := testEnv(t)
	root := filepath.Join(env.Home, ".zen")
	profilesIni(t, root, "p")
	firefoxDB(t, filepath.Join(root, "p"), []ffCookie{
		{".youtube.com", "GOOD", "ok", "", time.Now().Add(time.Hour).Unix()},
		{".youtube.com", "BAD", "a\r\nX-Injected: 1", "", time.Now().Add(time.Hour).Unix()},
	})
	ps, _ := Profiles(env)
	got, err := Cookies(context.Background(), ps[0], []string{"youtube.com"}, env)
	require.NoError(t, err)
	assert.Equal(t, []string{"GOOD"}, names(got))
}

func TestDefaultBrowser(t *testing.T) {
	for name, tc := range map[string]struct{ list, want string }{
		"zen":             {"[Default Applications]\nx-scheme-handler/https=zen.desktop\n", "zen"},
		"zen flatpak":     {"[Default Applications]\nx-scheme-handler/https=app.zen_browser.zen.desktop;\n", "zen"},
		"firefox":         {"[Default Applications]\nx-scheme-handler/https=firefox.desktop\n", "firefox"},
		"firefox flatpak": {"[Default Applications]\nx-scheme-handler/https=org.mozilla.firefox.desktop\n", "firefox"},
		"chromium":        {"[Default Applications]\nx-scheme-handler/https=chromium.desktop\n", "chromium"},
		"chrome":          {"[Default Applications]\nx-scheme-handler/https=google-chrome.desktop\n", "chrome"},
		"first known":     {"[Default Applications]\nx-scheme-handler/https=viewer.desktop;brave-browser.desktop\n", "brave"},
		"unknown":         {"[Default Applications]\nx-scheme-handler/https=lynx.desktop\n", ""},
		"other section":   {"[Added Associations]\nx-scheme-handler/https=zen.desktop\n", ""},
		"unset":           {"[Default Applications]\ntext/html=zen.desktop\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			env := testEnv(t)
			write(t, filepath.Join(env.ConfigHome, "mimeapps.list"), tc.list)
			assert.Equal(t, tc.want, DefaultBrowser(env))
		})
	}

	t.Run("user file wins, then data dirs", func(t *testing.T) {
		env := testEnv(t)
		env.DataDirs = []string{filepath.Join(env.Home, "usr/share")}
		write(t, filepath.Join(env.DataDirs[0], "applications/mimeapps.list"), "[Default Applications]\nx-scheme-handler/https=librewolf.desktop\n")
		assert.Equal(t, "librewolf", DefaultBrowser(env))
		write(t, filepath.Join(env.ConfigHome, "mimeapps.list"), "[Default Applications]\nx-scheme-handler/https=zen.desktop\n")
		assert.Equal(t, "zen", DefaultBrowser(env))
	})

	t.Run("marks the default browser's profiles and lists them first", func(t *testing.T) {
		env := testEnv(t)
		write(t, filepath.Join(env.ConfigHome, "mimeapps.list"), "[Default Applications]\nx-scheme-handler/https=zen.desktop\n")
		profilesIni(t, filepath.Join(env.Home, ".mozilla/firefox"), "f")
		firefoxDB(t, filepath.Join(env.Home, ".mozilla/firefox/f"), nil)
		profilesIni(t, filepath.Join(env.Home, ".zen"), "z")
		firefoxDB(t, filepath.Join(env.Home, ".zen/z"), nil)
		ps, err := Profiles(env)
		require.NoError(t, err)
		require.Len(t, ps, 2)
		assert.Equal(t, "zen", ps[0].Browser)
		assert.True(t, ps[0].Default)
		assert.False(t, ps[1].Default)
	})
}

func TestParseText(t *testing.T) {
	domains := []string{"youtube.com"}
	netscape := "# Netscape HTTP Cookie File\n" +
		".youtube.com\tTRUE\t/\tTRUE\t4102444800\tSID\tabc\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tHSID\tdef\n" +
		".example.com\tTRUE\t/\tTRUE\t4102444800\tOTHER\tx\n" +
		".youtube.com\tTRUE\t/\tTRUE\t1000\tEXPIRED\tx\n"
	for name, tc := range map[string]struct {
		in   string
		want []string
		err  bool
	}{
		"header":           {"SID=abc; HSID=def", []string{"SID", "HSID"}, false},
		"header prefix":    {"Cookie: SID=abc; HSID=def\n", []string{"SID", "HSID"}, false},
		"value with equal": {"SID=a=b==", []string{"SID"}, false},
		"netscape":         {netscape, []string{"SID", "HSID"}, false},
		"control chars":    {"SID=ok; BAD=a\x01b", []string{"SID"}, false},
		"empty":            {"  ", nil, true},
		"no cookies":       {"hello world", nil, true},
		"other domain":     {".example.com\tTRUE\t/\tTRUE\t0\tX\ty\n", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ParseText(tc.in, domains)
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, names(got))
		})
	}
	got, _ := ParseText("SID=a=b==", domains)
	assert.Equal(t, "a=b==", got[0].Value)
	assert.Equal(t, "SID=a=b==", Header(got))
}
