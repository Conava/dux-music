package ytmusic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Neither the list of AI artists nor a track's label is asked for while online
// services may not be used, and both are once they may.
func TestTheAIFilterAsksNothingUntilAllowed(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	var allowed atomic.Bool
	f := filterFor(source.Env{CacheDir: t.TempDir(), AIChecks: allowed.Load}, srv.URL)
	t.Cleanup(f.release)

	assert.Error(t, f.list.Refresh(context.Background()))
	f.checks.Open()
	f.checks.Check(context.Background(), []string{labelledTrack}, time.Second)
	f.checks.Flush()
	assert.Zero(t, asked.Load())

	allowed.Store(true)
	f.checks.Check(context.Background(), []string{labelledTrack}, 5*time.Second)
	assert.NotZero(t, asked.Load())
}
