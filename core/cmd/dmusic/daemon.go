package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/backup"
	"github.com/duxlabs-dev/dux-music/core/internal/browsersession"
	"github.com/duxlabs-dev/dux-music/core/internal/cache"
	"github.com/duxlabs-dev/dux-music/core/internal/devices"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/link"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/netproxy"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
	"github.com/duxlabs-dev/dux-music/core/internal/recommend"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/similar"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/jellyfin"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
	"github.com/duxlabs-dev/dux-music/core/internal/source/subsonic"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic"
	"github.com/duxlabs-dev/dux-music/core/internal/sponsorblock"
	"github.com/duxlabs-dev/dux-music/core/internal/sysvol"
	"github.com/duxlabs-dev/dux-music/core/internal/window"
)

var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Run the playback daemon in the foreground (no UI)",
	Long: `Run the playback daemon in the foreground (no UI).

Every playback command starts it in the background when it isn't running.
For development only: DMUSIC_MPV_ARGS adds mpv options, e.g.
DMUSIC_MPV_ARGS=--ao=null. They come last and override the daemon's own,
TLS verification included. DMUSIC_BACKEND=builtin plays with the built-in
player even when mpv is installed. DMUSIC_NEW_INSTALL=1 adds the download
rule of a first start.`,
	RunE: func(_ *cobra.Command, _ []string) error {
		next, err := runDaemon()
		if err != nil && !errors.Is(err, errDaemonRunning) {
			notifyStartFailure(err)
		}
		if err != nil || next == nil {
			return err
		}
		return next.start()
	},
}

var errDaemonRunning = errors.New("a dmusic daemon is already running")

// uiCommand starts the UI process; nil is this program as `dmusic qs`. A test
// binary can't be that, so tests set their own.
var uiCommand func(context.Context, ...string) *exec.Cmd

// quitWindowLimit is how long a quit or restart waits for the open window.
const quitWindowLimit = 300 * time.Millisecond

// daemonExitWait is how long a new daemon waits for one that is shutting down.
const daemonExitWait = 5 * time.Second

// lockDaemon waits for a daemon without a socket to finish: dmusic quit
// returns once the socket is gone, while that daemon still saves its state.
func lockDaemon(path string) (*os.File, error) {
	deadline := time.Now().Add(daemonExitWait)
	for {
		lock, err := lockFile(path, syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return lock, err
		}
		if _, err := ipc.FindRunningSocket(); err == nil || time.Now().After(deadline) {
			return nil, errDaemonRunning
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// runDaemon opens the socket before anything that can be slow (the keyring
// may prompt), so a CLI waiting for it never gives up and starts a second
// daemon; requests wait until startup is done. It returns the relaunch a
// restart asked for, or nil.
func runDaemon() (*relaunch, error) {
	log.GetLogger().SetReportTimestamp(true)
	restore := takeRestore()
	if err := requireRuntimeDir(); err != nil {
		return nil, err
	}
	lock, err := lockDaemon(filepath.Join(appPaths.SocketDir(), ipc.AppName+".daemon.lock"))
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := migrateLegacyDirs(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	configDir, err := appPaths.ConfigDir()
	if err != nil {
		return nil, err
	}
	dataDir, err := appPaths.DataDir()
	if err != nil {
		return nil, err
	}
	cacheDir, err := appPaths.CacheDir()
	if err != nil {
		return nil, err
	}
	stateDir, err := appPaths.StateDir()
	if err != nil {
		return nil, err
	}
	// Earlier versions made these 0755; history and server addresses live there.
	for _, dir := range []string{configDir, dataDir, cacheDir, stateDir} {
		if err := os.Chmod(dir, 0o700); err != nil {
			log.Warnf("make %s private: %v", dir, err)
		}
	}
	// Before anything opens the files a restore replaces.
	secrets := keyring.Open()
	if err := applyRestore(ctx, backup.Dirs{Config: configDir, Data: dataDir, State: stateDir}, secrets); err != nil {
		return nil, err
	}
	// Before anything writes a file that would count as an earlier start.
	seedNewInstall(configDir, dataDir, stateDir)
	// Earlier versions paused YouTube Music across restarts and left this behind.
	_ = os.Remove(filepath.Join(stateDir, "youtube-music-pauses.json"))
	go watchDaemonLog(ctx, stateDir)
	prefs, err := settings.Open(configDir)
	if err != nil {
		return nil, err
	}
	// Before anything makes an HTTP client.
	proxies := startProxy(prefs.Get())
	// What the other requests of the daemon go over.
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		link.Tune(tr)
		// Deferred early, so that everything that sends has ended by then.
		defer tr.CloseIdleConnections()
	}
	defer netproxy.Default.Close()
	// Shared and outliving its sources: what it holds would stay past a daemon that
	// runs inside a longer-lived process, as in the tests.
	defer ytmusic.CloseIdleConnections()
	store, err := library.Open(ctx, filepath.Join(dataDir, "library.db"))
	if err != nil {
		return nil, err
	}
	defer store.Close()

	kindOptions := map[string][]string{local.Kind: {source.ConfigSubfolders}}
	registry := source.Registry{
		local.Kind:    local.Factory(store),
		subsonic.Kind: subsonic.Factory,
		jellyfin.Kind: jellyfin.Factory,
		ytmusic.Kind:  ytmusic.Factory,
	}
	meter := loudness.Find(true)
	cur := prefs.Get()
	meter.SetWanted(cur.ReplayGainMode != "off", cur.SkipSilence)
	if !meter.Available() {
		log.Infof("ffmpeg not found; tracks without ReplayGain tags won't be measured")
	}
	env := source.Env{Secrets: secrets, CacheDir: cacheDir, StateDir: stateDir, Meter: meter, Version: Version, Releases: releaseStore{prefs}, Saved: savedTrack(store),
		AIChecks: func() bool { return prefs.Get().Allows(settings.AIList) }}
	libs := library.NewManager(store, registry, env, local.Files{})
	defer libs.Close()
	libs.SetSessionReader(ipc.ReadSession(func() browsersession.Env { return browsersession.SystemEnv(secrets) }))
	libs.SetPreferred(cur.PreferredLibrary)

	// mpv's socket lives in a private subdirectory so FindRunningSocket,
	// which dials every dmusic-*.sock, never mistakes it for ours.
	mpvDir := filepath.Join(appPaths.SocketDir(), ipc.AppName)
	if err := os.MkdirAll(mpvDir, 0o700); err != nil {
		return nil, err
	}
	bus := ipc.NewBus()
	mixer := sysvol.Find()
	var system player.SystemVolume
	if mixer != nil {
		system = mixer
	}
	segments := sponsorblock.New(sponsorblock.Service, filepath.Join(cacheDir, "sponsorblock"), "dmusic/"+Version)
	pl := player.New(player.Config{
		Socket:    filepath.Join(mpvDir, fmt.Sprintf("mpv-%d.sock", os.Getpid())),
		ExtraArgs: strings.Fields(os.Getenv("DMUSIC_MPV_ARGS")),
		Backend:   os.Getenv("DMUSIC_BACKEND"),
		OnBackend: func(backend string) {
			if backend == player.BackendBuiltin {
				libs.SetPlayable(engine.Containers)
			} else {
				libs.SetPlayable(nil)
			}
		},
		Resolver: libs,
		Publish:  bus.Publish,
		Continue: continueQueue(libs),
		Blocked:  blockedEntry,
		Refeed: func(ctx context.Context, o player.Origin) (player.Feed, error) {
			sh, err := libs.PickSource(ctx, o.Kind, o.ID, o.Albums)
			if err == nil && sh.Feed == nil {
				err = fmt.Errorf("%s is no longer a shuffle over whole sources", o.Kind)
			}
			return sh.Feed, err
		},
		StatePath: filepath.Join(stateDir, "player-state.json"),
		Offtopic:  offtopicSpans(libs.MusicVideo, segments),
		Options:   proxies.playerOptions(prefs.Get()),
		System:    system,
	})
	playerDone := make(chan struct{})
	go func() {
		pl.Run(ctx)
		close(playerDone)
	}()

	ui := window.New(window.Config{
		Socket:     appPaths.SocketPath(),
		RuntimeDir: appPaths.SocketDir(),
		LogPath:    filepath.Join(stateDir, "ui.log"),
		Command:    uiCommand,
		OnStart: func() {
			if svc := recommender.Load(); svc != nil {
				svc.WindowOpened()
			}
		},
		OnExit: func() {
			if !prefs.Get().KeepPlayingOnClose {
				log.Infof("window closed and keep playing is off; stopping")
				cancel()
			}
		},
	})
	defer ui.Stop()
	// Quitting and restarting win over a window asked for while it closed.
	quit := ipc.QuitAfterWindow(bus, quitWindowLimit, cancel)
	stop := func() {
		ui.NoReopen()
		quit()
	}
	var next atomic.Pointer[relaunch]

	ready := make(chan struct{})
	d := &daemon{
		Deps: ipc.Deps{Bus: bus, Player: pl, Libraries: libs, Settings: prefs, Window: ui, KindOptions: kindOptions, FFmpeg: meter.Available(),
			Version: Version, Commit: Commit, Ctx: ctx, Quit: stop, Restart: restartRequest(ctx, pl, ui, &next, stop), CacheDir: cacheDir,
			Marks: pendingmarks.Open(filepath.Join(stateDir, pendingmarks.FileName))},
		ConfigDir: configDir, DataDir: dataDir, StateDir: stateDir, Secrets: secrets, Mixer: mixer, Meter: meter,
		PipeWire: devices.PipeWireAvailable(),
		Intro:    introEnd(func() bool { return prefs.Get().Allows(settings.SkipNonMusic) }, libs.MusicVideo, segments),
		Metered:  library.NewMeteredWatch(ctx, library.WatchMetered),
		proxies:  proxies,
		ready:    ready,
	}
	srv := ipc.NewServer(newRegistry(d), bus)
	srv.Ready = ready
	if err := srv.Listen(); err != nil {
		return nil, err
	}
	defer srv.Close()
	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Serve(ctx) }()

	if err := libs.Load(ctx); err != nil {
		return nil, err
	}
	for _, f := range d.features {
		if f.start == nil {
			continue
		}
		if err := f.start(d); err != nil {
			return nil, err
		}
	}
	go link.Watch(ctx, networkEvents(ctx), readNetwork, d.networkChanged)
	close(ready)
	log.Infof("dmusic daemon ready (ipc=%s)", srv.SocketPath())
	restore.apply(ctx, pl, ui)
	go func() {
		version, err := player.CheckMPV(ctx, "mpv")
		if err != nil {
			log.Warnf("mpv check: %v", err)
			return
		}
		log.Infof("using mpv %s", version)
	}()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	select {
	case sig := <-sigs:
		log.Infof("received %s, shutting down", sig)
	case <-ctx.Done():
		if next.Load() != nil {
			log.Infof("restart requested, shutting down")
		} else {
			log.Infof("quit requested, shutting down")
		}
	case err := <-srvErr:
		if err != nil {
			log.Errorf("ipc server: %v", err)
		}
	}
	ui.NoReopen()
	cancel()
	srv.Close()
	<-playerDone
	for _, f := range d.features {
		if f.stop != nil {
			f.stop()
		}
	}
	return next.Load(), nil
}

// How the daemon hears of the network; tests replace them.
var (
	networkEvents = link.Events
	readNetwork   = link.ReadNetwork
)

// networkChanged follows a change of network that link.Watch saw.
func (d *daemon) networkChanged(c link.Change) {
	if c.Moved || c.Dropped > 0 {
		for _, f := range d.onNetwork {
			f()
		}
	}
	// Without a way out the player plays its cache on; the stall watch takes
	// over once that runs dry.
	if c.Offline {
		return
	}
	ctx, cancel := context.WithTimeout(d.Ctx, 10*time.Second)
	defer cancel()
	if err := d.Player.Reconnect(ctx, c.Moved, c.Gone); err != nil && d.Ctx.Err() == nil {
		log.Warnf("playback after a change of network: %v", err)
	}
}

// applyRestore finishes a staged restore. One that can't be prepared changes
// nothing and the daemon runs on; one cut off half way has to finish first.
func applyRestore(ctx context.Context, dirs backup.Dirs, secrets backup.Secrets) error {
	res, err := backup.ApplyPending(ctx, dirs, secrets, Version)
	if res != nil && res.Error == "" {
		log.Infof("restored from a backup: %s", strings.Join(res.Parts, ", "))
	}
	return err
}

// seedNewInstall gives a first start its default rule. DMUSIC_NEW_INSTALL
// asks for it in a development run that has its libraries already.
func seedNewInstall(configDir, dataDir, stateDir string) {
	if os.Getenv("DMUSIC_NEW_INSTALL") == "" && !newInstall(configDir, dataDir, stateDir) {
		return
	}
	if err := cache.SeedRules(configDir); err != nil {
		log.Warnf("can't save the default rule for downloads: %v", err)
	}
}

// newInstall says nothing of an earlier start is there. A missing library
// index alone doesn't: the data folder may have been deleted.
func newInstall(configDir, dataDir, stateDir string) bool {
	if files, err := os.ReadDir(configDir); err != nil || len(files) > 0 {
		return false
	}
	for _, path := range []string{filepath.Join(dataDir, "library.db"), filepath.Join(stateDir, "player-state.json")} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

// continueTracks is how many tracks one continue adds.
const continueTracks = 5

// continueQueue picks what continues the queue when it runs out:
// continueTracks tracks like the session (seeds), else a shuffle over all
// libraries, none already queued.
func continueQueue(libs *library.Manager) func(context.Context, string, []source.Track, map[source.Ref]bool) ([]source.Track, map[source.Ref]player.Why, error) {
	lists := &playlistIndex{libs: libs}
	return func(ctx context.Context, mode string, seeds []source.Track, queued map[source.Ref]bool) ([]source.Track, map[source.Ref]player.Why, error) {
		taste := autoplayTaste(ctx)
		// Nothing of a source that is away is picked, or a track that is gone.
		var away atomic.Pointer[library.Reason]
		skip := func(t source.Track) bool {
			if taste.Hidden(t) {
				return true
			}
			r := libs.Unavailable(ctx, t.Ref())
			if r.Code != "" {
				away.Store(&r)
			}
			// A held track can't play now either.
			return r.Code != "" || libs.Held(t.Ref())
		}
		if mode == player.ContinueSimilar {
			found := map[source.Ref]similar.Why{}
			if ts := pickSimilar(ctx, libs, lists, seeds, queued, found, taste, skip); len(ts) > 0 {
				return ts, similarWhy(found, ts, taste.Policy), nil
			}
		}
		sh, err := libs.ShuffleSource(ctx, "tracks", "")
		if err != nil {
			return nil, nil, err
		}
		next := func(ctx context.Context, k int) ([]source.Track, error) {
			if sh.Feed != nil {
				return sh.Feed.Next(ctx, k)
			}
			ts := sh.Tracks
			sh.Tracks = nil
			return ts, nil
		}
		ts, err := similar.TopUp(ctx, continueTracks, next, queued, skip)
		why := make(map[source.Ref]player.Why, len(ts))
		for _, t := range ts {
			why[t.Ref()] = player.Why{Mode: player.ContinueRandom}
		}
		// An error has the player ask again: the source may come back.
		if r := away.Load(); err == nil && len(ts) == 0 && r != nil {
			err = *r
		}
		return ts, why, err
	}
}

const (
	// similarServerTimeout bounds the server's own similar call per seed.
	similarServerTimeout = 3 * time.Second
	// similarTimeout leaves the random fallback time within a continue.
	similarTimeout = 20 * time.Second
)

func similarWhy(found map[source.Ref]similar.Why, picks []source.Track, policy int) map[source.Ref]player.Why {
	out := make(map[source.Ref]player.Why, len(picks))
	for _, t := range picks {
		w := found[t.Ref()]
		out[t.Ref()] = player.Why{Mode: player.ContinueSimilar, Seed: w.Seed, Signal: w.Signal, Policy: policy}
	}
	return out
}

func pickSimilar(ctx context.Context, libs *library.Manager, lists *playlistIndex, seeds []source.Track, queued map[source.Ref]bool, why map[source.Ref]similar.Why, taste recommend.Autoplay, skip func(source.Track) bool) []source.Track {
	ctx, cancel := context.WithTimeout(ctx, similarTimeout)
	defer cancel()
	all, err := libs.Store().Libraries(ctx)
	if err != nil {
		log.Warnf("similar tracks: %v", err)
		return nil
	}
	enabled := map[string]bool{}
	for _, l := range all {
		enabled[l.ID] = l.Enabled
	}
	seeds = slices.DeleteFunc(slices.Clone(seeds), func(t source.Track) bool { return !enabled[t.Library] })
	in := similar.Input{
		Seeds:  seeds,
		Queued: queued,
		Skip: func(t source.Track) bool {
			return !enabled[t.Library] || skip(t)
		},
		Catalog:       catalog{libs},
		Playlists:     lists,
		Server:        serverSimilar(libs),
		ServerTimeout: similarServerTimeout,
		Recent:        recentPlays(ctx),
		Why:           why,
		Weigh:         taste.Weigh,
	}
	picks := similar.Pick(ctx, in, continueTracks)
	store := libs.Store()
	return leaveOutAI(ctx, picks, func(lib string) source.Source {
		src, _ := libs.Get(lib)
		return src
	}, func(t source.Track) bool {
		_, err := store.Track(ctx, t.Library, t.ID)
		return err == nil
	})
}

// leaveOutAI checks the picks of a continue against each service that labels
// AI-generated music and drops what it hides. Only the picks are asked about,
// not the hundred candidates they came from, and saved music is never hidden.
func leaveOutAI(ctx context.Context, picks []source.Track, get func(lib string) source.Source, saved func(source.Track) bool) []source.Track {
	byLib := map[string][]source.Track{}
	for _, t := range picks {
		if !saved(t) {
			byLib[t.Library] = append(byLib[t.Library], t)
		}
	}
	hidden := map[source.Ref]bool{}
	for lib, ts := range byLib {
		f, ok := get(lib).(source.AIFilter)
		if !ok {
			continue
		}
		kept := map[source.Ref]bool{}
		for _, t := range f.LeaveOutAI(ctx, ts) {
			kept[t.Ref()] = true
		}
		for _, t := range ts {
			hidden[t.Ref()] = !kept[t.Ref()]
		}
	}
	return slices.DeleteFunc(slices.Clone(picks), func(t source.Track) bool { return hidden[t.Ref()] })
}

func serverSimilar(libs *library.Manager) similar.Server {
	return func(ctx context.Context, seed source.Track) ([]source.Track, error) {
		src, err := libs.Get(seed.Library)
		if err != nil {
			return nil, err
		}
		s, ok := src.(source.SimilarTracks)
		if !ok {
			return nil, nil
		}
		ts, err := s.SimilarTracks(ctx, seed, source.MaxSimilarTracks)
		if errors.Is(err, source.ErrUnsupported) {
			return nil, nil
		}
		return ts, err
	}
}

// recentPlays is when the latest plays were; none while the history is
// unavailable.
func recentPlays(ctx context.Context) map[source.Ref]time.Time {
	h := historyStore.Load()
	if h == nil {
		return nil
	}
	plays, err := h.List(ctx, 500, 0)
	if err != nil {
		log.Warnf("similar tracks: recent plays: %v", err)
		return nil
	}
	out := make(map[source.Ref]time.Time, len(plays))
	for _, p := range plays {
		if _, ok := out[p.Track.Ref()]; !ok {
			out[p.Track.Ref()] = time.Unix(p.PlayedAt, 0)
		}
	}
	return out
}

// catalog reads candidates from the index for local libraries and synced
// servers, and from the server for the others.
type catalog struct{ libs *library.Manager }

func (c catalog) indexed(ctx context.Context, lib string) bool {
	return !c.libs.Server(lib) || c.libs.Store().Synced(ctx, lib)
}

// Live lookups are bounded: a few artists, a few albums each.
const (
	liveArtists = 4
	liveAlbums  = 3
	liveRandom  = 200
)

func (c catalog) TracksByArtists(ctx context.Context, lib string, artistIDs []string, limit int) ([]source.Track, error) {
	if c.indexed(ctx, lib) {
		return c.libs.Store().TracksByArtists(ctx, lib, artistIDs, limit)
	}
	b, err := c.libs.Browser(ctx, lib)
	if err != nil {
		return nil, err
	}
	var out []source.Track
	for _, id := range source.Window(artistIDs, 0, liveArtists) {
		albums, err := b.Albums(ctx, id)
		if err != nil {
			return source.Window(out, 0, limit), err
		}
		rand.Shuffle(len(albums), func(i, j int) { albums[i], albums[j] = albums[j], albums[i] })
		for _, a := range source.Window(albums, 0, liveAlbums) {
			full, err := b.Album(ctx, a.ID)
			if err != nil {
				return source.Window(out, 0, limit), err
			}
			out = append(out, full.Tracks...)
		}
	}
	return source.Window(out, 0, limit), nil
}

// Collaborators is index-only: asking a server would take a call per album.
func (c catalog) Collaborators(ctx context.Context, lib string, artistIDs []string, limit int) ([]similar.Collaborator, error) {
	if !c.indexed(ctx, lib) {
		return nil, nil
	}
	cs, err := c.libs.Store().Collaborators(ctx, lib, artistIDs, limit)
	out := make([]similar.Collaborator, len(cs))
	for i, co := range cs {
		out[i] = similar.Collaborator{ID: co.ID, Count: co.Count}
	}
	return out, err
}

func (c catalog) TracksByGenre(ctx context.Context, lib, genre string, limit int) ([]source.Track, error) {
	if c.indexed(ctx, lib) {
		return c.libs.Store().TracksByGenre(ctx, lib, genre, limit)
	}
	src, err := c.libs.Get(lib)
	if err != nil {
		return nil, err
	}
	r, ok := src.(source.RandomTracks)
	if !ok {
		return nil, nil
	}
	ts, err := r.RandomTracks(ctx, liveRandom)
	ts = slices.DeleteFunc(ts, func(t source.Track) bool { return !source.HasGenre(t.Genre, genre) })
	return source.Window(ts, 0, limit), err
}

// playlistIndex is what scoring needs of every local playlist and of the
// server playlists of the libraries asked about; server playlists are read at
// most once per playlistTTL, or playlistRetry after a failed read.
type playlistIndex struct {
	libs *library.Manager
	mu   sync.Mutex
	// sets maps a server library to its playlists.
	sets map[string]*playlistSet
}

const (
	playlistTTL   = 30 * time.Minute
	playlistRetry = 2 * time.Minute
	// maxPlaylists bounds the playlists read per library.
	maxPlaylists     = 50
	playlistsTimeout = 10 * time.Second
	// playlistSample bounds the tracks kept per playlist as candidates.
	playlistSample = 300
	// maxPlaylistRefs bounds the tracks per library whose playlists are kept.
	maxPlaylistRefs = 20000
)

// playlistSet is a library's playlists: each one's length and first tracks,
// and which of them hold a track.
type playlistSet struct {
	until   time.Time
	lens    map[string]int
	samples map[string][]source.Track
	holding map[source.Ref][]string
}

func newPlaylistSet() *playlistSet {
	return &playlistSet{lens: map[string]int{}, samples: map[string][]source.Track{}, holding: map[source.Ref][]string{}}
}

func (s *playlistSet) add(id string, ts []source.Track) {
	s.lens[id] = len(ts)
	s.samples[id] = slices.Clone(source.Window(ts, 0, playlistSample))
	for _, t := range ts {
		r := t.Ref()
		ids, ok := s.holding[r]
		switch {
		case !ok && len(s.holding) >= maxPlaylistRefs:
			continue
		case len(ids) > 0 && ids[len(ids)-1] == id:
			continue
		}
		s.holding[r] = append(ids, id)
	}
}

// match adds the playlists holding any of refs to out, keyed prefix+id.
func (s *playlistSet) match(refs []source.Ref, limit int, prefix string, out map[string]similar.Playlist) {
	for _, r := range refs {
		for _, id := range s.holding[r] {
			pl := out[prefix+id]
			if pl.Len == 0 {
				pl = similar.Playlist{Len: s.lens[id], Tracks: source.Window(s.samples[id], 0, limit)}
			}
			pl.Seeds = append(pl.Seeds, r)
			out[prefix+id] = pl
		}
	}
}

func (x *playlistIndex) PlaylistsWith(ctx context.Context, refs []source.Ref, limit int) (map[string]similar.Playlist, error) {
	refs = slices.Compact(slices.SortedFunc(slices.Values(refs), func(a, b source.Ref) int {
		return cmp.Or(strings.Compare(a.Library, b.Library), strings.Compare(a.ID, b.ID))
	}))
	libs := map[string]bool{"": true}
	for _, r := range refs {
		libs[r.Library] = true
	}
	x.evict()
	out := map[string]similar.Playlist{}
	var errs []error
	for lib := range libs {
		set, err := x.get(ctx, lib)
		errs = append(errs, err)
		set.match(refs, limit, lib+"\x00", out)
	}
	return out, errors.Join(errs...)
}

// evict drops expired sets, so a removed library's go too.
func (x *playlistIndex) evict() {
	x.mu.Lock()
	defer x.mu.Unlock()
	for lib, set := range x.sets {
		if time.Now().After(set.until) {
			delete(x.sets, lib)
		}
	}
}

func (x *playlistIndex) get(ctx context.Context, lib string) (*playlistSet, error) {
	ctx, cancel := context.WithTimeout(ctx, playlistsTimeout)
	defer cancel()
	if lib == "" {
		return localPlaylistSet(ctx)
	}
	x.mu.Lock()
	set, ok := x.sets[lib]
	x.mu.Unlock()
	if ok {
		return set, nil
	}
	set, err := x.serverPlaylistSet(ctx, lib)
	set.until = time.Now().Add(playlistTTL)
	if err != nil {
		set.until = time.Now().Add(playlistRetry)
	}
	x.mu.Lock()
	if x.sets == nil {
		x.sets = map[string]*playlistSet{}
	}
	x.sets[lib] = set
	x.mu.Unlock()
	return set, err
}

// localPlaylistSet is empty until the playlists feature has started.
func localPlaylistSet(ctx context.Context) (*playlistSet, error) {
	set := newPlaylistSet()
	svc := localPlaylists.Load()
	if svc == nil {
		return set, nil
	}
	all, err := svc.Store.List(ctx)
	if err != nil {
		return set, err
	}
	for _, p := range source.Window(all, 0, maxPlaylists) {
		full, err := svc.Store.Get(ctx, p.ID)
		if err != nil {
			return set, err
		}
		set.add(p.ID, full.Tracks)
	}
	return set, nil
}

// serverPlaylistSet returns what it read before an error too.
func (x *playlistIndex) serverPlaylistSet(ctx context.Context, lib string) (*playlistSet, error) {
	set := newPlaylistSet()
	src, err := x.libs.Get(lib)
	if err != nil {
		return set, err
	}
	pl, ok := src.(source.Playlists)
	if !ok {
		return set, nil
	}
	all, err := pl.Playlists(ctx)
	if err != nil {
		return set, err
	}
	for _, p := range source.Window(all, 0, maxPlaylists) {
		full, err := pl.Playlist(ctx, p.ID)
		if err != nil {
			return set, err
		}
		for i := range full.Tracks {
			if full.Tracks[i].Library == "" {
				full.Tracks[i].Library = lib
			}
		}
		set.add(p.ID, full.Tracks)
	}
	return set, nil
}
