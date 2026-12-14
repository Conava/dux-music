package browsersession

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

// firefoxCookies reads the default container's cookies from moz_cookies.
func firefoxCookies(ctx context.Context, p Profile, domains []string, env Env) ([]Cookie, error) {
	db, closeFn, err := copyDatabase(firefoxFile(p), env.TempDir)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	rows, err := db.QueryContext(ctx, `SELECT host, name, value, path, expiry, isSecure, isHttpOnly
		FROM moz_cookies WHERE originAttributes = ''`)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer rows.Close()
	now := time.Now()
	var out []Cookie
	for rows.Next() {
		var c Cookie
		var expiry int64
		var secure, httpOnly int
		if err := rows.Scan(&c.Domain, &c.Name, &c.Value, &c.Path, &expiry, &secure, &httpOnly); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		if !domainMatches(c.Domain, domains) || len(out) >= maxCookies {
			continue
		}
		c.Secure, c.HTTPOnly = secure != 0, httpOnly != 0
		if c.Expires = firefoxExpiry(expiry); !c.Expires.IsZero() && c.Expires.Before(now) {
			continue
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

func firefoxFile(p Profile) string { return filepath.Join(p.Path, "cookies.sqlite") }

// firefoxExpiry converts an expiry to a time; zero is a session cookie.
func firefoxExpiry(expiry int64) time.Time {
	if expiry <= 0 {
		return time.Time{}
	}
	// Newer Firefox stores milliseconds, older seconds.
	if expiry > 1e11 {
		expiry /= 1000
	}
	return time.Unix(expiry, 0)
}

// firefoxPresent lists the cookies' names, hosts and expiry; values stay unread.
func firefoxPresent(ctx context.Context, file string, domains []string, env Env) ([]Cookie, error) {
	db, closeFn, err := copyDatabase(file, env.TempDir)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	rows, err := db.QueryContext(ctx, `SELECT host, name, expiry FROM moz_cookies WHERE originAttributes = ''`)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer rows.Close()
	var out []Cookie
	for rows.Next() {
		var c Cookie
		var expiry int64
		if err := rows.Scan(&c.Domain, &c.Name, &expiry); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		if domainMatches(c.Domain, domains) && len(out) < maxCookies {
			c.Expires = firefoxExpiry(expiry)
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return out, nil
}
