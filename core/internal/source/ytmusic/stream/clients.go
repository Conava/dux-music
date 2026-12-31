package stream

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	clientIDVisionOS = "101"
	clientIDIOS      = "92"

	iosUserAgent = "com.google.ios.youtubeproducer/0.147.945 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)"
)

// client is an app the player endpoint answers with URLs that play as they
// are: no sign-in, no player script, no PO token. Both are taken from yt-dlp.
type client struct {
	way, name, version, id, userAgent string
	device                            map[string]string
}

var clients = [...]client{
	{
		way: "visionos", name: "VISIONOS", version: "1.02", id: clientIDVisionOS, userAgent: clientUserAgent,
		device: map[string]string{"deviceMake": "Apple", "deviceModel": "RealityDevice17,1", "osName": "visionOS", "osVersion": "26.5.23O471"},
	},
	// AAC only.
	{
		way: "ios_producer", name: "IOS_PRODUCER", version: "0.147.945", id: clientIDIOS, userAgent: iosUserAgent,
		device: map[string]string{"deviceMake": "Apple", "deviceModel": "iPhone16,2", "osName": "iPhone", "osVersion": "18.3.2.22D82"},
	},
}

const (
	// preferAfter is how many videos in a row the other client has to get
	// past the first one before it is asked first: one may be the exception.
	preferAfter = 2
	// preferFor is how long it stays in front before the first one, which
	// has the better audio, gets another chance.
	preferFor = time.Hour
)

// clientOrder remembers which client to ask first.
type clientOrder struct {
	mu      sync.Mutex
	first   int
	since   time.Time
	rescues int
	// held is until when a client refused as the second one isn't asked.
	held [len(clients)]time.Time
	// network is where this was learned.
	network context.Context
}

// pick returns the client to ask first.
func (o *clientOrder) pick(network context.Context, now time.Time) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	if network != o.network {
		o.network, o.first, o.rescues = network, 0, 0
		o.held = [len(clients)]time.Time{}
	}
	if o.first != 0 && now.Sub(o.since) >= preferFor {
		// One refusal is enough to move it back.
		o.first, o.rescues = 0, preferAfter-1
	}
	if now.Before(o.held[o.first]) {
		return (o.first + 1) % len(clients)
	}
	return o.first
}

// holdBack leaves client i alone until then.
func (o *clientOrder) holdBack(i int, until time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.held[i] = until
}

func (o *clientOrder) heldBack(i int, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return now.Before(o.held[i])
}

// worked notes that client i gave a stream, rescued after first had refused.
func (o *clientOrder) worked(i, first int, now time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case i == 0:
		o.first, o.rescues = 0, 0
	case i == first:
	case first != 0:
		o.first, o.rescues = i, 0
	default:
		if o.rescues++; o.rescues >= preferAfter {
			o.first, o.since, o.rescues = i, now, 0
		}
	}
}

// anotherMayPlay says whether a refusal is one that a different client can get
// past. Age, region and removal are the video's, and too many requests are
// the connection's whoever asks.
func anotherMayPlay(err error) bool {
	var netErr *networkError
	switch {
	case err == nil, isHeld(err), errors.As(err, &netErr):
		return false
	case errors.Is(err, source.ErrAgeRestricted), errors.Is(err, ErrUnavailable), errors.Is(err, source.ErrTooManyRequests):
		return false
	}
	return true
}

// otherClient asks the client that was not first, once. It reports why that
// one failed only to the log: first's refusal is what counts. A refusal of
// the other holds only that one back.
func (r *Resolver) otherClient(ctx context.Context, id string, prefer Prefer, first int) (Format, bool) {
	other := (first + 1) % len(clients)
	if r.order.heldBack(other, r.conn.now()) {
		return Format{}, false
	}
	vd, err := r.visitor.get(ctx, r)
	if err != nil {
		return Format{}, false
	}
	f, err := r.nativeOnce(ctx, clients[other], id, prefer, vd)
	if err != nil {
		log.Debugf("youtube music: %s failed too: %v", clients[other].way, err)
		if source.ConnectionRefused(err) && !isHeld(err) {
			period, _ := refusalTimes(err)
			r.order.holdBack(other, r.conn.now().Add(period))
		}
		return Format{}, false
	}
	r.order.worked(other, first, r.conn.now())
	return f, true
}

// Tried is what one way of getting a stream did with a video.
type Tried struct {
	Way    string
	Format Format
	Err    error
}

// Check asks every anonymous way for the video once, whatever the others say.
// It is a diagnostic: it uses no cache and no session and changes no order.
func (r *Resolver) Check(ctx context.Context, id string) []Tried {
	if !videoIDPattern.MatchString(id) {
		return []Tried{{Way: "video id", Err: errors.New("not a video id")}}
	}
	ctx = source.WithUrgency(ctx, source.Due)
	var out []Tried
	for _, c := range clients {
		t := Tried{Way: c.way}
		var vd string
		if vd, t.Err = r.visitor.get(ctx, r); t.Err == nil {
			t.Format, t.Err = r.nativeOnce(ctx, c, id, PreferOpus, vd)
		}
		out = append(out, t)
	}
	t := Tried{Way: "yt-dlp", Err: errNoYtDlp}
	if r.ytdlp != "" {
		t.Format, t.Err = r.viaYtDlp(ctx, id, PreferOpus)
	}
	return append(out, t)
}
