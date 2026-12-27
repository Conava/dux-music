// Package settings holds the playback settings in settings.json, apart from
// the UI's ui-settings.json, because the daemon applies them with no window
// open. Unknown keys are kept on write.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/atomicfile"
	"github.com/Conava/dux-music/core/internal/netproxy"
	"github.com/Conava/dux-music/core/internal/player"
)

const FileName = "settings.json"

type Settings struct {
	AllowVolumeBoost   bool   `json:"allowVolumeBoost"`
	GaplessMode        string `json:"gaplessMode"`
	ReplayGainMode     string `json:"replayGainMode"`
	KeepPlayingOnClose bool   `json:"keepPlayingOnClose"`
	// Speed is the playback rate, pitch kept.
	Speed        float64   `json:"speed"`
	Equalizer    Equalizer `json:"equalizer"`
	Crossfade    Crossfade `json:"crossfade"`
	AutoContinue string    `json:"autoContinue"`
	// AutoContinueLast is what autoContinue was before it was turned off.
	AutoContinueLast string `json:"autoContinueLast"`
	// PreferredLibrary is the library a song in several libraries plays from;
	// empty picks the best quality.
	PreferredLibrary string `json:"preferredLibrary"`
	// MpvIdleExit is how many minutes mpv stays with nothing playing; 0
	// keeps it running.
	MpvIdleExit int `json:"mpvIdleExit"`
	// ArtistInfoOnline looks up artist images and biographies online.
	ArtistInfoOnline bool `json:"artistInfoOnline"`
	// CheckNewReleases looks at followed artists' pages about once a day.
	CheckNewReleases bool `json:"checkNewReleases"`
	ShowTrayIcon     bool `json:"showTrayIcon"`
	// VolumeTarget is what the volume controls drive: the player ("app") or
	// the default output ("system").
	VolumeTarget string `json:"volumeTarget"`
	// SkipSilence skips a track's leading and trailing silence; measuring it
	// needs ffmpeg.
	SkipSilence bool `json:"skipSilence"`
	// SkipNonMusic skips the parts of a music video without music, as
	// SponsorBlock marks them.
	SkipNonMusic bool `json:"skipNonMusic"`
	// Lyrics turns lookups on; off, no lyrics provider is contacted.
	Lyrics bool `json:"lyrics"`
	// LyricsAudioTiming fits word timing to the audio of tracks on this device.
	LyricsAudioTiming bool `json:"lyricsAudioTiming"`
	// DiscordPresence shows the playing track in Discord.
	DiscordPresence bool `json:"discordPresence"`
	// DiscordDetails, DiscordState and DiscordLargeText are templates for the card's three lines.
	DiscordDetails   string `json:"discordDetails"`
	DiscordState     string `json:"discordState"`
	DiscordLargeText string `json:"discordLargeText"`
	// DiscordStatus is what the profile shows after the activity icon: "name" (the app's), "details" or "state".
	DiscordStatus string `json:"discordStatus"`
	// DiscordCover looks the album cover up online for the card instead of the logo.
	DiscordCover bool `json:"discordCover"`
	// DiscordCoverServer takes the cover from the track's library at an address that needs no sign-in, instead of
	// looking it up online; tracks whose library has none show the logo.
	DiscordCoverServer bool `json:"discordCoverServer"`
	// PrefetchOnMetered keeps downloading upcoming server tracks ahead on a
	// metered connection.
	PrefetchOnMetered bool `json:"prefetchOnMetered"`
	// RecordHistory off, no listen, reaction or suggestion count is stored.
	// Scrobbling and the counts servers keep are separate.
	RecordHistory bool `json:"recordHistory"`
	// RecordSuggestions stores what became of suggestions; it needs RecordHistory.
	RecordSuggestions bool `json:"recordSuggestions"`
	// SimilarArtistsOnline asks ListenBrainz for similar artists.
	SimilarArtistsOnline bool `json:"similarArtistsOnline"`
	// OnlineSearch off, search asks only the own libraries.
	OnlineSearch bool `json:"onlineSearch"`
	// DiscoverAllSources lets suggestions look up the tracks and artists of
	// every library online, also those of local files and servers.
	DiscoverAllSources bool `json:"discoverAllSources"`
	// ReportPlays reports what was heard to YouTube.
	ReportPlays bool `json:"reportPlays"`
	// ServicesSeen says the notice about online services was confirmed. Only
	// Confirm sets it.
	ServicesSeen bool `json:"servicesSeen"`
	// KeepAwake holds off suspend while something plays.
	KeepAwake bool `json:"keepAwake"`
	// FadeOnPause fades out before a pause and in after resuming.
	FadeOnPause bool `json:"fadeOnPause"`
	// ProxyURL is the proxy for requests to the internet, without a password;
	// empty keeps the environment variables'.
	ProxyURL string `json:"proxyUrl"`
	// ProxyBypassLocal reaches the home network without the proxy.
	ProxyBypassLocal bool `json:"proxyBypassLocal"`
	// StartAtLogin starts the daemon, without a window, when the user logs in.
	StartAtLogin bool `json:"startAtLogin"`
	// BackupFolder takes the automatic backups, BackupInterval (off, daily or
	// weekly) says how often.
	BackupFolder   string `json:"backupFolder"`
	BackupInterval string `json:"backupInterval"`
}

// Recording says whether listening and what became of suggestions are stored.
func (s Settings) Recording() (listening, suggestions bool) {
	return s.RecordHistory, s.RecordHistory && s.RecordSuggestions
}

// SimilarArtistsAllowed says whether similar artists may be asked for online.
func (s Settings) SimilarArtistsAllowed() bool { return s.SimilarArtistsOnline && s.ServicesSeen }

// DiscoverAllSourcesAllowed says whether suggestions may look every library's music up online.
func (s Settings) DiscoverAllSourcesAllowed() bool { return s.DiscoverAllSources && s.ServicesSeen }

// CheckNewReleasesAllowed says whether followed artists may be checked for new releases.
func (s Settings) CheckNewReleasesAllowed() bool { return s.CheckNewReleases && s.ServicesSeen }

// ReportPlaysAllowed says whether plays may be reported to the service.
func (s Settings) ReportPlaysAllowed() bool { return s.ReportPlays && s.ServicesSeen }

// DiscordAllowed says whether the playing track may be shown in Discord.
func (s Settings) DiscordAllowed() bool { return s.DiscordPresence && s.ServicesSeen }

const seenKey = "servicesSeen"

// retired lists keys older versions wrote that no setting reads any more.
// They load without a warning, change nothing and leave the file at the next write.
var retired = []string{"skipRules", "previousThreshold", "playNextOrder", "continueTracks", "skipSilenceStart",
	"skipSilenceEnd", "prefetchTracks", "lyricsForDownloads", "similarTracks", "shuffleMode", "historyMonths"}

// retiredNested lists retired keys inside an object setting.
var retiredNested = map[string][]string{"crossfade": {"albumGapless"}}

// objectKeys are the fields an object setting takes. Set refuses others; a
// file may hold more from a newer version, which load as if absent.
var objectKeys = map[string][]string{
	"crossfade": {"enabled", "seconds"},
	"equalizer": {"enabled", "perOutput", "output", "preset", "bands", "correction", "save", "rename", "delete"},
}

// defaultMpvIdleExit frees mpv's memory between listening sessions.
const defaultMpvIdleExit = 5

// Crossfade blends each track into the next over Seconds. Consecutive tracks
// of one album play gapless instead.
type Crossfade struct {
	Enabled bool    `json:"enabled"`
	Seconds float64 `json:"seconds"`
}

const minCrossfade, maxCrossfade = 1, 12

var offWhenDamaged = []string{"recordHistory", "recordSuggestions", "similarArtistsOnline", "onlineSearch", "discoverAllSources", "reportPlays",
	"discordPresence", "discordCover"}

// newInstallOnly are on by default, but a file that doesn't name them keeps them off.
var newInstallOnly = []string{"discoverAllSources", "discordPresence", "discordCover"}

func Defaults() Settings {
	return Settings{
		ProxyBypassLocal:   true,
		BackupInterval:     "off",
		GaplessMode:        "weak",
		ReplayGainMode:     "track",
		KeepPlayingOnClose: true,
		Speed:              1,
		Equalizer:          Equalizer{Sound: Sound{Preset: "flat"}, Outputs: map[string]Sound{}, Presets: map[string][10]float64{}},
		Crossfade:          Crossfade{Seconds: 5},
		AutoContinue:       player.ContinueSimilar,
		AutoContinueLast:   player.ContinueSimilar,
		MpvIdleExit:        defaultMpvIdleExit,
		ArtistInfoOnline:   true,
		CheckNewReleases:   true,
		ShowTrayIcon:       true,
		VolumeTarget:       player.VolumeApp,
		Lyrics:             true,
		LyricsAudioTiming:  true,

		RecordHistory:        true,
		RecordSuggestions:    true,
		SimilarArtistsOnline: true,
		OnlineSearch:         true,
		DiscoverAllSources:   true,
		DiscordDetails:       "%title%",
		DiscordState:         "[by %artist%]",
		DiscordLargeText:     "%album%",
		DiscordStatus:        "name",
		DiscordPresence:      true,
		DiscordCover:         true,
	}
}

// PlayerOptions maps the settings onto what the player hands to mpv.
func (s Settings) PlayerOptions() player.Options {
	o := player.Options{VolumeMax: 100, Gapless: s.GaplessMode, ReplayGain: s.ReplayGainMode}
	if s.AllowVolumeBoost {
		o.VolumeMax = 130
	}
	if s.ReplayGainMode == "off" {
		o.ReplayGain = "no"
	}
	o.Speed, o.AutoContinue = s.Speed, s.AutoContinue
	if s.Crossfade.Enabled {
		o.Crossfade = s.Crossfade.Seconds
	}
	o.IdleExit = time.Duration(s.MpvIdleExit) * time.Minute
	o.VolumeTarget = s.VolumeTarget
	o.SkipSilence = s.SkipSilence
	o.SkipOfftopic = s.SkipNonMusic
	o.FadePause = s.FadeOnPause
	return o
}

// Store is the settings file plus its current, validated values.
type Store struct {
	path string
	mu   sync.Mutex
	cur  Settings
	raw  map[string]json.RawMessage
	// output says which device key plays, for an equalizer change that
	// names none.
	output func() string
}

// Open reads the file. A missing file means defaults; a broken one is an
// error, so a typo doesn't silently reset everything.
func Open(configDir string) (*Store, error) {
	s := &Store{path: filepath.Join(configDir, FileName), cur: Defaults(), raw: map[string]json.RawMessage{}}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.raw); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	for _, k := range newInstallOnly {
		if _, ok := s.raw[k]; !ok {
			s.cur, _ = apply(s.cur, k, false)
		}
	}
	for k, v := range s.raw {
		if slices.Contains(retired, k) {
			continue
		}
		if k == "equalizer" {
			s.cur.Equalizer = loadEqualizer(v, log.Warnf)
			continue
		}
		var val any
		if err := json.Unmarshal(v, &val); err != nil {
			log.Warnf("settings: ignoring %s: %v", k, err)
			continue
		}
		if m, ok := val.(map[string]any); ok && objectKeys[k] != nil {
			maps.DeleteFunc(m, func(f string, _ any) bool { return !slices.Contains(objectKeys[k], f) })
		}
		next, err := apply(s.cur, k, val)
		if err != nil {
			// Unknown keys are kept for newer versions; bad values fall back.
			log.Warnf("settings: ignoring %s: %v", k, err)
			// What records or sends stays off when its value can't be read.
			if slices.Contains(offWhenDamaged, k) {
				s.cur, _ = apply(s.cur, k, false)
			}
			continue
		}
		s.cur = next
	}
	s.cur.SkipSilence = s.skipSilence()
	return s, nil
}

// skipSilence is the saved skipSilence, or on when either of the two switches
// it replaced, skipSilenceStart and skipSilenceEnd, was on.
func (s *Store) skipSilence() bool {
	if _, ok := s.raw["skipSilence"]; ok {
		return s.cur.SkipSilence
	}
	for _, k := range []string{"skipSilenceStart", "skipSilenceEnd"} {
		var on bool
		if json.Unmarshal(s.raw[k], &on) == nil && on {
			return true
		}
	}
	return false
}

func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Set validates and applies changes, then writes the file. Nothing is
// applied if any value is invalid.
func (s *Store) Set(changes map[string]any) (Settings, error) {
	current := s.currentOutput(changes)
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	for k, v := range changes {
		if k == seenKey {
			return s.cur, fmt.Errorf("unknown setting %q", k)
		}
		var err error
		if k == "equalizer" {
			next.Equalizer, err = toEqualizer(next.Equalizer, v, current)
		} else {
			next, err = apply(next, k, v)
		}
		if err != nil {
			return s.cur, err
		}
	}
	if next.AutoContinue == player.ContinueOff && s.cur.AutoContinue != player.ContinueOff {
		next.AutoContinueLast = s.cur.AutoContinue
	}
	return s.write(next)
}

// SetOutput tells the store how to ask which output plays.
func (s *Store) SetOutput(current func() string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.output = current
}

// currentOutput asks outside the lock: the answer can take a moment.
func (s *Store) currentOutput(changes map[string]any) string {
	s.mu.Lock()
	ask := s.output
	s.mu.Unlock()
	if _, ok := changes["equalizer"]; !ok || ask == nil {
		return ""
	}
	return ask()
}

// Confirm records that the notice about online services was seen.
func (s *Store) Confirm() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cur
	next.ServicesSeen = true
	return s.write(next)
}

// write saves next and makes it current; mu is held.
func (s *Store) write(next Settings) (Settings, error) {
	raw := make(map[string]json.RawMessage, len(s.raw))
	for k, v := range s.raw {
		if !slices.Contains(retired, k) {
			raw[k] = dropKeys(v, retiredNested[k])
		}
	}
	known, err := json.Marshal(next)
	if err != nil {
		return s.cur, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(known, &fields); err != nil {
		return s.cur, err
	}
	for k, v := range fields {
		if k == "equalizer" {
			raw[k] = mergeEqualizer(raw[k], v)
			continue
		}
		raw[k] = mergeObject(raw[k], v)
	}
	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return s.cur, err
	}
	if err := atomicfile.WriteFile(s.path, append(data, '\n'), 0o600); err != nil {
		return s.cur, err
	}
	s.cur, s.raw = next, raw
	return next, nil
}

// dropKeys removes keys from a JSON object; anything else stays as it is.
func dropKeys(v json.RawMessage, keys []string) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(keys) == 0 || json.Unmarshal(v, &fields) != nil || fields == nil {
		return v
	}
	for _, k := range keys {
		delete(fields, k)
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return v
	}
	return out
}

// mergeObject lays the known fields over the object already in the file, so
// keys a newer version wrote inside it survive. Anything else is replaced.
func mergeObject(old, next json.RawMessage) json.RawMessage {
	var oldFields, nextFields map[string]json.RawMessage
	if json.Unmarshal(old, &oldFields) != nil || json.Unmarshal(next, &nextFields) != nil || oldFields == nil || nextFields == nil {
		return next
	}
	for k, v := range nextFields {
		oldFields[k] = mergeObject(oldFields[k], v)
	}
	merged, err := json.Marshal(oldFields)
	if err != nil {
		return next
	}
	return merged
}

// Bool reads a switch value as Set does.
func Bool(key string, v any) (bool, error) { return toBool(key, v) }

// The CLI sends strings, the UI JSON types; both are accepted.
func toBool(key string, v any) (bool, error) {
	switch b := v.(type) {
	case bool:
		return b, nil
	case string:
		if parsed, err := strconv.ParseBool(b); err == nil {
			return parsed, nil
		}
	}
	return false, fmt.Errorf("%s must be true or false", key)
}

// toFloat rejects NaN and infinities, which pass every range check and
// can't be written as JSON.
func toFloat(key string, v any) (float64, error) {
	f, ok := v.(float64)
	if s, isText := v.(string); isText {
		parsed, err := strconv.ParseFloat(s, 64)
		f, ok = parsed, err == nil
	}
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s must be a number", key)
	}
	return f, nil
}

func oneOf(key string, v any, allowed ...string) (string, error) {
	if s, ok := v.(string); ok {
		for _, a := range allowed {
			if s == a {
				return s, nil
			}
		}
	}
	return "", fmt.Errorf("%s must be one of %v", key, allowed)
}

func apply(s Settings, key string, v any) (Settings, error) {
	var err error
	switch key {
	case "allowVolumeBoost":
		s.AllowVolumeBoost, err = toBool(key, v)
	case "gaplessMode":
		s.GaplessMode, err = oneOf(key, v, "weak", "yes", "no")
	case "replayGainMode":
		s.ReplayGainMode, err = oneOf(key, v, "track", "album", "off")
	case "keepPlayingOnClose":
		s.KeepPlayingOnClose, err = toBool(key, v)
	case "speed":
		var f float64
		if f, err = toFloat(key, v); err == nil && (f < 0.5 || f > 2) {
			err = fmt.Errorf("%s must be between 0.5 and 2", key)
		}
		s.Speed = f
	case "autoContinue":
		s.AutoContinue, err = oneOf(key, v, player.ContinueOff, player.ContinueRandom, player.ContinueSimilar)
	case "autoContinueLast":
		s.AutoContinueLast, err = oneOf(key, v, player.ContinueRandom, player.ContinueSimilar)
	case "mpvIdleExit":
		var f float64
		if f, err = toFloat(key, v); err == nil && (f != float64(int(f)) || f < 0 || f > 1440) {
			err = fmt.Errorf("%s must be a whole number of minutes from 0 to 1440", key)
		}
		s.MpvIdleExit = int(f)
	case "artistInfoOnline":
		s.ArtistInfoOnline, err = toBool(key, v)
	case "checkNewReleases":
		s.CheckNewReleases, err = toBool(key, v)
	case "showTrayIcon":
		s.ShowTrayIcon, err = toBool(key, v)
	case "skipSilence":
		s.SkipSilence, err = toBool(key, v)
	case "skipNonMusic":
		s.SkipNonMusic, err = toBool(key, v)
	case "startAtLogin":
		s.StartAtLogin, err = toBool(key, v)
	case "preferredLibrary":
		id, ok := v.(string)
		if !ok || len(id) > 128 || strings.ContainsFunc(id, unicode.IsControl) {
			return s, errors.New("preferredLibrary must be a source id or empty")
		}
		s.PreferredLibrary = id
	case "backupFolder":
		s.BackupFolder, err = toFolder(key, v)
	case "backupInterval":
		s.BackupInterval, err = oneOf(key, v, "off", "daily", "weekly")
	case "proxyUrl":
		raw, ok := v.(string)
		if !ok {
			return s, errors.New("proxyUrl must be text")
		}
		s.ProxyURL, err = netproxy.Check(raw)
	case "proxyBypassLocal":
		s.ProxyBypassLocal, err = toBool(key, v)
	case "fadeOnPause":
		s.FadeOnPause, err = toBool(key, v)
	case "keepAwake":
		s.KeepAwake, err = toBool(key, v)
	case "prefetchOnMetered":
		s.PrefetchOnMetered, err = toBool(key, v)
	case "lyrics":
		s.Lyrics, err = toBool(key, v)
	case "lyricsAudioTiming":
		s.LyricsAudioTiming, err = toBool(key, v)
	case "discordPresence":
		s.DiscordPresence, err = toBool(key, v)
	case "discordDetails":
		s.DiscordDetails, err = toTemplate(key, v)
	case "discordState":
		s.DiscordState, err = toTemplate(key, v)
	case "discordLargeText":
		s.DiscordLargeText, err = toTemplate(key, v)
	case "discordStatus":
		s.DiscordStatus, err = oneOf(key, v, "name", "details", "state")
	case "discordCover":
		s.DiscordCover, err = toBool(key, v)
	case "discordCoverServer":
		s.DiscordCoverServer, err = toBool(key, v)
	case "volumeTarget":
		s.VolumeTarget, err = oneOf(key, v, player.VolumeApp, player.VolumeSystem)
	case "crossfade":
		s.Crossfade, err = toCrossfade(s.Crossfade, v)
	case "recordHistory":
		s.RecordHistory, err = toBool(key, v)
	case "recordSuggestions":
		s.RecordSuggestions, err = toBool(key, v)
	case "similarArtistsOnline":
		s.SimilarArtistsOnline, err = toBool(key, v)
	case "onlineSearch":
		s.OnlineSearch, err = toBool(key, v)
	case "discoverAllSources":
		s.DiscoverAllSources, err = toBool(key, v)
	case "reportPlays":
		s.ReportPlays, err = toBool(key, v)
	case seenKey:
		s.ServicesSeen, err = toBool(key, v)
	default: // retired keys land here too
		err = fmt.Errorf("unknown setting %q", key)
	}
	return s, err
}

// object takes an object, or its JSON text from the CLI.
func object(key string, v any) (map[string]any, error) {
	if text, ok := v.(string); ok {
		var m map[string]any
		if json.Unmarshal([]byte(text), &m) == nil {
			return m, nil
		}
	}
	if m, ok := v.(map[string]any); ok {
		return m, nil
	}
	return nil, fmt.Errorf("%s must be an object", key)
}

const maxPath = 4096

// toFolder reads an absolute path; empty is allowed.
func toFolder(key string, v any) (string, error) {
	s, ok := v.(string)
	if !ok || s != "" && (!filepath.IsAbs(s) || len(s) > maxPath || strings.ContainsFunc(s, unicode.IsControl)) {
		return "", fmt.Errorf("%s must be an absolute path", key)
	}
	return s, nil
}

const maxTemplate = 256

// toTemplate reads a text template; empty is allowed.
func toTemplate(key string, v any) (string, error) {
	s, ok := v.(string)
	if !ok || utf8.RuneCountInString(s) > maxTemplate || strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("%s must be text of at most %d characters", key, maxTemplate)
	}
	return s, nil
}

// toCrossfade merges a partial {enabled, seconds} object; other keys, the
// retired albumGapless among them, are refused.
func toCrossfade(cur Crossfade, v any) (Crossfade, error) {
	m, err := object("crossfade", v)
	if err != nil {
		return cur, err
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(objectKeys["crossfade"], k) {
			return cur, fmt.Errorf("unknown setting %q", "crossfade."+k)
		}
	}
	next := cur
	if e, ok := m["enabled"]; ok {
		if next.Enabled, err = toBool("crossfade.enabled", e); err != nil {
			return cur, err
		}
	}
	if e, ok := m["seconds"]; ok {
		f, err := toFloat("crossfade.seconds", e)
		if err != nil || f < minCrossfade || f > maxCrossfade {
			return cur, fmt.Errorf("crossfade.seconds must be between %d and %d", minCrossfade, maxCrossfade)
		}
		next.Seconds = f
	}
	return next, nil
}
