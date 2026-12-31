// Package artists answers the artist page: info, image and the playlists
// holding an artist's tracks. The library comes first; online services fill
// in an image or biography it lacks, when the user allows it.
package artists

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// ProviderFanartTV needs the user's API key.
const ProviderFanartTV = "fanarttv"

const (
	// onlineWait bounds the online part of one request.
	onlineWait = 20 * time.Second
	// closeWait bounds Close.
	closeWait = 3 * time.Second
)

type Config struct {
	// Get returns a library's working source.
	Get func(lib string) (source.Source, error)
	// Stored is the cover id the index has for an artist, "" when it has none; may be nil.
	Stored func(ctx context.Context, lib, id string) string
	// Local are the local playlists; nil until they are open.
	Local func() *playlists.Store
	// Online says whether online lookups may be made.
	Online   func() bool
	Secrets  source.Secrets
	CacheDir string
	Version  string
	// Lang is the system language ("de"), for Wikipedia.
	Lang string
	// Publish sends TopicPlaylists when a library's playlist index changed.
	Publish func(topic string, data any)
}

type Service struct {
	cfg    Config
	online *online

	mu   sync.Mutex
	keys map[string]string
	// open is the artist whose page was asked for last.
	open string
	// index is each server library's playlists by the artists in them.
	index map[string]*plIndex
}

func New(cfg Config) *Service {
	s := &Service{cfg: cfg, keys: map[string]string{}, index: map[string]*plIndex{}}
	s.online = newOnline(filepath.Join(cfg.CacheDir, "artists"), cfg.Version, cfg.Lang, s.key)
	return s
}

// Close ends the pictures being asked for again behind their answers.
func (s *Service) Close() {
	if !s.online.work.Close(closeWait) {
		log.Infof("artists: stopped waiting for lookups after %s", closeWait)
	}
}

// MusicBrainzID is the id of the artist called name, "" when MusicBrainz has no sure match. It sends the name and
// shares the one request a second with the artist pages; allowed is asked once
// its turn has come, and when it says no, nothing is sent.
func (s *Service) MusicBrainzID(ctx context.Context, name string, allowed func() bool) (string, error) {
	return s.online.musicBrainzID(ctx, name, allowed)
}

// Genres are what MusicBrainz lists for the artists of these names, by name and
// the most fitting first. One it has no sure match for is missing. The names go
// out in one request; allowed is asked as for MusicBrainzID.
func (s *Service) Genres(ctx context.Context, names []string, allowed func() bool) (map[string][]string, error) {
	return s.online.genres(ctx, names, allowed)
}

func secretID(provider string) string { return "artistinfo-" + provider }

// key is the user's API key for a provider. It is read from the keyring until
// that succeeds or says there is none, so unlocking it later is enough.
func (s *Service) key(provider string) string {
	s.mu.Lock()
	k, ok := s.keys[provider]
	s.mu.Unlock()
	if ok {
		return k
	}
	k, err := s.cfg.Secrets.Get(secretID(provider), "apiKey")
	if err != nil && !errors.Is(err, source.ErrNoSecret) {
		log.Warnf("artists: can't read the %s key: %v", provider, err)
		return ""
	}
	s.mu.Lock()
	s.keys[provider] = k
	s.mu.Unlock()
	return k
}

func (s *Service) SetKey(provider, key string) error {
	if provider != ProviderFanartTV {
		return fmt.Errorf("provider must be %s", ProviderFanartTV)
	}
	key = strings.TrimSpace(key)
	if len(key) > 128 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' }) {
		return errors.New("that doesn't look like an API key")
	}
	var err error
	if key == "" {
		err = s.cfg.Secrets.Delete(secretID(provider))
	} else {
		err = s.cfg.Secrets.Set(secretID(provider), "apiKey", key)
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.keys[provider] = key
	s.mu.Unlock()
	return nil
}

type Provider struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Uses     []string `json:"uses"`
	NeedsKey bool     `json:"needsKey"`
	HasKey   bool     `json:"hasKey"`
}

type Status struct {
	Online    bool       `json:"online"`
	Providers []Provider `json:"providers"`
}

func (s *Service) Status() Status {
	return Status{Online: s.cfg.Online(), Providers: []Provider{
		{ID: "musicbrainz", Name: "MusicBrainz", Uses: []string{"ids"}},
		{ID: "wikimedia", Name: "Wikidata, Wikipedia and Wikimedia Commons", Uses: []string{"image", "biography"}},
		{ID: ProviderFanartTV, Name: "fanart.tv", Uses: []string{"image"}, NeedsKey: true, HasKey: s.key(ProviderFanartTV) != ""},
	}}
}

// Info is the library's artist info, with an online biography when the
// library has none.
func (s *Service) Info(ctx context.Context, lib, id string) (source.ArtistInfo, error) {
	s.mu.Lock()
	s.open = lib + "\x00" + id
	s.mu.Unlock()
	src, err := s.cfg.Get(lib)
	if err != nil {
		return source.ArtistInfo{}, err
	}
	d, ok := src.(source.ArtistDetailer)
	if !ok {
		return source.ArtistInfo{}, fmt.Errorf("source %s does not support artist info", lib)
	}
	info, err := d.ArtistInfo(ctx, id)
	if err != nil {
		return info, err
	}
	if _, ok := src.(source.Ratings); !ok {
		info.Rating = 0
	}
	if info.Biography != "" || !s.cfg.Online() || info.Name == "" {
		return info, nil
	}
	octx, cancel := context.WithTimeout(ctx, onlineWait)
	defer cancel()
	e, err := s.online.lookup(octx, info.Name, info.MusicBrainzID, false)
	if err != nil {
		log.Infof("biography of %s: %v", info.Name, err)
	}
	info.Biography, info.BiographySource = e.Bio, e.BioSource
	if info.MusicBrainzID == "" {
		info.MusicBrainzID = e.MBID
	}
	return info, nil
}

// Image is the artist's image file and where it came from: the library's
// own (the server's coverId, else the indexed one, else what the source finds
// itself), then online. An empty path without an error is an artist who has
// none; an error says it isn't known yet.
func (s *Service) Image(ctx context.Context, lib, id, name, coverID string, size int) (path, from string, err error) {
	src, err := s.cfg.Get(lib)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	if s.open == lib+"\x00"+id {
		// The picture of the open page is waited for; those of tiles are not.
		ctx = source.WithPriority(ctx, source.PriorityForeground)
	}
	s.mu.Unlock()
	// failed is why the library couldn't say. The search by name may find
	// someone else, so it is only for a library that has none.
	var failed error
	if c, ok := src.(source.CoverArt); ok {
		if path, failed = s.libraryCover(ctx, c, lib, id, coverID, size); path != "" {
			return path, "library", nil
		}
	}
	if im, ok := src.(source.ArtistImager); ok {
		path, err := im.ArtistImage(ctx, id)
		if err == nil {
			return path, "library", nil
		}
		if !errors.Is(err, source.ErrNotFound) {
			failed = err
		}
	}
	if failed != nil {
		return "", "", fmt.Errorf("no image: %w", failed)
	}
	if name = source.Clean(name); name == "" || !s.cfg.Online() {
		return "", "", nil
	}
	octx, cancel := context.WithTimeout(ctx, onlineWait)
	defer cancel()
	e, err := s.online.lookup(octx, name, "", true)
	if err != nil {
		return "", "", fmt.Errorf("no image: %w", err)
	}
	if !s.online.has(e.Image) {
		return "", "", nil
	}
	path = filepath.Join(s.online.dir, e.Image)
	return path, e.ImageSource, nil
}

// libraryCover is the picture of coverID, else of the indexed cover id, "" when
// neither loads, with the error of one that may load later.
func (s *Service) libraryCover(ctx context.Context, c source.CoverArt, lib, id, coverID string, size int) (string, error) {
	var failed error
	load := func(cover string) string {
		if cover == "" {
			return ""
		}
		path, err := c.Cover(ctx, cover, size)
		if err == nil {
			return path
		}
		if !errors.Is(err, source.ErrNotFound) {
			failed = err
		}
		return ""
	}
	if path := load(coverID); path != "" {
		return path, nil
	}
	if s.cfg.Stored == nil {
		return "", failed
	}
	if stored := s.cfg.Stored(ctx, lib, id); stored != coverID {
		if path := load(stored); path != "" {
			return path, nil
		}
	}
	return "", failed
}
