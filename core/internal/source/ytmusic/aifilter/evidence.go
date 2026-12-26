package aifilter

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	evidenceFile = "evidence.txt"
	// evidencePerSubject bounds the tracks remembered for one artist or album.
	evidencePerSubject = 64
	evidenceMax        = 40000
	// evidenceRefresh is how much later an entry must expire to be written again.
	evidenceRefresh = 24 * time.Hour
	ownerMax        = 8192
	// An artist is AI when at least evidenceArtistMin of its checked tracks
	// are labelled and no more than one in ten of them is clean.
	evidenceArtistMin = 3
	// An album is AI when at least evidenceAlbumMin of its checked tracks are
	// labelled and none is clean.
	evidenceAlbumMin = 2
)

var subjectPattern = regexp.MustCompile(`^[AB][A-Za-z0-9_-]{4,64}$`)

// evidence is what the label checks said about the tracks of one artist or
// album: each track once, until its answer expires.
type evidence struct {
	labelled, clean map[string]time.Time
}

// NoteTrack says whose track id is: its primary artist's channel and its
// album. The verdict of the track, known or still to come, counts as evidence
// for both; featured artists are not counted.
func (c *Checker) NoteTrack(id, artist, album string) {
	if !videoPattern.MatchString(id) {
		return
	}
	var subjects []string
	for prefix, v := range map[string]string{"A": artist, "B": album} {
		if s := prefix + v; v != "" && subjectPattern.MatchString(s) {
			subjects = append(subjects, s)
		}
	}
	if len(subjects) == 0 {
		return
	}
	c.ensureLoaded()
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.opt.Now()
	switch c.knownLocked(id) {
	case AI:
		c.addEvidenceLocked(subjects, id, true, now.Add(negativeTTL))
	case Clean:
		c.addEvidenceLocked(subjects, id, false, c.clean[id])
	default:
		if len(c.owner) >= ownerMax {
			clear(c.owner)
		}
		c.owner[id] = subjects
	}
}

// ArtistAI says whether the checks of an artist's tracks clearly show it as
// AI: the answer flips back when clean tracks come in or the evidence expires.
func (c *Checker) ArtistAI(artist string) bool {
	c.ensureLoaded()
	l, cl := c.evidenceCounts("A" + artist)
	return l >= evidenceArtistMin && 9*cl <= l
}

// AlbumAI says whether every checked track of an album is labelled.
func (c *Checker) AlbumAI(album string) bool {
	c.ensureLoaded()
	l, cl := c.evidenceCounts("B" + album)
	return l >= evidenceAlbumMin && cl == 0
}

func (c *Checker) evidenceCounts(subject string) (labelled, clean int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ev := c.evid[subject]
	if ev == nil {
		return 0, 0
	}
	now := c.opt.Now()
	for _, until := range ev.labelled {
		if now.Before(until) {
			labelled++
		}
	}
	for _, until := range ev.clean {
		if now.Before(until) {
			clean++
		}
	}
	return labelled, clean
}

// settleLocked turns a verdict that just came in into evidence for the
// subjects its track was noted under.
func (c *Checker) settleLocked(id string, ai bool, until time.Time) {
	if subjects, ok := c.owner[id]; ok {
		delete(c.owner, id)
		c.addEvidenceLocked(subjects, id, ai, until)
	}
}

func (c *Checker) addEvidenceLocked(subjects []string, id string, ai bool, until time.Time) {
	changed := false
	for _, s := range subjects {
		ev := c.evid[s]
		if ev == nil {
			if c.evidN >= evidenceMax {
				clear(c.evid)
				c.evidN = 0
			}
			ev = &evidence{labelled: map[string]time.Time{}, clean: map[string]time.Time{}}
			c.evid[s] = ev
		}
		mine, other := ev.clean, ev.labelled
		if ai {
			mine, other = ev.labelled, ev.clean
		}
		if _, had := other[id]; had {
			delete(other, id)
			c.evidN--
		}
		had, ok := mine[id]
		if ok && until.Sub(had) < evidenceRefresh {
			continue
		}
		if !ok {
			for len(ev.labelled)+len(ev.clean) >= evidencePerSubject {
				dropSoonest(ev)
				c.evidN--
			}
			c.evidN++
		}
		mine[id] = until
		changed = true
	}
	if changed {
		c.dirty.evidence = true
		c.scheduleSaveLocked()
	}
}

func dropSoonest(ev *evidence) {
	var from map[string]time.Time
	var oldest string
	var at time.Time
	for _, m := range []map[string]time.Time{ev.labelled, ev.clean} {
		for id, until := range m {
			if from == nil || until.Before(at) {
				from, oldest, at = m, id, until
			}
		}
	}
	delete(from, oldest)
}

func (c *Checker) loadEvidenceLocked() {
	data, err := readCapped(filepath.Join(c.opt.Dir, evidenceFile), evidenceMax*96)
	if err != nil {
		return
	}
	now := c.opt.Now()
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 || c.evidN >= evidenceMax || !subjectPattern.MatchString(f[0]) || !videoPattern.MatchString(f[1]) || (f[2] != "L" && f[2] != "C") {
			continue
		}
		unix, err := strconv.ParseInt(f[3], 10, 64)
		until := time.Unix(unix, 0)
		if err != nil || !now.Before(until) {
			continue
		}
		if latest := now.Add(negativeTTL); until.After(latest) {
			until = latest
		}
		c.addEvidenceLocked([]string{f[0]}, f[1], f[2] == "L", until)
	}
}

func (c *Checker) evidenceTextLocked() []byte {
	var b strings.Builder
	now := c.opt.Now()
	for s, ev := range c.evid {
		for _, m := range []struct {
			tag string
			set map[string]time.Time
		}{{"L", ev.labelled}, {"C", ev.clean}} {
			for id, until := range m.set {
				if now.Before(until) {
					b.WriteString(s + " " + id + " " + m.tag + " " + strconv.FormatInt(until.Unix(), 10) + "\n")
				}
			}
		}
	}
	return []byte(b.String())
}
