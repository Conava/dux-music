// Package ytmusic is the YouTube Music library kind. The account's saved
// songs, likes, albums, artists and playlists sync into the catalog like a
// Subsonic server's, and any track plays through a loopback proxy over the
// stream resolver. It talks to the same private interface as the web app, so
// Google's terms don't allow it and an account may be restricted.
//
// Playlist edits and favorites (writer) and the live catalog (discovery) are
// separate parts of the package that Source embeds; this file is the source
// itself and the shared glue.
package ytmusic

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/stream"
)

const (
	// Kind is the registry key of this library kind.
	Kind = "ytmusic"

	// accountURL is where the browser signs in and what a library's url is.
	accountURL = "https://music.youtube.com"
	// loginURL is Google's sign-in, which goes on to YouTube's sign-in handler
	// and from there to accountURL.
	loginURL = "https://accounts.google.com/ServiceLogin?service=youtube&continue=https%3A%2F%2Fwww.youtube.com%2Fsignin%3Faction_handle_signin%3Dtrue%26app%3Ddesktop%26next%3Dhttps%253A%252F%252Fmusic.youtube.com%252F"

	serverType = "YouTube Music"

	// closeWait bounds how long Close waits for the reads running detached.
	closeWait = 3 * time.Second
)

var (
	videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	// browseIDPattern covers album, artist and playlist ids.
	browseIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{2,128}$`)
)

func checkVideoID(id string) bool  { return videoIDPattern.MatchString(id) }
func checkBrowseID(id string) bool { return browseIDPattern.MatchString(id) }

// clientRate is innertube.Options.Rate of the sources built; only tests set it.
var clientRate float64

// streamer hands out loopback URLs for a video; the stream proxy is one.
type streamer interface {
	URL(ctx context.Context, videoID string, prefer stream.Prefer) (string, error)
	SetDue(videoIDs []string)
	Failure(videoID string) error
	Close() error
}

// formatResolver says which audio file a video resolves to.
type formatResolver interface {
	Resolve(ctx context.Context, videoID string, prefer stream.Prefer) (stream.Format, error)
	Loudness(videoID string) (float64, bool)
	StreamsWait() time.Duration
}

// Source is one signed-in YouTube Music account. A library used without an
// account is an anonymous, which has only the parts that need none.
type Source struct {
	*writer
	*discovery

	lib      source.Library
	client   *innertube.Client
	coverDir string
	// base is the host of a test or harness server standing in for YouTube.
	base    *url.URL
	covers  *http.Client
	streams streamer
	formats formatResolver
	tracks  *trackCache
	refused atomic.Bool
	own     ownAccount
	link    *link.Link
	// releases is Env.Releases; refreshing is set while old checks are read
	// again.
	releases   source.ReleaseStore
	refreshing atomic.Bool
	// unread is when a page failed behind the shelf, the refreshing run's own.
	unread map[string]time.Time

	mu      sync.Mutex
	account string
	snap    *snapshot
	snapGen int
	flight  *snapshotFlight
	albums  map[string]albumEntry
	// playlistReads are the playlists being read page by page, by id;
	// restSlots holds the ones whose later pages are being read.
	playlistReads map[string]*playlistFlight
	restSlots     chan struct{}

	closing sync.Once
	picMu   sync.Mutex
	// picReads are the artist pictures being looked for, by artist id.
	picReads map[string]*pictureRead

	// inOwnPlaylist are the tracks of the account's playlists read since start.
	inOwnPlaylist sync.Map
}

var (
	_ source.Source         = (*Source)(nil)
	_ source.Pinger         = (*Source)(nil)
	_ source.SignInReporter = (*Source)(nil)
	_ source.SessionSignIn  = (*Source)(nil)
	_ source.Browser        = (*Source)(nil)
	_ source.TrackPager     = (*Source)(nil)
	_ source.CatalogSync    = (*Source)(nil)
	_ source.KnownDislikes  = (*Source)(nil)
	_ source.CutLists       = (*Source)(nil)
	_ source.Playlists      = (*Source)(nil)
	_ source.CoverArt       = (*Source)(nil)
	_ source.PublicCover    = (*Source)(nil)
	_ source.Detailer       = (*Source)(nil)
	_ source.ServerLyrics   = (*Source)(nil)
	_ source.PlayableStream = (*Source)(nil)
	_ source.Loudness       = (*Source)(nil)
	_ source.FormatStream   = (*Source)(nil)
	_ source.DueStreams     = (*Source)(nil)
	_ source.StreamGate     = (*Source)(nil)

	_ source.OnlineCatalog     = (*Source)(nil)
	_ source.Recommendations   = (*Source)(nil)
	_ source.Explorer          = (*Source)(nil)
	_ source.Radio             = (*Source)(nil)
	_ source.SimilarTracks     = (*Source)(nil)
	_ source.PlaylistEditor    = (*Source)(nil)
	_ source.PlaylistPager     = (*Source)(nil)
	_ source.PlaylistDeleter   = (*Source)(nil)
	_ source.PlaylistReorderer = (*Source)(nil)
	_ source.Favorites         = (*Source)(nil)
	_ source.Dislikes          = (*Source)(nil)
	_ source.Links             = (*Source)(nil)
	_ source.ShareLinks        = (*Source)(nil)
	_ source.SearchSuggester   = (*Source)(nil)
	_ source.TrackBatch        = (*Source)(nil)
	_ source.CapabilityFilter  = (*Source)(nil)
	_ source.AIFilter          = (*Source)(nil)
	_ source.SongRadio         = (*Source)(nil)
)

// Factory builds a library. It needs neither config nor secrets, so the
// manager can build one to read the sign-in spec; without a session every
// call that needs the account fails with source.ErrSignInNeeded.
func Factory(lib source.Library, env source.Env) (source.Source, error) {
	s, err := build(lib, env, innertube.BaseFromEnv())
	if err != nil {
		return nil, err
	}
	if isAnonymous(lib) {
		return newAnonymous(s), nil
	}
	return s, nil
}

func build(lib source.Library, env source.Env, base string) (*Source, error) {
	// Without an account the stored session, if any, stays unread and unused.
	anonymous := isAnonymous(lib)
	var cookies string
	if env.Secrets != nil && !anonymous {
		v, err := env.Secrets.Get(lib.ID, source.SecretCookies)
		if err != nil && !errors.Is(err, source.ErrNoSecret) {
			return nil, fmt.Errorf("sign-in for %s: %w", lib.Name, err)
		}
		cookies = v
	}
	conn := connTo(base)
	opts := innertube.Options{Cookies: cookies, Lang: source.SystemLanguage(), Identity: identityOf(lib.Config), Base: base, Transport: conn.Link, Rate: clientRate}
	if env.Secrets != nil && !anonymous {
		// The client never overlaps these calls, so kept needs no lock.
		kept := cookies
		opts.OnCookies = func(header string) {
			// A sign-in or removal since this source was built wins.
			stored, err := env.Secrets.Get(lib.ID, source.SecretCookies)
			switch {
			case errors.Is(err, source.ErrNoSecret), err == nil && stored != kept:
				return
			case err == nil:
				err = env.Secrets.Set(lib.ID, source.SecretCookies, header)
			}
			if err != nil {
				log.Warnf("library %s: keep the refreshed session: %v", lib.Name, err)
				return
			}
			kept = header
		}
	}
	client, err := innertube.New(opts)
	var unreadable bool
	if err != nil {
		// A damaged stored session behaves like none: the user signs in again.
		log.Warnf("library %s: the stored session is unusable: %v", lib.Name, err)
		opts.Cookies = ""
		unreadable = true
		client, err = innertube.New(opts)
		if err != nil {
			return nil, err
		}
	}
	s := &Source{
		lib:      lib,
		client:   client,
		link:     conn.Link,
		coverDir: filepath.Join(env.CacheDir, "covers", lib.ID),
		tracks:   newTrackCache(trackCacheSize),
		albums:   map[string]albumEntry{},
		releases: env.Releases,
	}
	if base != "" {
		if s.base, err = url.Parse(base); err != nil || s.base.Host == "" {
			return nil, errors.New("the YouTube Music base address isn't a URL")
		}
	}
	s.covers = &http.Client{Transport: conn.Link, Timeout: source.CallTimeout, CheckRedirect: s.coverRedirect}
	// A harness base replaces YouTube, so a real yt-dlp must stay out of it.
	var ytdlp string
	if base == "" {
		ytdlp, _ = exec.LookPath("yt-dlp")
	}
	resolver := stream.New(stream.Options{Base: base, Conn: conn, YtDlp: ytdlp})
	s.streams, s.formats = stream.NewProxy(resolver), resolver
	s.writer = newWriter(client)
	s.writer.library = lib.ID
	s.discovery = newDiscovery(client, s.remember)
	s.discovery.library = lib.ID
	if dir := cmp.Or(env.StateDir, env.CacheDir); dir != "" {
		s.kinds.keepIn(source.ShelfKindsFile(dir, lib.ID), accountMark(lib.Config), client.Lang())
	}
	s.pictures = env.Pictures
	s.picturable = func(u string) bool {
		_, err := s.coverURL(u, 0)
		return err == nil
	}
	s.onLike = func() {
		s.dropSnapshot()
		s.dropPages()
	}
	s.onEdit = s.dropPages
	s.hide = &hider{sharedFilter: filterFor(env, base), saved: func(id string) bool {
		_, own := s.inOwnPlaylist.Load(id)
		return own || env.Saved != nil && env.Saved(lib.ID, id)
	}}
	if unreadable {
		s.refused.Store(true)
	}
	return s, nil
}

// conns are the connections in use, by base address: one to YouTube, and one
// to each stand-in server of a test.
var conns sync.Map

// connTo is the connection to the service at base. Every Source shares it, as
// saving a library builds a new one on the same network.
func connTo(base string) *stream.Conn {
	if c, ok := conns.Load(base); ok {
		return c.(*stream.Conn)
	}
	c, _ := conns.LoadOrStore(base, stream.NewConn(link.New()))
	return c.(*stream.Conn)
}

// CloseIdleConnections drops the pooled connections to the service and ends the
// dials nothing waits for. The daemon calls it as it ends.
func CloseIdleConnections() {
	conns.Range(func(_, c any) bool {
		c.(*stream.Conn).Link.CloseIdleConnections()
		return true
	})
}

func (s *Source) Library() source.Library { return s.lib }

// StreamsWait implements source.StreamGate.
func (s *Source) StreamsWait() time.Duration { return s.formats.StreamsWait() }

// StreamsDue implements source.DueStreams.
func (s *Source) StreamsDue(ids []string) { s.streams.SetDue(ids) }

// StreamFailure implements source.FailedStreams.
func (s *Source) StreamFailure(id string) error { return s.streams.Failure(id) }

// Close ends the reads running detached, stops the stream proxy and the
// lookups in progress, a yt-dlp run included, flushes a held-back rotation and
// gives up the AI filter.
func (s *Source) Close() (err error) {
	s.closing.Do(func() {
		if !s.work.Close(closeWait) {
			log.Warnf("library %s: a YouTube Music read didn't end in time", s.lib.Name)
		}
		s.kinds.flush()
		err = s.streams.Close()
		s.client.Flush()
		s.hide.release()
	})
	return err
}

// FilterCapabilities adds subscribe: the account can follow artists. Plays
// can only be reported with a session.
func (s *Source) FilterCapabilities(caps []string) []string {
	if !s.client.SignedIn() {
		caps = slices.DeleteFunc(caps, func(c string) bool { return c == source.CapReportPlays })
	}
	return append(caps, source.CapSubscribe)
}

// Session is how the user signs in: the browser's YouTube cookies.
func (s *Source) Session() source.SessionSpec {
	return source.SessionSpec{
		SignInURL: accountURL,
		LoginURL:  loginURL,
		Domains:   []string{"youtube.com"},
		Required:  []string{"SAPISID"},
		Login: []string{"SID", "HSID", "SSID", "APISID", "SAPISID", "LSID", "__Secure-1PSID", "__Secure-3PSID",
			"__Secure-1PAPISID", "__Secure-3PAPISID"},
		DefaultName:   serverType,
		ShortName:     "YT Music",
		SingleLibrary: true,
		Anonymous:     true,
		AccountKeys:   []string{configAccountIndex, configAccountPage, configAccountKey},
	}
}

// SignInRefused implements source.SignInReporter.
func (s *Source) SignInRefused() bool { return s.refused.Load() }

// fail turns a dead session into the manager's sign-in error and remembers
// that the account was refused.
func (s *Source) fail(err error) error {
	if errors.Is(err, innertube.ErrSignedOut) {
		s.refused.Store(true)
		return source.ErrSignInNeeded
	}
	return err
}

// notFoundErr words an id the service doesn't know.
func notFoundErr(err error, what string) error {
	var he innertube.HTTPError
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusBadRequest) {
		return fmt.Errorf("%s: %w", what, source.ErrNotFound)
	}
	return err
}

// Ping checks the session by asking for the account.
func (s *Source) Ping(ctx context.Context) (source.ServerInfo, error) {
	a, err := s.client.Account(ctx)
	if err != nil {
		return source.ServerInfo{}, s.fail(err)
	}
	s.refused.Store(false)
	s.mu.Lock()
	s.account = a.Name
	s.mu.Unlock()
	return source.ServerInfo{Type: serverType, Account: a.Name, AccountID: a.Handle}, nil
}

// accountName is the signed-in account's name, asked once.
func (s *Source) accountName(ctx context.Context) (string, error) {
	s.mu.Lock()
	name := s.account
	s.mu.Unlock()
	if name != "" {
		return name, nil
	}
	info, err := s.Ping(ctx)
	return info.Account, err
}

func (s *Source) StreamURL(ctx context.Context, id string) (string, error) {
	return s.streamURL(ctx, id, stream.PreferOpus)
}

func (s *Source) streamURL(ctx context.Context, id string, prefer stream.Prefer) (string, error) {
	if !checkVideoID(id) {
		return "", fmt.Errorf("track %q: %w", id, source.ErrNotFound)
	}
	if source.IsForReceiver(ctx) {
		prefer = stream.PreferAAC // speakers and TVs rarely play Opus
	}
	return s.streams.URL(ctx, id, prefer)
}

// containerOf is the container a loopback URL serves (webm or m4a).
func containerOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(path.Ext(u.Path), ".")
}

// StreamURLFor picks Opus in WebM when the player takes webm, else AAC in M4A.
func (s *Source) StreamURLFor(ctx context.Context, id string, containers []string) (string, error) {
	playable := func(c string) bool {
		return slices.ContainsFunc(containers, func(x string) bool { return strings.EqualFold(strings.TrimPrefix(x, "."), c) })
	}
	var prefer stream.Prefer
	switch {
	case playable("webm"):
		prefer = stream.PreferOpus
	case playable("m4a"):
		prefer = stream.PreferAAC
	default:
		return "", fmt.Errorf("the player can't play YouTube Music's formats (webm, m4a); it plays %s", strings.Join(containers, ", "))
	}
	u, err := s.streamURL(ctx, id, prefer)
	if err != nil {
		return "", err
	}
	// The proxy falls back to the other codec when the video has no
	// preferred one; that may be a file the player can't open.
	if c := containerOf(u); !playable(c) {
		return "", fmt.Errorf("the player can't play this track's format (%s)", c)
	}
	return u, nil
}

// youtubeTargetLUFS is the level YouTube's loudness values are relative to.
const youtubeTargetLUFS = -14.0

// LoudnessGain is the gain from YouTube's own loudness of a resolved video,
// so the player has it when it opens the stream. A gain measured from the
// stream would arrive only after the track had started at its own level.
func (s *Source) LoudnessGain(_ context.Context, id string) (float64, bool) {
	db, ok := s.formats.Loudness(id)
	if !ok {
		return 0, false
	}
	return loudness.Gain(youtubeTargetLUFS + db), true
}

// Silence is unknown: nothing measures a stream before it plays.
func (s *Source) Silence(context.Context, string) loudness.Silence { return loudness.Silence{} }

// FormatStreamURL is the stream of a video in the codec a save rule asked
// for; container tells what the URL serves, which differs from the format
// when the video has no such codec.
func (s *Source) FormatStreamURL(ctx context.Context, id, format string) (string, string, error) {
	var prefer stream.Prefer
	switch format {
	case source.FormatOpus:
		prefer = stream.PreferOpus
	case source.FormatAAC:
		prefer = stream.PreferAAC
	default:
		return "", "", fmt.Errorf("YouTube Music has no %q format", format)
	}
	u, err := s.streamURL(ctx, id, prefer)
	if err != nil {
		return "", "", err
	}
	return u, containerOf(u), nil
}

// Details describes a track's stream. It names no path: nothing is stored.
func (s *Source) Details(ctx context.Context, kind, id string) (source.Details, error) {
	d := source.Details{Server: accountURL}
	if kind != source.ItemTrack {
		return d, nil
	}
	if !checkVideoID(id) {
		return d, fmt.Errorf("track %q: %w", id, source.ErrNotFound)
	}
	f, err := s.formats.Resolve(ctx, id, stream.PreferOpus)
	if err != nil {
		return d, err
	}
	d.Format = strings.ToUpper(f.Container)
	d.Codec = f.Codec
	d.Bitrate = f.Bitrate / 1000
	d.SampleRate = f.SampleRate
	d.Size = f.Length
	return d, nil
}
