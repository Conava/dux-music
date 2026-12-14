package innertube

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCookies(t *testing.T) {
	netscape := strings.Join([]string{
		"# Netscape HTTP Cookie File",
		"",
		".youtube.com\tTRUE\t/\tTRUE\t0\tSID\ts1",
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tSAPISID\tsap",
		"music.youtube.com\tFALSE\t/\tTRUE\t0\tYSC\tysc",
		".example.com\tTRUE\t/\tTRUE\t0\tOTHER\tx",
		".notyoutube.com\tTRUE\t/\tTRUE\t0\tEVIL\tx",
	}, "\n")
	tests := []struct {
		name    string
		in      string
		header  string
		wantErr bool
	}{
		{"bare header", "SID=a; SAPISID=b", "SID=a; SAPISID=b", false},
		{"with prefix", "Cookie: SID=a; SAPISID=b\n", "SID=a; SAPISID=b", false},
		{"secure variant only", "__Secure-3PAPISID=z; SID=a", "__Secure-3PAPISID=z; SID=a", false},
		{"duplicate keeps last", "SAPISID=1; SID=a; SAPISID=2", "SAPISID=2; SID=a", false},
		{"netscape keeps youtube only", netscape, "SID=s1; SAPISID=sap; YSC=ysc", false},
		{"missing sapisid", "SID=a", "", true},
		{"control character", "SAPISID=a\x01b", "", true},
		{"newline in header", "SAPISID=a; X=b\r\nInjected: 1", "", true},
		{"bad pair", "SAPISID=a; junk", "", true},
		{"netscape short line", ".youtube.com\tTRUE\tSID\ts", "", true},
		{"oversize", "SAPISID=a; X=" + strings.Repeat("x", maxCookieInput), "", true},
		{"empty", "  ", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := ParseCookies(tt.in)
			if tt.wantErr {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "SAPISID=a")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.header, c.Header())
		})
	}
}

func TestAuthorizationKnownHash(t *testing.T) {
	c, err := ParseCookies("SAPISID=abc; __Secure-1PAPISID=one; __Secure-3PAPISID=three")
	require.NoError(t, err)
	sum := func(sid string) string {
		h := sha1.Sum([]byte("1700000000 " + sid + " https://music.youtube.com"))
		return "1700000000_" + hex.EncodeToString(h[:])
	}
	want := fmt.Sprintf("SAPISIDHASH %s SAPISID1PHASH %s SAPISID3PHASH %s", sum("abc"), sum("one"), sum("three"))
	assert.Equal(t, want, c.authorization(1700000000))
}

func FuzzParseCookies(f *testing.F) {
	f.Add("SAPISID=a; SID=b")
	f.Add("#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tSAPISID\tx")
	f.Add("Cookie: ;;;=;")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := ParseCookies(s)
		if err == nil {
			assert.NotContains(t, c.Header(), "\n")
			assert.NotEmpty(t, c.sapisid())
		}
	})
}
