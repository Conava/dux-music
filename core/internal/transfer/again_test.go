package transfer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A download the server stops in the middle of is tried once more; one the
// server refuses is not.
func TestAStalledDownloadIsTriedAgain(t *testing.T) {
	tests := []struct {
		name    string
		silent  int32 // requests that stall
		status  int
		fetched int32
		works   bool
	}{
		{"stalls once", 1, http.StatusOK, 2, true},
		{"stalls for good", 9, http.StatusOK, 2, false},
		{"refused", 0, http.StatusForbidden, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			done := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Header().Set("Content-Length", "4")
				w.WriteHeader(tt.status)
				if hits.Add(1) <= tt.silent {
					_, _ = io.WriteString(w, "da")
					w.(http.Flusher).Flush()
					<-done
					return
				}
				_, _ = io.WriteString(w, "data")
			}))
			defer srv.Close()
			defer close(done)
			err := Again(t.Context(), func() error {
				body, err := Open(t.Context(), srv.Client(), srv.URL, 100*time.Millisecond)
				if err != nil {
					return err
				}
				defer body.Close()
				_, err = io.ReadAll(body)
				return err
			})
			assert.Equal(t, tt.works, err == nil, "%v", err)
			assert.Equal(t, tt.fetched, hits.Load())
		})
	}
}
