package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-music/core/internal/testenv"
)

// NetworkManager may take seconds to answer, and requests wait for the start.
func TestTheStartDoesNotWaitForNetworkManager(t *testing.T) {
	answer := make(chan struct{})
	var metered atomic.Bool
	returned := make(chan struct{})
	go func() {
		followMetered(context.Background(), func(context.Context, func(bool)) bool { <-answer; return true }, metered.Store)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(testenv.Wait):
		t.Fatal("the start waits for the answer")
	}
	close(answer)
	assert.Eventually(t, metered.Load, testenv.Wait, time.Millisecond)
}
