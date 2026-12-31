package scrobble

// Hearts go to ListenBrainz as recording feedback. They wait in the same
// queue as plays, but one heart follows another: a removal must not overtake
// the heart it takes back.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const targetHeart = "listenbrainz-heart"

var errNoRecording = permanentError{errors.New("MusicBrainz knows no such recording")}

// Heart reports a heart the user set or removed on a track.
func (s *Service) Heart(library, id string, loved bool) {
	if !s.wantsHeart(library) && !s.heartWaits(library, id) {
		return
	}
	li := Listen{Library: library, ID: id, PlayedAt: time.Now().UTC()}
	if found, err := s.named(li); err == nil {
		li = found
	}
	s.mu.Lock()
	// Signed out meanwhile: no later account may get it.
	if s.settings.ListenBrainz.Connected {
		s.queue.add(pending{Target: targetHeart, Listen: li, Loved: loved})
	}
	s.mu.Unlock()
	go s.flushHearts()
}

// heartWaits says that a heart of this track is still queued while the account
// is off. A newer one is queued behind it, so the older one isn't the last word.
func (s *Service) heartWaits(library, id string) bool {
	return s.accountOff() && slices.ContainsFunc(s.queue.snapshot(), func(p pending) bool {
		return p.Target == targetHeart && p.Library == library && p.ID == id
	})
}

// accountOff says that ListenBrainz is signed in but switched off.
func (s *Service) accountOff() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.ListenBrainz.Connected && !s.settings.ListenBrainz.Enabled
}

func (s *Service) wantsHeart(library string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.settings.ListenBrainz
	return s.settings.Hearts && a.Connected && a.Enabled && !slices.Contains(s.settings.NoAccountsLibraries, library)
}

// named fills in what the track of li is called.
func (s *Service) named(li Listen) (Listen, error) {
	ctx, cancel := context.WithTimeout(s.ctx, callTimeout)
	defer cancel()
	tracks, err := s.cfg.Libraries.Tracks(ctx, []source.Ref{{Library: li.Library, ID: li.ID}})
	if err != nil {
		return li, err
	}
	if len(tracks) != 1 || tracks[0].Title == "" {
		return li, errors.New("the track has no title")
	}
	found := listenOf(tracks[0], li.PlayedAt)
	found.Library, found.ID = li.Library, li.ID
	return found, nil
}

// flushHearts sends the waiting hearts in order. A failure that may pass ends
// the run; a track whose library can't say what it is waits alone.
func (s *Service) flushHearts() {
	s.hearts.Lock()
	defer s.hearts.Unlock()
	for _, p := range s.queue.snapshot() {
		if p.Target != targetHeart {
			continue
		}
		var err error
		if s.wantsHeart(p.Library) {
			li := p.Listen
			if li.Title == "" {
				if li, err = s.named(li); err != nil {
					if errors.Is(err, source.ErrNotFound) || s.removed(p.Library) {
						s.queue.remove([]pending{p})
					}
					continue
				}
			}
			err = s.sendHeart(li, p.Loved)
		} else if s.accountOff() {
			return // queued hearts go out once it is on again
		}
		if err != nil && !permanent(err) {
			log.Debugf("queued heart: %v", err)
			return
		}
		if err != nil {
			log.Infof("heart for %q not sent: %v", p.Title, err)
		}
		s.queue.remove([]pending{p})
	}
}

func (s *Service) sendHeart(li Listen, loved bool) error {
	token, err := s.cfg.Secrets.Get(secretsLB, "token")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*callTimeout)
	defer cancel()
	mbid, err := s.lb.recording(ctx, token, li)
	if err != nil {
		return err
	}
	score := 0
	if loved {
		score = 1
	}
	return s.lb.do(ctx, http.MethodPost, "/1/feedback/recording-feedback", token, map[string]any{"recording_mbid": mbid, "score": score}, nil)
}

// recording is the MusicBrainz id feedback is filed under.
func (l listenBrainz) recording(ctx context.Context, token string, li Listen) (string, error) {
	q := url.Values{"artist_name": {li.Artist}, "recording_name": {li.Title}}
	if li.Album != "" {
		q.Set("release_name", li.Album)
	}
	var out struct {
		MBID string `json:"recording_mbid"`
	}
	if err := l.do(ctx, http.MethodGet, "/1/metadata/lookup/?"+q.Encode(), token, nil, &out); err != nil {
		return "", err
	}
	if out.MBID == "" {
		return "", errNoRecording
	}
	return out.MBID, nil
}
