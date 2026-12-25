package lyrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/Conava/dux-music/core/internal/source"
)

// matched is what was picked for a track by its audio. It is kept, so the
// track shows it from the start of its next play, with no audio at hand, no
// network and nothing asked again.
type matched struct {
	Result  *duxlyrics.Result `json:"result"`
	Choices []Choice          `json:"choices"`
	Auto    *Auto             `json:"auto"`
}

func (m matched) decision(k string) decision {
	return decision{key: k, choices: m.Choices, auto: m.Auto}
}

// matchedName holds everything a pick depends on besides the answers.
func (s *Service) matchedName(t source.Track) string {
	return fmt.Sprintf("v%d/matched/%q", fitVersion, []any{key(&t), t.Title, t.Artist, t.Duration, s.providers.enabled()})
}

func (s *Service) matchedFor(t source.Track) (matched, bool) {
	var m matched
	if !s.fitting() || !s.readFit(s.matchedName(t), &m) || m.Result == nil || m.Auto == nil {
		return matched{}, false
	}
	// one kept from before may still have it
	m.Result = withoutHeader(m.Result, t.Title, t.Artist)
	return m, true
}

// settled is the pick from the answers at hand and what was matched before.
// Without the audio the match stands. With it a sure match only gives way to
// another as good, as a source that fails to answer leaves less to go by. A
// lyrics file of the user's own goes before all.
func (s *Service) settled(t source.Track, res *duxlyrics.Result, d decision) (*duxlyrics.Result, decision) {
	measured := d.auto != nil && d.auto.measured
	sure := measured && d.auto.Match == MatchSure
	old, ok := s.matchedFor(t)
	if res.Source == EmbeddedSource {
		// or the next play would start with an old match
		if err := os.Remove(s.fitPath(s.matchedName(t))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warnf("lyrics: %v", err)
		}
	}
	better := !ok || ofTheTrack(res) || sure && tier(answer{res: res}) >= tier(answer{res: old.Result}) ||
		measured && old.Auto.Match != MatchSure
	if !better {
		kept := old.decision(d.key)
		kept.measurable = d.measurable
		return old.Result, kept
	}
	if measured {
		s.writeFit(s.matchedName(t), matched{Result: res, Choices: d.choices, Auto: d.auto})
	}
	return res, d
}

// readFit reads what writeFit kept under name, and marks it as used, as
// pruneFits goes by the time of the last use.
func (s *Service) readFit(name string, into any) bool {
	path := s.fitPath(name)
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, into) != nil {
		return false
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	return true
}
