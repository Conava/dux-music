package transfer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnlyMediaIsDownloaded(t *testing.T) {
	flac := "fLaC\x00\x00\x00\x22" + strings.Repeat("\x00\x10", 600)
	failed := `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/a.mp3: no such file or directory"}}}`
	for name, c := range map[string]struct {
		contentType, body string
		downloads         bool
	}{
		"audio":                         {"audio/flac", flac, true},
		"audio sent as text":            {"text/plain", flac, true},
		"audio without a type":          {"", flac, true},
		"audio sent as JSON":            {"application/json", flac, true},
		"a short file":                  {"audio/mpeg", "\xff\xfb\x90\x00", true},
		"a JSON error":                  {"application/json", failed, false},
		"a JSON error sent as audio":    {"audio/mpeg", failed, false},
		"an XML error":                  {"text/xml", `<?xml version="1.0"?><subsonic-response status="failed"/>`, false},
		"an XML error without a prolog": {"application/octet-stream", `<subsonic-response status="failed"/>`, false},
		"an HTML page":                  {"text/html", "<!DOCTYPE html><title>502</title>", false},
		"an error in words":             {"text/plain; charset=utf-8", "Error processing request.", false},
		"a JSON list":                   {"application/json", `[{"error":"gone"}]`, false},
		"a JSON string":                 {"application/json", `"gone"`, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = []string{c.contentType}
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			body, err := Open(context.Background(), srv.Client(), srv.URL, time.Minute)
			if !c.downloads {
				require.ErrorIs(t, err, ErrBroken)
				return
			}
			require.NoError(t, err)
			defer body.Close()
			got, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, c.body, string(got))
		})
	}
}
