package recommend

import (
	"slices"
	"strings"
)

// How near two genres are.
type nearness int

const (
	// genreUnknown is when one side has no genre, or none that says anything.
	genreUnknown nearness = iota
	// genreFar are different families, as techno and metal.
	genreFar
	// genreKin is one family with different styles, as house and hardcore.
	genreKin
	// genreBroad is one family where a side only names the family.
	genreBroad
	// genreNear is the same style.
	genreNear
)

// styles files the words of genre tags under family/style, or under the
// family alone when the word says no more than that. "pop" and "indie" go
// with everything, so they aren't here.
var styles = map[string]string{
	"electronic": "electronic", "electronica": "electronic", "electro": "electronic", "edm": "electronic", "dance": "electronic", "rave": "electronic",
	"hardcore": "electronic/hard", "hardstyle": "electronic/hard", "rawstyle": "electronic/hard", "gabber": "electronic/hard", "gabba": "electronic/hard",
	"frenchcore": "electronic/hard", "speedcore": "electronic/hard", "terrorcore": "electronic/hard", "uptempo": "electronic/hard", "hardtek": "electronic/hard",
	"tekno": "electronic/hard", "jumpstyle": "electronic/hard", "hard dance": "electronic/hard", "hard bass": "electronic/hard",
	"house": "electronic/house", "garage house": "electronic/house", "techno": "electronic/techno", "trance": "electronic/trance", "psytrance": "electronic/trance",
	"dubstep": "electronic/bass", "drum and bass": "electronic/bass", "dnb": "electronic/bass", "jungle": "electronic/bass", "breakbeat": "electronic/bass", "uk garage": "electronic/bass",
	"ambient": "electronic/ambient", "idm": "electronic/ambient", "downtempo": "electronic/ambient", "chillout": "electronic/ambient", "trip hop": "electronic/ambient",
	"synthwave": "electronic/synth", "synthpop": "electronic/synth", "synth pop": "electronic/synth", "eurodance": "electronic/eurodance",

	"rock": "rock", "alternative": "rock", "metal": "rock/metal", "metalcore": "rock/metal", "deathcore": "rock/metal", "djent": "rock/metal", "nu metal": "rock/metal",
	"punk": "rock/punk", "hardcore punk": "rock/punk", "post hardcore": "rock/punk", "melodic hardcore": "rock/punk", "emo": "rock/punk", "screamo": "rock/punk", "ska": "rock/punk",
	"grunge": "rock/grunge", "shoegaze": "rock/shoegaze", "britpop": "rock/britpop",

	"rap": "hip hop", "hip hop": "hip hop", "hiphop": "hip hop", "hardcore hip hop": "hip hop", "trap": "hip hop/trap", "drill": "hip hop/drill", "grime": "hip hop/grime",
	"jazz": "jazz", "swing": "jazz/swing", "bebop": "jazz/bebop", "bossa nova": "jazz/bossa nova",
	"soul": "soul", "r and b": "soul", "rnb": "soul", "funk": "soul/funk", "disco": "soul/disco", "gospel": "soul/gospel",
	"classical": "classical", "baroque": "classical/baroque", "opera": "classical/opera", "symphony": "classical", "orchestral": "classical",
	"folk": "folk", "country": "folk/country", "bluegrass": "folk/country", "americana": "folk/country", "singer songwriter": "folk/songwriter",
	"reggae": "reggae", "dancehall": "reggae/dancehall", "dub": "reggae/dub", "latin": "latin", "reggaeton": "latin/reggaeton", "salsa": "latin/salsa", "bachata": "latin/bachata", "cumbia": "latin/cumbia",
}

// phrases are the entries of styles that are more than a word, the longest first.
var phrases = func() (out []string) {
	for k := range styles {
		if strings.Contains(k, " ") {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return out
}()

// says is false for tags that tell nothing about how something sounds.
func says(genre string) bool {
	switch genre {
	case "", "music", "pop", "indie", "other", "unknown", "misc", "miscellaneous", "various", "genre", "soundtrack":
		return false
	}
	return true
}

var spelling = strings.NewReplacer("-", " ", "_", " ", "&", " and ", "/", " ")

// spell is a folded genre as styles spells it, a space around each word.
func spell(genre string) string {
	return " " + strings.Join(strings.Fields(spelling.Replace(genre)), " ") + " "
}

// stylesOf are the entries of styles a folded genre falls under.
func stylesOf(genre string) []string {
	rest := spell(genre)
	var out []string
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, p := range phrases {
		if strings.Contains(rest, " "+p+" ") {
			add(styles[p])
			rest = strings.ReplaceAll(rest, " "+p+" ", " ")
		}
	}
	for _, w := range strings.Fields(rest) {
		if s, ok := styles[w]; ok {
			add(s)
		}
	}
	// "alternative metal" is metal, not all of rock.
	return slices.DeleteFunc(out, func(s string) bool {
		return !strings.Contains(s, "/") && slices.ContainsFunc(out, func(o string) bool { return strings.HasPrefix(o, s+"/") })
	})
}

func family(style string) string {
	f, _, _ := strings.Cut(style, "/")
	return f
}

// sound is what is known about how a track or an artist sounds.
type sound struct {
	// tags are the folded genres that say something, styles what they fall under.
	tags, styles []string
}

func soundOf(genres []string) sound {
	var s sound
	for _, g := range genres {
		if !says(g) || slices.Contains(s.tags, g) {
			continue
		}
		s.tags = append(s.tags, g)
		for _, st := range stylesOf(g) {
			if !slices.Contains(s.styles, st) {
				s.styles = append(s.styles, st)
			}
		}
	}
	return s
}

// soundLike is the sound of one style, family or genre that is neither.
func soundLike(kind string) sound {
	if strings.Contains(kind, "/") || broad(kind) {
		return sound{tags: []string{kind}, styles: []string{kind}}
	}
	return sound{tags: []string{kind}}
}

func (s sound) known() bool { return len(s.tags) > 0 }

// exact says whether anything of s is more than the name of a family.
func (s sound) exact() bool {
	return slices.ContainsFunc(s.tags, func(g string) bool { return !broad(g) })
}

// broad genres are families: Rock, Electronic.
func broad(genre string) bool {
	st := styles[strings.TrimSpace(spell(genre))]
	return st != "" && !strings.Contains(st, "/")
}

func (s sound) near(o sound) nearness {
	if !s.known() || !o.known() {
		return genreUnknown
	}
	for _, g := range s.tags {
		if !broad(g) && slices.Contains(o.tags, g) {
			return genreNear
		}
	}
	best := genreUnknown
	for _, a := range s.styles {
		for _, b := range o.styles {
			now := genreFar
			switch {
			case a == b && strings.Contains(a, "/"):
				return genreNear
			case family(a) != family(b):
			case strings.Contains(a, "/") && strings.Contains(b, "/"):
				now = genreKin
			default:
				now = genreBroad
			}
			best = max(best, now)
		}
	}
	return best
}
