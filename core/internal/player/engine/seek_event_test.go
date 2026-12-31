package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// slowSeek is a decoder whose seek waits for release, like a range request
// that takes its time.
type slowSeek struct {
	release chan struct{}
}

func (s *slowSeek) format() format              { return format{rate: 8000, channels: 1} }
func (s *slowSeek) read([]float32) (int, error) { return 0, nil }
func (s *slowSeek) length() int64               { return 80000 }
func (s *slowSeek) seek(int64) error            { <-s.release; return nil }

// The seek event goes out before the seek runs: a seek that takes longer
// than the player waits for it is then answered by its own event, not by
// one that lands after the player moved on to the next target.
func TestSeekEventComesBeforeASlowSeek(t *testing.T) {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dec := &slowSeek{release: make(chan struct{})}
	e := &engine{ctx: ctx, conn: a, seek: -1, observed: map[string]bool{}}
	p := &pump{e: e, cur: &entry{dec: dec}}

	var mu sync.Mutex
	var events []string
	go func() {
		sc := bufio.NewScanner(b)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				mu.Lock()
				events = append(events, m["event"].(string))
				mu.Unlock()
			}
		}
	}()
	done := make(chan struct{})
	go func() { p.seek(5); close(done) }()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 1
	}, testenv.Wait, 5*time.Millisecond, "no seek event while the seek runs")
	select {
	case <-done:
		t.Fatal("the seek returned before it was released")
	default:
	}
	close(dec.release)
	<-done
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "seek", events[0])
}
