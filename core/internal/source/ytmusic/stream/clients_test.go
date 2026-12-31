package stream

import (
	"testing"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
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

func TestWhichClientsAreAsked(t *testing.T) {
	const foreign = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"itag":251,"mimeType":"audio/webm; codecs=\"opus\"","url":"https://evil.example/x"}]}}`
	both, only := []string{vision, ios}, []string{vision}
	tests := []struct {
		name, first, second string
		asked               []string
		is                  error // nil: it plays
	}{
		{"a working first client is the only one asked", "", "", only, nil},
		{"nothing that plays as it is", noPlainAudio, "", both, nil},
		{"not JSON", "<html>", "", both, nil},
		{"streaming data missing", `{"playabilityStatus":{"status":"OK"}}`, "", both, nil},
		{"a media URL elsewhere", foreign, "", both, nil},
		{"sign-in wall, after a new visitor", signInWall, "", []string{vision, vision, ios}, nil},
		{"bot check, after going without a visitor", botCheck, "", []string{vision, vision, ios}, nil},
		{"the second client gets the same checks", noPlainAudio, foreign, both, source.ErrNeedsYtDlp},
		{"age is the video's", ageGate, "", only, source.ErrAgeRestricted},
		{"region is the video's", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"Not available in your country"}}`, "", only, ErrUnavailable},
		{"removal is the video's", `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`, "", only, ErrUnavailable},
		{"too many requests are anyone's", `{"playabilityStatus":{"status":"UNPLAYABLE","reason":"This content isn't available, try again later."}}`, "", only, source.ErrTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeYT(t, 2_000_000)
			f.set(func(f *fakeYT) {
				f.bodies = map[string]string{}
				if tt.first != "" {
					f.bodies[vision] = tt.first
				}
				if tt.second != "" {
					f.bodies[ios] = tt.second
				}
			})
			r := New(Options{Base: f.URL})
			got, err := r.Resolve(t.Context(), testVideoID, PreferOpus)
			asked := f.asked()
			if tt.is != nil {
				require.ErrorIs(t, err, tt.is)
				if len(tt.asked) == 1 {
					assert.NotContains(t, asked, ios)
					return
				}
				assert.Equal(t, tt.asked, asked)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.asked, asked)
			if len(tt.asked) > 1 {
				assert.Equal(t, iosUserAgent, got.UserAgent, "the media host wants the client's own")
			}
			assert.NoError(t, r.conn.refusal.current())
		})
	}
}

func TestTheClientThatWorksGoesFirstWhileItDoes(t *testing.T) {
	st := testenv.NewSteps(t)
	f, r := refusing(t, vision, noPlainAudio)
	clock := &clock{now: time.Now()}
	r.conn.now = clock.read
	refuse := func(client string) {
		f.set(func(f *fakeYT) { f.bodies = map[string]string{client: noPlainAudio} })
	}

	st.Step("one odd video may be the exception")
	video(t, r, "video000001")
	require.Equal(st, []string{vision, ios}, f.asked())
	f.set(func(f *fakeYT) { f.bodies = nil })
	video(t, r, "video000002")
	refuse(vision)
	video(t, r, "video000003")
	f.asked()
	video(t, r, "video000004")
	require.Equal(st, []string{vision, ios}, f.asked())

	st.Step("the second in a row moves the other to the front")
	video(t, r, "video000005")
	assert.Equal(st, []string{ios}, f.asked())

	st.Step("the first gets another chance after a while, and one refusal puts it back")
	clock.add(preferFor)
	video(t, r, "video000006")
	assert.Equal(st, []string{vision, ios}, f.asked())
	video(t, r, "video000007")
	assert.Equal(st, []string{ios}, f.asked())

	st.Step("the preference ends with the first refusal")
	refuse(ios)
	video(t, r, "video000008")
	assert.Equal(st, []string{ios, vision}, f.asked())
	video(t, r, "video000009")
	assert.Equal(st, []string{vision}, f.asked())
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
