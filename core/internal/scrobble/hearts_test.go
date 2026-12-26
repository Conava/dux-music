package scrobble

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fakeServices) takeHearts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.hearts
	f.hearts = nil
	return out
}

func heartRig(t *testing.T) (*Service, libs, *fakeServices) {
	l := libs{"lib": localSource{"lib"}, "off": localSource{"off"}}
	f := &fakeServices{}
	s := newTestService(t, l, f, t.TempDir())
	require.NoError(t, s.ConnectListenBrainz(context.Background(), "good"))
	require.NoError(t, s.SetHearts(true))
	return s, l, f
}

func TestHeartsReachListenBrainz(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(t *testing.T, s *Service)
		want []string
	}{
		{"set and removed, in order", func(*testing.T, *Service) {}, []string{"mbid-a 1", "mbid-a 0"}},
		{"the switch is off", func(t *testing.T, s *Service) { require.NoError(t, s.SetHearts(false)) }, nil},
		{"the library sends nothing to accounts", func(t *testing.T, s *Service) { require.NoError(t, s.SetLibraryAccounts("lib", false)) }, nil},
		{"signed out", func(t *testing.T, s *Service) { require.NoError(t, s.Disconnect(ListenBrainz)) }, nil},
		{"the account is off", func(t *testing.T, s *Service) { require.NoError(t, s.SetEnabled(ListenBrainz, false)) }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, f := heartRig(t)
			tc.set(t, s)
			s.Heart("lib", "a", true)
			s.Heart("lib", "a", false)
			s.Flush()
			assert.Equal(t, tc.want, f.takeHearts())
		})
	}
}

func TestHeartsAreRetriedInOrder(t *testing.T) {
	s, l, f := heartRig(t)
	f.setOffline(true)
	s.Heart("lib", "a", true)
	s.Heart("lib", "a", false)
	s.Heart("lib", "unknown", true)
	s.Heart("lib", "b", true)
	s.Flush()
	assert.Empty(t, f.takeHearts())
	assert.Zero(t, s.Status().Queued, "hearts aren't counted as pending scrobbles")

	// a library that is down keeps only its own
	l.set("off", nil)
	s.Heart("off", "c", true)
	f.setOffline(false)
	s.Flush()
	assert.Equal(t, []string{"mbid-a 1", "mbid-a 0", "mbid-b 1"}, f.takeHearts(), "an unknown recording is dropped")
	l.set("off", localSource{"off"})
	s.Flush()
	assert.Equal(t, []string{"mbid-c 1"}, f.takeHearts())
	s.Flush()
	assert.Empty(t, f.takeHearts())
}

func TestQueuedHeartsWaitWhileTheAccountIsOff(t *testing.T) {
	s, _, f := heartRig(t)
	f.setOffline(true)
	s.Heart("lib", "a", true)
	s.Heart("lib", "b", true)
	s.Flush()
	require.NoError(t, s.SetEnabled(ListenBrainz, false))
	f.setOffline(false)
	// Taken back while off: the waiting heart must not have the last word.
	s.Heart("lib", "a", false)
	s.Flush()
	assert.Empty(t, f.takeHearts())
	require.NoError(t, s.SetEnabled(ListenBrainz, true))
	s.Flush()
	assert.Equal(t, []string{"mbid-a 1", "mbid-b 1", "mbid-a 0"}, f.takeHearts())
}

func TestQueuedHeartsOfARemovedLibraryAreDropped(t *testing.T) {
	s, l, _ := heartRig(t)
	l.set("off", nil)
	s.Heart("off", "c", true)
	s.Flush()
	assert.Equal(t, 1, s.queue.len())
	l.remove("off")
	s.Flush()
	assert.Zero(t, s.queue.len())
}
