package stream

import (
	"errors"
	"testing"
	"time"

	"github.com/Conava/dux-music/core/internal/source"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	vision = clientIDVisionOS
	ios    = clientIDIOS
)

// noPlainAudio is a client that answers with nothing that plays as it is.
const noPlainAudio = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[]}}`

func refusing(t *testing.T, client, body string) (*fakeYT, *Resolver) {
	t.Helper()
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) { f.bodies = map[string]string{client: body} })
	return f, New(Options{Base: f.URL})
}

// asked returns the clients asked since the last call.
func (f *fakeYT) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.clients
	f.clients = nil
	return c
}

func video(t *testing.T, r *Resolver, id string) Format {
	t.Helper()
	f, err := r.Resolve(t.Context(), id, PreferOpus)
	require.NoError(t, err)
	return f
}

func TestAWorkingFirstClientIsTheOnlyOneAsked(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	video(t, New(Options{Base: f.URL}), testVideoID)
	assert.Equal(t, []string{vision}, f.asked())
}

func TestASecondClientPlaysWhatTheFirstRefuses(t *testing.T) {
	tests := []struct {
		name, body string
		asked      []string
	}{
		{"nothing that plays as it is", noPlainAudio, []string{vision, ios}},
		{"not JSON", "<html>", []string{vision, ios}},
		{"a media URL elsewhere", `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"itag":251,"mimeType":"audio/webm; codecs=\"opus\"","url":"https://evil.example/x"}]}}`, []string{vision, ios}},
		{"sign-in wall, after a new visitor", signInWall, []string{vision, vision, ios}},
		{"bot check, after going without a visitor", botCheck, []string{vision, vision, ios}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, r := refusing(t, vision, tt.body)
			got := video(t, r, testVideoID)
			assert.Equal(t, tt.asked, f.asked())
			assert.Equal(t, iosUserAgent, got.UserAgent, "the media host wants the client's own")
			assert.NoError(t, r.conn.refusal.current())
		})
	}
}

func TestWhatNoClientGetsPastIsAskedOnce(t *testing.T) {
	tests := []struct {
		name, body string
		is         error
	}{
		{"age", ageGate, source.ErrAgeRestricted},
		{"region", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"Not available in your country"}}`, ErrUnavailable},
		{"removed", `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`, ErrUnavailable},
		{"too many requests", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"This content isn't available, try again later."}}`, source.ErrTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, r := refusing(t, vision, tt.body)
			_, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tt.is), err.Error())
			assert.NotContains(t, f.asked(), ios)
		})
	}
}

func TestTheSecondClientGetsTheSameChecks(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) {
		f.bodies = map[string]string{vision: noPlainAudio, ios: `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"itag":140,"mimeType":"audio/mp4; codecs=\"mp4a\"","url":"https://evil.example/x"}]}}`}
	})
	_, err := New(Options{Base: f.URL}).Resolve(t.Context(), testVideoID, PreferOpus)
	require.ErrorIs(t, err, source.ErrNeedsYtDlp)
	assert.Equal(t, []string{vision, ios}, f.asked())
}

func TestTheClientThatWorksGoesFirstWhileItDoes(t *testing.T) {
	f, r := refusing(t, vision, noPlainAudio)
	clock := &clock{now: time.Now()}
	r.conn.now = clock.read

	video(t, r, "video000001")
	require.Equal(t, []string{vision, ios}, f.asked())
	video(t, r, "video000002")
	require.Equal(t, []string{vision, ios}, f.asked(), "one video may be the exception")
	video(t, r, "video000003")
	assert.Equal(t, []string{ios}, f.asked(), "the second in a row moves it to the front")

	clock.add(preferFor)
	video(t, r, "video000004")
	assert.Equal(t, []string{vision, ios}, f.asked(), "the first gets another chance")
	video(t, r, "video000005")
	assert.Equal(t, []string{ios}, f.asked(), "and one refusal puts it back")

	f.set(func(f *fakeYT) { f.bodies = map[string]string{ios: noPlainAudio} })
	video(t, r, "video000006")
	assert.Equal(t, []string{ios, vision}, f.asked())
	video(t, r, "video000007")
	assert.Equal(t, []string{vision}, f.asked(), "the preference ends with the first refusal")
}

func TestASingleOddVideoKeepsTheOrder(t *testing.T) {
	f, r := refusing(t, vision, noPlainAudio)
	video(t, r, "video000001")
	f.set(func(f *fakeYT) { f.bodies = nil })
	video(t, r, "video000002")
	f.set(func(f *fakeYT) { f.bodies = map[string]string{vision: noPlainAudio} })
	video(t, r, "video000003")
	f.asked()
	video(t, r, "video000004")
	assert.Equal(t, []string{vision, ios}, f.asked())
}

func TestCheckTriesEveryWayOnce(t *testing.T) {
	f, r := refusing(t, vision, noPlainAudio)
	got := r.Check(t.Context(), testVideoID)
	require.Len(t, got, 3)
	assert.Equal(t, "visionos", got[0].Way)
	assert.ErrorContains(t, got[0].Err, "no audio that plays")
	assert.Equal(t, "ios_producer", got[1].Way)
	require.NoError(t, got[1].Err)
	assert.Equal(t, iosUserAgent, got[1].Format.UserAgent)
	assert.Equal(t, "yt-dlp", got[2].Way)
	assert.ErrorIs(t, got[2].Err, errNoYtDlp)
	assert.Equal(t, []string{vision, ios}, f.asked())
}

func TestARefusalOfTheSecondClientHoldsOnlyThatOneBack(t *testing.T) {
	f := newFakeYT(t, 2_000_000)
	f.set(func(f *fakeYT) { f.bodies = map[string]string{vision: noPlainAudio, ios: botCheck} })
	r := New(Options{Base: f.URL})
	clock := &clock{now: time.Now()}
	r.conn.now = clock.read
	ask := func(id string) []string {
		t.Helper()
		_, err := r.Resolve(t.Context(), id, PreferOpus)
		require.ErrorIs(t, err, source.ErrNeedsYtDlp)
		return f.asked()
	}

	assert.Equal(t, []string{vision, ios}, ask("video000001"))
	assert.NoError(t, r.conn.refusal.current(), "the first client still plays other videos")
	assert.Equal(t, []string{vision}, ask("video000002"))
	clock.add(refusalPeriod)
	assert.Equal(t, []string{vision, ios}, ask("video000003"))
}
