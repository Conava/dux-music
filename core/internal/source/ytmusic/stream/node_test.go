package stream

import (
	"context"
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestOtherNode(t *testing.T) {
	const q = "?expire=1&sig=abc%3D&mn=sn-a-5w%2Csn-b-jq%2Csn-c&mm=31"
	tests := []struct {
		name     string
		url      string
		skip     []string
		wantURL  string
		wantFrom string
		wantOK   bool
	}{
		{"next listed node", "https://rr3---sn-a-5w.googlevideo.com/videoplayback" + q, nil,
			"https://rr3---sn-b-jq.googlevideo.com/videoplayback" + q, "sn-a-5w", true},
		{"skips nodes already failed", "https://r1---sn-b-jq.googlevideo.com/videoplayback" + q, []string{"sn-a-5w"},
			"https://r1---sn-c.googlevideo.com/videoplayback" + q, "sn-b-jq", true},
		{"none left", "https://rr3---sn-c.googlevideo.com/videoplayback" + q, []string{"sn-a-5w", "sn-b-jq"},
			"https://rr3---sn-c.googlevideo.com/videoplayback" + q, "sn-c", false},
		{"entries that aren't node names are ignored", "https://rr3---sn-a-5w.googlevideo.com/videoplayback?mn=evil.example.com%2Csn-a-5w", nil,
			"https://rr3---sn-a-5w.googlevideo.com/videoplayback?mn=evil.example.com%2Csn-a-5w", "sn-a-5w", false},
		{"other hosts stay", "https://redirector.googlevideo.com/videoplayback" + q, nil,
			"https://redirector.googlevideo.com/videoplayback" + q, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, from, ok := otherNode(Format{URL: tt.url}, tt.skip)
			assert.Equal(t, tt.wantURL, got.URL)
			assert.Equal(t, tt.wantFrom, from)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestUnreachable(t *testing.T) {
	dns := &url.Error{Op: "Get", URL: "https://rr3---sn-a-5w.googlevideo.com/videoplayback?sig=secret", Err: &net.DNSError{Err: "no such host", Name: "rr3---sn-a-5w.googlevideo.com", IsNotFound: true}}
	timeout := &url.Error{Op: "Get", URL: "https://x/?sig=secret", Err: context.DeadlineExceeded}
	tests := []struct {
		name string
		err  error
		code error
	}{
		{"unknown host", dns, source.ErrNoConnection},
		{"timeout", timeout, source.ErrTimedOut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unreachable(tt.err)
			assert.ErrorIs(t, got, errDial)
			assert.ErrorIs(t, got, tt.code)
			assert.NotContains(t, got.Error(), "secret")
		})
	}
}
