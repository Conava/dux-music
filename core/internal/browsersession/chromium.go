package browsersession

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// windowsEpochMicros is 1601-01-01, the origin of Chromium's timestamps, in
// microseconds before the Unix epoch.
const windowsEpochMicros = 11644473600 * 1_000_000

// hostHashLen is the SHA-256 of the host that database version 24 and later
// put in front of every value.
const hostHashLen = 32

// chromiumApplications maps a browser to the application attributes its
// "Safe Storage" item may carry, its own first. The others are a guess for
// builds that use a shared name: Opera and some Edge builds have been seen
// with Chromium's, Vivaldi with Chrome's. Helium and Ungoogled Chromium keep
// Chromium's name and Brave Origin keeps Brave's.
var chromiumApplications = map[string][]string{
	"chromium":           {"chromium"},
	"ungoogled-chromium": {"chromium"},
	"chrome":             {"chrome"},
	"brave":              {"brave"},
	"brave-origin":       {"brave"},
	"edge":               {"microsoft-edge", "chromium"},
	"vivaldi":            {"vivaldi", "chrome"},
	"opera":              {"opera", "chromium"},
	"opera-gx":           {"opera", "chromium"},
	"helium":             {"chromium"},
}

// chromiumCookies reads and decrypts a Chromium profile's cookies. Values
// are v10 (fixed key) or v11 (key from the Secret Service).
func chromiumCookies(ctx context.Context, p Profile, domains []string, env Env) ([]Cookie, error) {
	db, closeFn, err := copyDatabase(chromiumFile(p), env.TempDir)
	if err != nil {
		return nil, err
	}
	defer closeFn()

	// A database without meta is read as the old layout.
	version := 0
	_ = db.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'version'`).Scan(&version)

	rows, err := db.QueryContext(ctx, `SELECT host_key, name, value, encrypted_value, path, expires_utc, is_secure, is_httponly FROM cookies`)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer rows.Close()

	keys := &safeStorage{apps: chromiumApplications[p.Browser], secret: env.Secret}
	now := time.Now()
	var out []Cookie
	for rows.Next() {
		var c Cookie
		var enc []byte
		var expires int64
		var secure, httpOnly int
		if err := rows.Scan(&c.Domain, &c.Name, &c.Value, &enc, &c.Path, &expires, &secure, &httpOnly); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		if !domainMatches(c.Domain, domains) || len(out) >= maxCookies {
			continue
		}
		c.Secure, c.HTTPOnly = secure != 0, httpOnly != 0
		if c.Expires = chromiumExpiry(expires); !c.Expires.IsZero() && c.Expires.Before(now) {
			continue
		}
		if len(enc) > 0 {
			if c.Value, err = keys.decrypt(enc, version >= 24); err != nil {
				return nil, err
			}
		}
		if validCookie(c) {
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return out, nil
}

func chromiumFile(p Profile) string {
	file := filepath.Join(p.Path, "Network", "Cookies")
	if _, err := os.Stat(file); err != nil {
		return filepath.Join(p.Path, "Cookies")
	}
	return file
}

// chromiumExpiry converts expires_utc to a time; zero is a session cookie.
func chromiumExpiry(expires int64) time.Time {
	if expires <= 0 {
		return time.Time{}
	}
	return time.UnixMicro(expires - windowsEpochMicros)
}

// chromiumPresent lists the cookies' names, hosts and expiry; values stay
// unread and the keyring is never asked.
func chromiumPresent(ctx context.Context, file string, domains []string, env Env) ([]Cookie, error) {
	db, closeFn, err := copyDatabase(file, env.TempDir)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	rows, err := db.QueryContext(ctx, `SELECT host_key, name, expires_utc FROM cookies`)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer rows.Close()
	var out []Cookie
	for rows.Next() {
		var c Cookie
		var expires int64
		if err := rows.Scan(&c.Domain, &c.Name, &expires); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		if domainMatches(c.Domain, domains) && len(out) < maxCookies {
			c.Expires = chromiumExpiry(expires)
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return out, nil
}

// safeStorage holds the keys of one browser for one read.
type safeStorage struct {
	apps   []string
	secret func(map[string]string) (string, bool, error)
	loaded bool
	keys   [][]byte
	err    error
}

var peanuts = deriveKey("peanuts")

func deriveKey(password string) []byte {
	k, _ := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1, 16)
	return k
}

// v11Keys asks the Secret Service once. Chromium stores the password under
// two libsecret schemas; the newer one comes first. A fallback name is asked
// only when the ones before it yield nothing, so another browser's secret
// stays unread.
func (s *safeStorage) v11Keys() ([][]byte, error) {
	if s.loaded {
		return s.keys, s.err
	}
	s.loaded = true
	if len(s.apps) == 0 || s.secret == nil {
		s.err = fmt.Errorf("%w: no keyring to ask", ErrKeyUnavailable)
		return nil, s.err
	}
	for _, app := range s.apps {
		for _, schema := range []string{"chrome_libsecret_os_crypt_password_v2", "chrome_libsecret_os_crypt_password"} {
			v, ok, err := s.secret(map[string]string{"xdg:schema": schema, "application": app})
			if err != nil {
				s.keys, s.err = nil, fmt.Errorf("%w: %v", ErrKeyUnavailable, err)
				return nil, s.err
			}
			if ok && v != "" {
				s.keys = append(s.keys, deriveKey(v))
			}
		}
		if len(s.keys) > 0 {
			break
		}
	}
	if len(s.keys) == 0 {
		s.err = fmt.Errorf("%w: the keyring holds no key for this browser", ErrKeyUnavailable)
	}
	return s.keys, s.err
}

func (s *safeStorage) decrypt(enc []byte, stripHash bool) (string, error) {
	if len(enc) < 3 {
		return "", fmt.Errorf("%w: a value is too short", ErrUnreadable)
	}
	var keys [][]byte
	switch string(enc[:3]) {
	case "v10":
		keys = [][]byte{peanuts}
	case "v11":
		var err error
		if keys, err = s.v11Keys(); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("%w: unknown value encryption", ErrUnreadable)
	}
	for _, key := range keys {
		plain, ok := decryptCBC(key, enc[3:])
		if !ok {
			continue
		}
		if stripHash {
			if len(plain) < hostHashLen {
				continue
			}
			plain = plain[hostHashLen:]
		}
		return string(plain), nil
	}
	return "", fmt.Errorf("%w: the key doesn't open the cookies", ErrKeyUnavailable)
}

// decryptCBC is AES-128-CBC with an IV of 16 spaces and PKCS7 padding.
func decryptCBC(key, data []byte) ([]byte, bool) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(plain, data)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, false
	}
	for _, b := range plain[len(plain)-pad:] {
		if int(b) != pad {
			return nil, false
		}
	}
	return plain[:len(plain)-pad], true
}
