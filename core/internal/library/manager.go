package library

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/holdoff"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/loudness"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Info is a library as the UI sees it: what it is, what it can do, and why
// it isn't working if it isn't. Available is false while its tracks can't
// play (Error says why), and for a library that is turned off.
type Info struct {
	source.Library
	Capabilities []string `json:"capabilities"`
	// Notices are the messages of NoticeCodes, for older UIs.
	Notices     []string        `json:"notices"`
	NoticeCodes []source.Notice `json:"noticeCodes"`
	Available   bool            `json:"available"`
	// Error is ErrorCode in plain English.
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	// LastScan is the unix time of the last full scan of an indexed library.
	LastScan int64 `json:"lastScan,omitempty"`
	// Synced is a server with a complete sync: it lists while unreachable.
	Synced bool `json:"synced,omitempty"`
	// TrackCount is how many tracks the library's rows hold: a shuffle over
	// everything draws from them in proportion.
	TrackCount int `json:"trackCount"`
	// Server is what the last successful ping learned about the server.
	Server *source.ServerInfo `json:"server,omitempty"`
	// Certificate is one of the server's addresses that the user could accept.
	Certificate *source.Certificate `json:"certificate,omitempty"`
	// OtherNetwork says the plain first address is held back because this
	// network isn't the confirmed one.
	OtherNetwork bool `json:"otherNetwork,omitempty"`
	// SyncFavorites is the Sync favorites option, set only for a server
	// that keeps favorites.
	SyncFavorites *bool `json:"syncFavorites,omitempty"`
	// HideAI is the Hide AI-generated music option, set only for a source
	// that can filter.
	HideAI *bool `json:"hideAI,omitempty"`
	// SyncQueue is the Sync play queue option, set only for a server that
	// keeps one.
	SyncQueue *bool `json:"syncQueue,omitempty"`
	// PreferSongs is the option to play songs in place of music videos, set
	// only for a source that knows which is which.
	PreferSongs *bool `json:"preferSongs,omitempty"`
}

const (
	// A broken library is tried again on use at most this often.
	retryEvery  = 10 * time.Second
	pingTimeout = 15 * time.Second
	// Capabilities a server reveals during requests are published after
	// this quiet time.
	capsDelay = 2 * time.Second
)

var (
	_ player.Availability = (*Manager)(nil)
	_ player.StreamHolder = (*Manager)(nil)
	_ player.CopyFinder   = (*Manager)(nil)
)

// Manager builds a source for every configured library and routes track
// lookups to the right one.
type Manager struct {
	store    *Store
	registry source.Registry
	env      source.Env
	builtin  map[string]source.Source
	publish  atomic.Pointer[func(topic string, data any)]
	offline  atomic.Pointer[Offline]
	// playable is the containers the player plays; nil plays all.
	playable atomic.Pointer[[]string]
	// pending says whether an item has a mark waiting for its server.
	pending atomic.Pointer[func(lib, kind, id string) bool]
	catalog atomic.Pointer[catalogRun]
	metered atomic.Bool
	// catalogUp closes when StartCatalogs has run.
	catalogUp chan struct{}
	upOnce    sync.Once
	// readSession takes a refused sign-in again from its browser; nil without one.
	readSession atomic.Pointer[SessionReader]
	// hostPaths resolves sandboxed folder paths; nil outside a sandbox.
	hostPaths atomic.Pointer[HostPaths]

	mu       sync.RWMutex
	sources  map[string]source.Source
	errs     map[string]error
	scanning map[string]bool
	// indexGen counts a library's changes of config its index follows.
	indexGen map[string]int
	rescan   atomic.Pointer[func(id string)]
	// down holds the libraries whose server didn't answer the last ping.
	down map[string]bool
	// why holds a down server's reason where it says more than unreachable.
	why map[string]Reason
	// refused holds the libraries whose server refused the sign-in at the
	// last ping. Only startup, a network change and Retry ask again.
	refused map[string]bool
	// queueOff holds the libraries that turned Sync play queue off.
	queueOff map[string]bool
	// uncompared holds the libraries whose new address wasn't compared yet.
	uncompared map[string]bool
	compareMu  sync.Mutex
	// reached is when a comparison last found a library's server answering;
	// compareMu guards it.
	reached map[string]time.Time
	// suspect holds servers being pinged after a track of theirs failed to
	// load; the queue passes over their tracks until the ping answers.
	suspect map[string]bool
	// changes counts what can change Held and Skip, besides the copies.
	changes  atomic.Uint64
	copies   copies
	standIns standIns
	// blocked, when set, says what library shuffles leave out.
	blocked func(source.Track) bool
	// own are the playlists that belong to no library.
	own atomic.Pointer[source.Playlists]
	// preferred is the library to play a song from that several have.
	preferred atomic.Pointer[string]
	// badCopy are the copies that couldn't be opened.
	badCopy map[source.Ref]bool
	// copyHolds keeps out, for a while, the copies of a library that didn't
	// deliver one.
	copyHolds map[string]*copyHold
	// pacers space out the downloads of each library.
	pacers map[string]*holdoff.Pacer
	// held are the libraries whose service gives no streams for now.
	held  map[string]*streamHold
	tried map[string]time.Time
	// checking holds each running check of a library, closed when it ends.
	// asked counts the calls for one, answered how many of them a check has
	// answered.
	checking        map[string]chan struct{}
	asked, answered map[string]uint64
	// reported is each library's status as last published; noticed marks
	// libraries whose skipped tracks were already announced.
	reported  map[string]string
	noticed   map[string]bool
	servers   map[string]source.ServerInfo
	capsTimer *time.Timer
	// sessionKinds is SessionKinds' answer, built once.
	sessionKindsOnce sync.Once
	sessionKinds     []string
	// sessionSpecs caches SessionSpec per kind; a kind's spec is fixed.
	sessionSpecMu sync.Mutex
	sessionSpecs  map[string]sessionSpecEntry
	// starting holds the libraries whose first build still runs; it closes
	// when the build is done.
	starting map[string]chan struct{}
	// walks holds the running sync of each server library.
	walks map[string]walkRun
	// nextWalk is when a library may walk by itself again.
	nextWalk map[string]time.Time
	// checks holds the libraries whose catalog check runs; checked is when
	// each last ran.
	checks  map[string]bool
	checked map[string]time.Time
	// emptied holds the empty libraries whose next check waits.
	emptied map[string]bool
	// syncOff holds the libraries with Sync favorites off.
	syncOff map[string]bool
	// confirmShortAfter is how long a short list of follows has to stay the
	// same before it is believed.
	confirmShortAfter time.Duration
	// shorts holds the last short list of follows by library, under mu.
	shorts map[string]shortFollowsSeen
	// accounts counts each library's account changes, so what was read
	// from the old account before one is dropped.
	accounts map[string]int
	// guards orders long jobs' writes against changes, see Writes.
	guards map[string]*writeGuard
	// expected are the items a job is about to heart, see Expect.
	expectedMu sync.Mutex
	expected   map[expectedItem]source.SearchResult
	// listed are the playlists each account's own list had, see DatePlaylist.
	listedMu sync.Mutex
	listed   map[string]map[string]bool
	// forgetting holds the libraries whose old account's rows are still to
	// clear, with whether the app's own hearts stay; no walk starts meanwhile.
	forgetting map[string]bool
	optMu      optMutex // serializes SetOptions and account changes
	// cfgMu serializes the writes of a library's stored row, each a read of it
	// followed by a write of the whole.
	cfgMu sync.Mutex
	// lists sums up the server playlists each library had at its last scan,
	// shown the rows its lists showed at its last change.
	lists map[string][sha256.Size]byte
	shown map[string]*shownRows

	qcMu sync.Mutex
	qc   *quickConnectSession
	// Fields so a test can shorten them without racing other tests.
	qcEvery, qcLifetime time.Duration
	maxCatalog          int
	gateEvery           time.Duration

	// ctx is the context of work, which holds the goroutines Close waits for.
	ctx   context.Context
	work  *lifecycle.Group
	addMu sync.Mutex // makes a single-library kind's check and add one step
}

func NewManager(store *Store, registry source.Registry, env source.Env, builtin ...source.Source) *Manager {
	if env.Stored == nil {
		env.Stored = func(id string) bool {
			n, err := store.TrackCount(context.Background(), id)
			return err == nil && n > 0
		}
	}
	m := &Manager{
		store:             store,
		registry:          registry,
		env:               env,
		builtin:           make(map[string]source.Source),
		sources:           make(map[string]source.Source),
		errs:              make(map[string]error),
		scanning:          make(map[string]bool),
		indexGen:          make(map[string]int),
		down:              make(map[string]bool),
		why:               make(map[string]Reason),
		refused:           make(map[string]bool),
		queueOff:          make(map[string]bool),
		uncompared:        make(map[string]bool),
		reached:           make(map[string]time.Time),
		suspect:           make(map[string]bool),
		held:              make(map[string]*streamHold),
		badCopy:           make(map[source.Ref]bool),
		copyHolds:         make(map[string]*copyHold),
		pacers:            make(map[string]*holdoff.Pacer),
		tried:             make(map[string]time.Time),
		checking:          make(map[string]chan struct{}),
		asked:             make(map[string]uint64),
		answered:          make(map[string]uint64),
		reported:          make(map[string]string),
		noticed:           make(map[string]bool),
		servers:           make(map[string]source.ServerInfo),
		starting:          make(map[string]chan struct{}),
		walks:             make(map[string]walkRun),
		nextWalk:          make(map[string]time.Time),
		checks:            make(map[string]bool),
		emptied:           make(map[string]bool),
		checked:           make(map[string]time.Time),
		syncOff:           make(map[string]bool),
		confirmShortAfter: 10 * time.Minute,
		optMu:             make(optMutex, 1),
		shorts:            make(map[string]shortFollowsSeen),
		accounts:          make(map[string]int),
		guards:            make(map[string]*writeGuard),

		forgetting: make(map[string]bool),

		qcEvery:    quickConnectEvery,
		qcLifetime: quickConnectLifetime,
		maxCatalog: maxCatalog,
		gateEvery:  gateEvery,

		shown: make(map[string]*shownRows),
		lists: make(map[string][sha256.Size]byte),
	}
	m.catalogUp = make(chan struct{})
	m.work = lifecycle.New()
	m.ctx = m.work.Context()
	if m.env.Metered == nil {
		m.env.Metered = m.meteredKnown
	}
	if m.env.Pictures == nil && store != nil {
		m.env.Pictures = store
	}
	for _, b := range builtin {
		m.builtin[b.Library().ID] = b
	}
	return m
}

// closeWait bounds Close: a library build can wait on the keyring, which
// doesn't stop when cancelled.
const closeWait = 3 * time.Second

// Close cancels the manager's background work and waits up to closeWait for
// it, then closes the sources, so none of it outlives the store.
func (m *Manager) Close() {
	if !m.work.Close(closeWait) {
		log.Infof("libraries: stopped waiting for background work after %s", closeWait)
	}
	m.mu.Lock()
	srcs := m.sources
	m.sources = make(map[string]source.Source)
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, src := range srcs {
		wg.Go(func() { _ = src.Close() })
	}
	wg.Wait()
}

// Go runs f as work that Close waits for, or not at all once it has begun.
func (m *Manager) Go(f func()) { m.work.Go(f) }

func (m *Manager) Kinds() []string { return m.registry.Kinds() }

// Load builds every enabled library in the background, since a server
// library waits for the keyring. Until its build is done a library counts
// as available, and lookups in it wait for the build. One broken library
// does not stop the others; its error shows in List.
func (m *Manager) Load(ctx context.Context) error {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return err
	}
	forgets, err := m.store.PendingForgets(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	maps.Copy(m.forgetting, forgets)
	for _, lib := range libs {
		m.noteOptionsLocked(lib)
		if !lib.Enabled {
			continue
		}
		done := make(chan struct{})
		m.starting[lib.ID] = done
		started := m.work.Go(func() {
			m.build(lib)
			m.mu.Lock()
			delete(m.starting, lib.ID)
			m.mu.Unlock()
			close(done)
			m.PublishChanges(m.ctx)
		})
		if !started {
			delete(m.starting, lib.ID)
			close(done)
		}
	}
	return nil
}

// await waits for a library's first build, if it still runs.
func (m *Manager) await(ctx context.Context, id string) {
	m.mu.RLock()
	done := m.starting[id]
	m.mu.RUnlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (m *Manager) awaitAll(ctx context.Context) {
	m.mu.RLock()
	ids := make([]string, 0, len(m.starting))
	for id := range m.starting {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		m.await(ctx, id)
	}
}

// Starter is a source with background work of its own, begun only for the
// source a library uses, not for one built to check a config.
type Starter interface{ Start() }

// build (re)creates a library's source. Building may wait for the keyring,
// so it runs outside the lock.
func (m *Manager) build(lib source.Library) {
	var src source.Source
	var err error
	if lib.Enabled {
		src, err = m.registry.Build(lib, m.env)
	}
	if f, ok := src.(source.AIFilter); ok && err == nil {
		f.SetHideAI(configOn(lib.Config, source.ConfigHideAI))
	}
	if r, ok := src.(source.SongRadio); ok && err == nil {
		r.SetPreferSongs(configOn(lib.Config, source.ConfigPreferSongs))
	}
	if s, ok := src.(Starter); ok && err == nil {
		s.Start()
	}
	// Closing a source waits for its background work, so it runs unlocked.
	var closing []source.Source
	m.mu.Lock()
	if old, ok := m.sources[lib.ID]; ok {
		closing = append(closing, old)
		delete(m.sources, lib.ID)
	}
	delete(m.errs, lib.ID)
	delete(m.down, lib.ID)
	delete(m.why, lib.ID)
	delete(m.refused, lib.ID)
	m.tried[lib.ID] = time.Now()
	switch {
	case !lib.Enabled:
	case err != nil:
		log.Warnf("library %s (%s): %v", lib.Name, lib.Kind, err)
		m.errs[lib.ID] = err
	case m.ctx.Err() != nil:
		// Built after Close took the sources, so nothing else closes it.
		closing = append(closing, src)
	default:
		m.sources[lib.ID] = src
	}
	m.mu.Unlock()
	m.changes.Add(1)
	for _, s := range closing {
		_ = s.Close()
	}
}

func (m *Manager) List(ctx context.Context) ([]Info, error) {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	scans, err := m.store.LastScans(ctx)
	if err != nil {
		return nil, err
	}
	synced, err := m.store.SyncedLibraries(ctx)
	if err != nil {
		return nil, err
	}
	off := map[string][]string{}
	counts := make(map[string]int, len(libs))
	for _, lib := range libs {
		if !lib.Enabled {
			off[lib.ID] = m.offCaps(ctx, lib)
		}
		counts[lib.ID], _ = m.store.TrackCount(ctx, lib.ID)
	}
	// Outside the lock: telling the network can take a moment.
	held := map[string]bool{}
	for _, lib := range libs {
		if c, ok := m.connected(lib.ID); ok {
			held[lib.ID] = c.OtherNetwork()
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Info, 0, len(libs))
	for _, lib := range libs {
		info := Info{Library: lib, Capabilities: []string{}, Notices: []string{}, NoticeCodes: []source.Notice{}, OtherNetwork: held[lib.ID]}
		src, built := m.sources[lib.ID]
		switch {
		case built:
			info.Capabilities = source.Capabilities(src)
			if c, ok := src.(source.Connected); ok {
				if cert, pending := c.PendingCertificate(); pending {
					info.Certificate = &cert
				}
			}
			// a synced catalog shuffles from the store, once it holds tracks and while it can deliver
			if synced[lib.ID] && counts[lib.ID] > 0 && m.reasonLocked(lib.ID).Code == "" && !slices.Contains(info.Capabilities, source.CapRandomTracks) {
				info.Capabilities = append(info.Capabilities, source.CapRandomTracks)
			}
			if n, ok := src.(source.Notices); ok {
				for _, x := range n.Notices() {
					info.Notices = append(info.Notices, x.Message)
					info.NoticeCodes = append(info.NoticeCodes, x)
				}
			}
		case synced[lib.ID]:
			info.Capabilities = offlineCaps
		case !lib.Enabled:
			info.Capabilities = off[lib.ID]
		}
		for _, x := range addressNotices(lib.Config) {
			info.Notices = append(info.Notices, x.Message)
			info.NoticeCodes = append(info.NoticeCodes, x)
		}
		info.Synced = synced[lib.ID]
		info.TrackCount = counts[lib.ID]
		r := m.reasonLocked(lib.ID)
		info.Error, info.ErrorCode = r.Message, r.Code
		info.Available = lib.Enabled && r.Code == ""
		info.LastScan = scans[lib.ID]
		if srv, ok := m.servers[lib.ID]; ok {
			info.Server = &srv
		}
		if built && hasServerFavorites(src) {
			on := configSyncFavorites(lib.Config)
			info.SyncFavorites = &on
		}
		if _, ok := src.(source.AIFilter); built && ok {
			on := configOn(lib.Config, source.ConfigHideAI)
			info.HideAI = &on
		}
		if built && slices.Contains(info.Capabilities, source.CapPlayQueue) {
			on := configSyncQueue(lib.Config)
			info.SyncQueue = &on
		}
		if _, ok := src.(source.SongRadio); built && ok {
			on := configOn(lib.Config, source.ConfigPreferSongs)
			info.PreferSongs = &on
		}
		out = append(out, info)
	}
	return out, nil
}

// Get returns the working source of a library. Using a broken library is
// what retries it: one that failed to build is rebuilt now, one whose server
// was down is pinged in the background.
func (m *Manager) Get(id string) (source.Source, error) {
	if b, ok := m.builtin[id]; ok {
		return b, nil
	}
	m.await(m.ctx, id)
	m.watchCaps()
	m.mu.RLock()
	src, ok := m.sources[id]
	_, failed := m.errs[id]
	due := (failed || m.down[id] || m.unseenRefusalLocked(id, src)) && m.checking[id] == nil && time.Since(m.tried[id]) >= retryEvery
	m.mu.RUnlock()
	switch {
	case due && failed:
		m.retry(m.ctx, id)
	case due:
		m.work.Go(func() { m.retry(m.ctx, id) })
	}
	if ok {
		return src, nil
	}
	return m.get(id)
}

// unseenRefusalLocked is a refusal a call ran into, which is looked at once;
// one the ping found is not.
func (m *Manager) unseenRefusalLocked(id string, src source.Source) bool {
	rep, _ := src.(source.SignInReporter)
	return rep != nil && rep.SignInRefused() && !m.refused[id]
}

// get is Get without the retry, for the player's loop, which must not wait.
func (m *Manager) get(id string) (source.Source, error) {
	if b, ok := m.builtin[id]; ok {
		return b, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if src, ok := m.sources[id]; ok {
		return src, nil
	}
	if err := m.errs[id]; err != nil {
		return nil, fmt.Errorf("source %s is not working: %w", id, err)
	}
	return nil, fmt.Errorf("source %s: %w", id, source.ErrNotFound)
}

// Server says whether a library is a server without waiting on anything: its
// source pings, or with no source, its config has a server's address.
func (m *Manager) Server(id string) bool {
	src, err := m.get(id)
	if err != nil {
		lib, err := m.library(context.Background(), id)
		address, _ := lib.Config["url"].(string)
		return err == nil && address != ""
	}
	_, ok := src.(source.Pinger)
	return ok
}

// Cached says whether a track has a copy in the offline cache, with the
// gain measured for it.
func (m *Manager) Cached(ctx context.Context, ref source.Ref) (bool, *float64) {
	off := m.offline.Load()
	if off == nil {
		return false, nil
	}
	st, ok := (*off).Cached(ctx, ref)
	return ok, st.GainDB
}

func (m *Manager) Library(ctx context.Context, id string) (source.Library, error) {
	return m.library(ctx, id)
}

func (m *Manager) library(ctx context.Context, id string) (source.Library, error) {
	return m.store.Library(ctx, id)
}

// Meter measures loudness; it may be unavailable.
func (m *Manager) Meter() *loudness.Meter { return m.env.Meter }

// Store is the shared index, for features that look tracks up by path.
func (m *Manager) Store() *Store { return m.store }

// Working returns the working sources, ordered by library name.
func (m *Manager) Working(ctx context.Context) ([]source.Source, error) {
	m.awaitAll(ctx)
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []source.Source
	for _, lib := range libs {
		if src, ok := m.sources[lib.ID]; ok {
			out = append(out, src)
		}
	}
	return out, nil
}

// Find returns the library whose id or name (case-insensitive) is key.
func (m *Manager) Find(ctx context.Context, key string) (source.Source, error) {
	if src, err := m.Get(key); err == nil {
		return src, nil
	}
	srcs, err := m.Working(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range srcs {
		if strings.EqualFold(src.Library().Name, key) {
			return src, nil
		}
	}
	return nil, fmt.Errorf("no working source named %q", key)
}

// Favorites gathers favorites from every library that has them. A library
// that fails is skipped, so one offline server doesn't empty the list.
func (m *Manager) Favorites(ctx context.Context) (source.SearchResult, error) {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return source.SearchResult{}, err
	}
	synced, err := m.store.SyncedLibraries(ctx)
	if err != nil {
		return source.SearchResult{}, err
	}
	res := source.SearchResult{Artists: []source.Artist{}, Albums: []source.Album{}, Tracks: []source.Track{}}
	for _, lib := range libs {
		var r source.SearchResult
		if synced[lib.ID] {
			r, err = m.store.Favorites(ctx, lib.ID)
		} else {
			m.await(ctx, lib.ID)
			m.mu.RLock()
			src := m.sources[lib.ID]
			m.mu.RUnlock()
			f, ok := m.favoritesOf(lib.ID, src)
			if !ok {
				continue
			}
			r, err = f.Favorites(ctx)
		}
		if err != nil {
			log.Warnf("favorites of %s: %v", lib.Name, err)
			continue
		}
		res.Artists = append(res.Artists, r.Artists...)
		res.Albums = append(res.Albums, r.Albums...)
		res.Tracks = append(res.Tracks, r.Tracks...)
	}
	return res, nil
}

// meteredWait is how long a background download waits for the connection's
// state before it counts as metered.
const meteredWait = 30 * time.Second

// meteredKnown says whether the connection is metered, waiting for the state
// to be known first: guessing "not metered" at startup would download on a
// metered link. Only background work calls it. Unknown after meteredWait
// counts as metered, so the download waits for its next try.
func (m *Manager) meteredKnown() bool {
	timeout := time.NewTimer(meteredWait)
	defer timeout.Stop()
	select {
	case <-m.catalogUp:
	case <-timeout.C:
		return true
	case <-m.ctx.Done():
		return true
	}
	run := m.catalog.Load()
	select {
	case <-run.known:
		return m.metered.Load()
	case <-timeout.C:
		return true
	case <-m.ctx.Done():
		return true
	}
}
