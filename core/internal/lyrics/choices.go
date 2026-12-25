package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"
	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/source"
)

// Choice is one source's lyrics for a track, for the user to pick from. Picked,
// they show exactly as the source sent them.
type Choice struct {
	Source string `json:"source"`
	Name   string `json:"name"`
	Timing string `json:"timing"` // syllable, word, line, plain
}

// Choices is what the user can pick from, and what Automatic makes of it.
type Choices struct {
	Choices []Choice `json:"choices"`
	// Auto is nil when no source has lyrics.
	Auto *Auto `json:"auto"`
}

// Auto is the automatic pick: the source it shows, the timing it shows it
// with, and what it did.
type Auto struct {
	Choice
	Match Match `json:"match"`
	// Seconds is how far it moved the lyrics, later when positive, in the
	// middle of the song.
	Seconds float64 `json:"seconds"`
	// Stretched says it moved one end of the song by more than the other.
	Stretched bool `json:"stretched"`
	// With names the other sources that were matched together with it.
	With []string `json:"with"`

	measured bool
}

// Match is how the automatic pick's timing stands to the track's audio.
type Match string

const (
	MatchSure        Match = "matched"
	MatchUnsure      Match = "unsure"
	MatchOther       Match = "other-version" // timed for another version, so only its text shows
	MatchNotMeasured Match = "not-measured"
	MatchFile        Match = "file"
)

func autoOf(o outcome) *Auto {
	if !o.res.Found || o.res.Instrumental {
		return nil
	}
	a := &Auto{Choice: choiceOf(o.from), Seconds: o.moved.offAt(middleOf(o.from)), With: []string{}, measured: o.fit.Measured}
	a.Timing = timingOf(o.res)
	switch {
	case o.res.Source == duxlyrics.Sidecar:
		a.Match = MatchFile
	case len(o.from.Synced) > 0 && len(o.res.Synced) == 0:
		a.Match = MatchOther
	case !o.fit.Measured:
		a.Match = MatchNotMeasured
	case !o.fit.sure():
		a.Match = MatchUnsure
	default:
		a.Match = MatchSure
		for _, r := range o.with {
			if name := choiceOf(r).Name; name != a.Name && !slices.Contains(a.With, name) {
				a.With = append(a.With, name)
			}
		}
	}
	const drift = 0.5 // seconds from the first line to the last
	if n := len(o.from.Synced); n > 0 {
		a.Stretched = math.Abs(o.moved.Stretch*float64(o.from.Synced[n-1].Start-o.from.Synced[0].Start)) >= drift
	}
	return a
}

// Choices lists what the last automatic pick for a track weighed, so the
// list matches it and asks nobody. Without one, or once there is audio it
// didn't have, it weighs again.
func (s *Service) Choices(ctx context.Context, ref source.Ref) (Choices, error) {
	t, err := s.trackOf(ctx, ref)
	if err != nil {
		return Choices{}, err
	}
	d, ok := s.lastDecision(key(&t))
	if !ok || !d.measurable && s.recording(ctx, t) != nil {
		var best *duxlyrics.Result
		best, d = s.weigh(ctx, s.client, t)
		// A pick by the audio settles the matter: no later one shows it, so
		// what the menu says Automatic did has to show from here.
		if d.measurable && best != nil && ctx.Err() == nil {
			s.mu.Lock()
			if w := s.warmedLocked(d.key); w != nil {
				w.res = best
			}
			s.mu.Unlock()
			s.reshowAs(t, best)
		}
	}
	if d.choices == nil {
		d.choices = []Choice{}
	}
	return Choices{Choices: d.choices, Auto: d.auto}, nil
}

// choicesOf is the answers with lyrics, one per source, each as it would show.
func choicesOf(results, loose []*duxlyrics.Result) []Choice {
	out := []Choice{}
	var seen []duxlyrics.Provider
	for _, r := range append(slices.Clip(results), loose...) {
		// a lyrics file beside the track answers for every provider
		if !r.Found || r.Instrumental || slices.Contains(seen, r.Source) {
			continue
		}
		seen = append(seen, r.Source)
		out = append(out, choiceOf(rawOf(results, loose, r.Source)))
	}
	return out
}

func choiceOf(r *duxlyrics.Result) Choice {
	c := Choice{Source: string(r.Source), Name: r.Attribution.Name, Timing: timingOf(r)}
	if name, ok := providerNames[r.Source]; ok && c.Name == "" {
		c.Name = name
	}
	return c
}

// rawOf is src's answer as it sent it: the one found for the track, unless
// only a loose one has timing. Nil when it has none.
func rawOf(results, loose []*duxlyrics.Result, src duxlyrics.Provider) *duxlyrics.Result {
	var text *duxlyrics.Result
	for _, r := range append(slices.Clip(results), loose...) {
		if r.Source != src || !r.Found {
			continue
		}
		if len(r.Synced) > 0 {
			return r
		}
		if text == nil {
			text = r
		}
	}
	return text
}

// syllableShare of the words must come in parts to call it syllable timing.
// Sources that have it split only the words sung over several notes, and ones
// with word timing have a stray split here and there.
const syllableShare = 0.05

func timingOf(r *duxlyrics.Result) string {
	switch tier(answer{res: r}) {
	case 2:
	case 1:
		return "line"
	default:
		return "plain"
	}
	words, split := 0, 0
	for _, line := range r.Synced {
		parts := 0
		for i, w := range line.Words {
			if folded(w.Text) != "" {
				parts++
			}
			// "ah-ah" counts as two words
			if i < len(line.Words)-1 && !strings.HasSuffix(w.Text, " ") && !strings.HasSuffix(w.Text, "-") {
				continue
			}
			if parts > 0 {
				words++
			}
			if parts > 1 {
				split++
			}
			parts = 0
		}
	}
	if split > 0 && float64(split) >= syllableShare*float64(words) {
		return "syllable"
	}
	return "word"
}

func (s *Service) chosenPath(k string) string {
	return filepath.Join(s.cfg.DataDir, "lyrics-chosen", hashed(k)+".json")
}

// storedChoice is the file of a source chosen by hand.
type storedChoice struct {
	duxlyrics.Result
	// Raw says the lyrics are as the source sent them. An older file can lack
	// their timing.
	Raw bool `json:"raw"`
}

// chosen is what the user picked for this track, kept apart from the cache
// so it never expires and works offline, and whether that is all of it.
func (s *Service) chosen(k string) (*duxlyrics.Result, bool) {
	data, err := os.ReadFile(s.chosenPath(k))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		log.Warnf("lyrics: %v", err)
		return nil, false
	}
	var c storedChoice
	if err := json.Unmarshal(data, &c); err != nil {
		log.Warnf("lyrics: %s is unreadable: %v", s.chosenPath(k), err)
		return nil, false
	}
	return &c.Result, c.Raw || len(c.Synced) > 0
}

func (s *Service) isChosen(k string) bool {
	res, _ := s.chosen(k)
	return res != nil
}

// Choose keeps one source's lyrics for a track from now on; an empty source
// goes back to automatic.
func (s *Service) Choose(ctx context.Context, ref source.Ref, src string) error {
	t, err := s.trackOf(ctx, ref)
	if err != nil {
		return err
	}
	k := key(&t)
	if src == "" {
		if err := os.Remove(s.chosenPath(k)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		s.reshow(k)
		return nil
	}
	res, err := s.raw(ctx, t, src)
	if err == nil {
		err = s.storeChoice(k, res)
	}
	if err != nil {
		return err
	}
	s.reshow(k)
	return nil
}

func (s *Service) raw(ctx context.Context, t source.Track, src string) (*duxlyrics.Result, error) {
	results, loose := s.gather(ctx, s.client, t)
	if res := rawOf(results, loose, duxlyrics.Provider(src)); res != nil {
		return res, nil
	}
	return nil, fmt.Errorf("%s has no lyrics for this track", src)
}

func (s *Service) storeChoice(k string, res *duxlyrics.Result) error {
	path := s.chosenPath(k)
	data, err := json.Marshal(storedChoice{*res, true})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = atomicfile.WriteFile(path, data, 0o600)
	}
	return err
}

// completeChoice asks the source of an older choice for what the file lacks.
func (s *Service) completeChoice(ctx context.Context, t source.Track, src duxlyrics.Provider) {
	k := key(&t)
	res, err := s.raw(ctx, t, string(src))
	if err != nil {
		log.Debugf("lyrics: %q as %s sends them: %v", t.Title, src, err)
		return
	}
	// the user may have chosen another one meanwhile
	if now, raw := s.chosen(k); now == nil || raw || now.Source != src {
		return
	}
	if err := s.storeChoice(k, res); err != nil {
		log.Warnf("lyrics: %v", err)
		return
	}
	if len(res.Synced) > 0 {
		s.show(ctx, &t, Event{Library: t.Library, ID: t.ID, State: "ready", Result: res, Chosen: true})
	}
}
