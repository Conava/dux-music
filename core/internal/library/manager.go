package library

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	mathrand "math/rand/v2"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/holdoff"
	"github.com/Conava/dux-music/core/internal/keyring"
	"github.com/Conava/dux-music/core/internal/loudness"
	"github.com/Conava/dux-music/core/internal/player"
	"github.com/Conava/dux-music/core/internal/shuffle"
	"github.com/Conava/dux-music/core/internal/source"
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
	// SyncFavorites is the Sync favorites option, set only for a server
	// that keeps favorites.
	SyncFavorites *bool `json:"syncFavorites,omitempty"`
	// HideAI is the Hide AI-generated music option, set only for a source
	// that can filter.
	HideAI *bool `json:"hideAI,omitempty"`
}

// Reason says why a library or track can't play: a stable Code the UI
// words, and Message, plain English for logs and the CLI. Zero when it can.
type Reason struct{ Code, Message string }

// Error makes a Reason an error that IPC replies with its code.
func (r Reason) Error() string { return r.Message }

// Detailed is a Reason about one thing the UI names, such as a folder or a
// library.
type Detailed struct {
	Reason
	Detail string
}

// As lets errors.As find the Reason in a Detailed.
func (d Detailed) As(target any) bool {
	r, ok := target.(*Reason)
	if ok {
		*r = d.Reason
	}
	return ok
}

// Codes of Reason.
const (
	CodeServerUnreachable  = "serverUnreachable"
	CodeKeyringLocked      = "keyringLocked"
	CodeNoKeyring          = "noKeyring"
	CodeOpenFailed         = "openFailed"
	CodeFolderMissing      = "folderMissing"
	CodeFoldersMissing     = "foldersMissing"
	CodeTrackFolderMissing = "trackFolderMissing"
	CodeLibraryOff         = "libraryOff"
	// CodeSignInExpired is a server that refused the stored sign-in.
	CodeSignInExpired = "signInExpired"
	// CodeRateLimited is a service that asks to wait before the next request.
	CodeRateLimited = "rateLimited"
	// CodeNeedsMPV is a track in a format the built-in player can't play.
	CodeNeedsMPV = player.CodeNeedsMPV
	// CodeNotFound is an item a library doesn't have.
	CodeNotFound = "notFound"
)

// Codes of a refused libraries.add or libraries.update; the detail names the
// folder or the library in the way.
const (
	CodeFolderNotFound  = "folderNotFound"
	CodeFolderInLibrary = "folderInLibrary"
	CodeServerAdded     = "serverAdded"
	CodeKindAdded       = "kindAdded"
)

// Codes of a failed libraries.test (and serverUnreachable).
const (
	CodeSignInRefused = "signInRefused"
	// CodeNoAccounts is the answer of a kind whose session is one account.
	CodeNoAccounts           = "noAccounts"
	CodePasswordNeedsHTTPS   = "passwordNeedsHttps"
	CodeCertificateInvalid   = "certificateInvalid"
	CodeBadAddress           = "badAddress"
	CodeCredentialsInAddress = "credentialsInAddress"
	CodeRedirected           = "redirected"
	CodeTestFailed           = "testFailed"
	CodeNotRecognized        = "notRecognized"
	CodeQuickConnectOff      = "quickConnectOff"
	// CodeScanFailed is the code of a scanFailed event.
	CodeScanFailed = "scanFailed"
)

// testFailure words why a server test failed; the raw error goes to the log.
func testFailure(err error) Reason {
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var dns *net.DNSError
	switch {
	case errors.Is(err, source.ErrQuickConnectOff):
		return Reason{CodeQuickConnectOff, "Quick Connect is turned off on this server"}
	case errors.Is(err, source.ErrSignInNeeded):
		return Reason{CodeSignInExpired, "The sign-in expired; sign in again"}
	case errors.Is(err, source.ErrSignInRefused):
		return Reason{CodeSignInRefused, "The server refused the username or password"}
	case errors.Is(err, source.ErrPasswordNeedsHTTPS):
		return Reason{CodePasswordNeedsHTTPS, "Signing in with the password itself needs an https server address"}
	case errors.Is(err, source.ErrCredentialsInAddress):
		return Reason{CodeCredentialsInAddress, "Put the username and password in their own fields, not in the server address"}
	case errors.Is(err, source.ErrBadAddress):
		return Reason{CodeBadAddress, "That isn't an http(s) server address"}
	case errors.Is(err, source.ErrRedirected):
		return Reason{CodeRedirected, "The server redirected to another address; use that address as the server"}
	case errors.Is(err, source.ErrRateLimited):
		return Reason{CodeRateLimited, "The service is limiting requests; try again later"}
	case errors.As(err, &cert):
		return Reason{CodeCertificateInvalid, "The server's certificate isn't trusted"}
	case errors.Is(err, source.ErrNoConnection), errors.As(err, &op), errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return unreachable
	}
	return Reason{CodeTestFailed, "Couldn't connect to this server"}
}

var (
	TrackMissing  = Reason{CodeTrackFolderMissing, "Folder not found. It was removed or its drive isn't mounted."}
	NeedsMPV      = Reason{CodeNeedsMPV, "Requires mpv to play this format"}
	libraryOff    = Reason{CodeLibraryOff, "Library turned off or removed"}
	unreachable   = Reason{CodeServerUnreachable, "Server unreachable"}
	signInExpired = Reason{CodeSignInExpired, "The sign-in expired; sign in again"}
)

// buildReason words a library that failed to build; the error itself goes
// to the log.
func buildReason(err error) Reason {
	switch {
	case errors.Is(err, keyring.ErrLocked):
		return Reason{CodeKeyringLocked, "The system keyring is locked"}
	case errors.Is(err, keyring.ErrUnavailable):
		return Reason{CodeNoKeyring, "No system keyring is running"}
	}
	return Reason{CodeOpenFailed, "Couldn't open the library"}
}

// Availability is implemented by sources that know on their own when they,
// or single tracks, can't play (a local library whose folders are gone).
// Both are called often and must not block.
type Availability interface {
	Unavailable() Reason
	TrackUnavailable(ctx context.Context, id string) Reason
}

// Offline holds copies of remote tracks on disk, so they play while their
// server is unreachable.
type Offline interface {
	// Cached returns the file of a cached track with its measured gain and
	// silence.
	Cached(ctx context.Context, ref source.Ref) (player.Stream, bool)
	// Has says whether a track has a cached copy, without noting a use. known
	// is false when the cache can't tell.
	Has(ctx context.Context, ref source.Ref) (has, known bool)
	// Buffered returns the prefetched copy of an upcoming track.
	Buffered(ctx context.Context, ref source.Ref) (player.Stream, bool)
	// ProbedGain is the gain Probe measured for a track that isn't cached.
	ProbedGain(ctx context.Context, ref source.Ref) (float64, bool)
	// TypicalGain is what an unmeasured track of a library is likely to need.
	TypicalGain(ctx context.Context, libID string) float64
	// Probe measures a track's gain from the start of its stream.
	Probe(ctx context.Context, ref source.Ref) (float64, error)
	// Changes counts the copies, prefetched ones included, that came or went.
	Changes() uint64
	// Snapshot is the track as it was when it was cached.
	Snapshot(ctx context.Context, ref source.Ref) (source.Track, bool)
	// Clear removes a library's copies.
	Clear(ctx context.Context, libID string) error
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
	// refused holds the libraries whose server refused the sign-in at the
	// last ping. Only startup, a network change and Retry ask again.
	refused map[string]bool
	// suspect holds servers being pinged after a track of theirs failed to
	// load; the queue passes over their tracks until the ping answers.
	suspect map[string]bool
	// changes counts what can change Held and Skip, besides the copies.
	changes atomic.Uint64
	copies  copies
	// pacers space out the downloads of each library.
	pacers map[string]*holdoff.Pacer
	// held are the libraries whose service gives no streams for now.
	held     map[string]*streamHold
	tried    map[string]time.Time
	checking map[string]bool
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
	// syncOff holds the libraries with Sync favorites off.
	syncOff map[string]bool
	// accounts counts each library's account changes, so what was read
	// from the old account before one is dropped.
	accounts map[string]int
	// forgetting holds the libraries whose old account's rows are still to
	// clear, with whether the app's own hearts stay; no walk starts meanwhile.
	forgetting map[string]bool
	optMu      sync.Mutex // serializes SetOptions and account changes
	// cfgMu serializes the writes of a library's stored row, each a read of it
	// followed by a write of the whole.
	cfgMu sync.Mutex
	// unsure holds the libraries whose last scan failed and may have stored a
	// part; lists sums up the server playlists each had at its last scan.
	unsure map[string]bool
	lists  map[string][sha256.Size]byte

	qcMu sync.Mutex
	qc   *quickConnectSession
	// Fields so a test can shorten them without racing other tests.
	qcEvery, qcLifetime time.Duration
	maxCatalog          int
	gateEvery           time.Duration

	// ctx ends at Close; work holds the goroutines Close waits for.
	ctx    context.Context
	stop   context.CancelFunc
	workMu sync.Mutex // keeps spawn from racing Close's wait
	addMu  sync.Mutex // makes a single-library kind's check and add one step
	work   sync.WaitGroup
}

func NewManager(store *Store, registry source.Registry, env source.Env, builtin ...source.Source) *Manager {
	m := &Manager{
		store:    store,
		registry: registry,
		env:      env,
		builtin:  make(map[string]source.Source),
		sources:  make(map[string]source.Source),
		errs:     make(map[string]error),
		scanning: make(map[string]bool),
		indexGen: make(map[string]int),
		down:     make(map[string]bool),
		refused:  make(map[string]bool),
		suspect:  make(map[string]bool),
		held:     make(map[string]*streamHold),
		pacers:   make(map[string]*holdoff.Pacer),
		tried:    make(map[string]time.Time),
		checking: make(map[string]bool),
		reported: make(map[string]string),
		noticed:  make(map[string]bool),
		servers:  make(map[string]source.ServerInfo),
		starting: make(map[string]chan struct{}),
		walks:    make(map[string]walkRun),
		nextWalk: make(map[string]time.Time),
		checks:   make(map[string]bool),
		checked:  make(map[string]time.Time),
		syncOff:  make(map[string]bool),
		accounts: make(map[string]int),

		forgetting: make(map[string]bool),

		qcEvery:    quickConnectEvery,
		qcLifetime: quickConnectLifetime,
		maxCatalog: maxCatalog,
		gateEvery:  gateEvery,

		unsure: make(map[string]bool),
		lists:  make(map[string][sha256.Size]byte),
	}
	m.catalogUp = make(chan struct{})
	m.ctx, m.stop = context.WithCancel(context.Background())
	if m.env.Metered == nil {
		m.env.Metered = m.meteredKnown
	}
	for _, b := range builtin {
		m.builtin[b.Library().ID] = b
	}
	return m
}

// spawn runs f in the background for Close to wait on, and reports false
// without running it once the manager has closed.
func (m *Manager) spawn(f func()) bool {
	m.workMu.Lock()
	defer m.workMu.Unlock()
	if m.ctx.Err() != nil {
		return false
	}
	m.work.Go(f)
	return true
}

// closeWait bounds Close: a library build can wait on the keyring, which
// doesn't stop when cancelled.
const closeWait = 3 * time.Second

// Close cancels the manager's background work and waits up to closeWait for
// it, then closes the sources, so none of it outlives the store.
func (m *Manager) Close() {
	m.workMu.Lock()
	m.stop()
	m.workMu.Unlock()
	done := make(chan struct{})
	go func() {
		m.work.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWait):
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

func (m *Manager) Kinds() []string { return m.registry.Kinds() }

// SessionSpec is the browser sign-in of a kind whose source is a
// SessionSignIn.
func (m *Manager) SessionSpec(kind string) (source.SessionSpec, bool) {
	if _, ok := m.registry[kind]; !ok {
		return source.SessionSpec{}, false
	}
	m.sessionSpecMu.Lock()
	e, ok := m.sessionSpecs[kind]
	m.sessionSpecMu.Unlock()
	if ok {
		return e.spec, e.ok
	}
	spec, ok := m.buildSessionSpec(kind)
	m.sessionSpecMu.Lock()
	if m.sessionSpecs == nil {
		m.sessionSpecs = map[string]sessionSpecEntry{}
	}
	m.sessionSpecs[kind] = sessionSpecEntry{spec, ok}
	m.sessionSpecMu.Unlock()
	return spec, ok
}

type sessionSpecEntry struct {
	spec source.SessionSpec
	ok   bool
}

// buildSessionSpec builds a throwaway source of the kind to ask it.
func (m *Manager) buildSessionSpec(kind string) (source.SessionSpec, bool) {
	dir, err := os.MkdirTemp("", "dmusic-session-")
	if err != nil {
		return source.SessionSpec{}, false
	}
	defer os.RemoveAll(dir)
	lib := source.Library{ID: "probe-" + source.NewID(), Kind: kind, Name: "probe", Enabled: true, Config: map[string]any{}}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, map[string]string{}}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		return source.SessionSpec{}, false
	}
	defer src.Close()
	s, ok := src.(source.SessionSignIn)
	if !ok {
		return source.SessionSpec{}, false
	}
	return s.Session(), true
}

// SessionKinds lists the kinds that sign in with a browser session, in Kinds
// order. Kinds don't change while running, so the answer is kept.
func (m *Manager) SessionKinds() []string {
	m.sessionKindsOnce.Do(func() {
		m.sessionKinds = []string{}
		for _, k := range m.Kinds() {
			if _, ok := m.SessionSpec(k); ok {
				m.sessionKinds = append(m.sessionKinds, k)
			}
		}
	})
	return slices.Clone(m.sessionKinds)
}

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
		started := m.spawn(func() {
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
		f.SetHideAI(configHideAI(lib.Config))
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Info, 0, len(libs))
	for _, lib := range libs {
		info := Info{Library: lib, Capabilities: []string{}, Notices: []string{}, NoticeCodes: []source.Notice{}}
		src, built := m.sources[lib.ID]
		switch {
		case built:
			info.Capabilities = source.Capabilities(src)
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
			on := configHideAI(lib.Config)
			info.HideAI = &on
		}
		out = append(out, info)
	}
	return out, nil
}

// offlineCaps is what a synced library can do without a source (a locked
// keyring): its list comes from the index, its covers from disk.
var offlineCaps = []string{source.CapBrowse, source.CapCover, source.CapPing}

// offCaps is what a turned-off library is known to be, without building
// it: a server keeps its kind and its stored catalog for when it is back.
func (m *Manager) offCaps(ctx context.Context, lib source.Library) []string {
	if address, _ := lib.Config["url"].(string); address == "" {
		return []string{}
	}
	if stamp, last, err := m.store.CatalogState(ctx, lib.ID); err == nil && stamp != "" && last > 0 {
		return offlineCaps
	}
	return []string{source.CapPing}
}

// reasonLocked says why a configured library can't play; zero when it can.
func (m *Manager) reasonLocked(id string) Reason {
	if err := m.errs[id]; err != nil {
		return buildReason(err)
	}
	if m.refused[id] {
		return signInExpired
	}
	if m.down[id] {
		return unreachable
	}
	src, ok := m.sources[id]
	if !ok {
		return Reason{}
	}
	if a, ok := src.(Availability); ok {
		return a.Unavailable()
	}
	return Reason{}
}

// Add stores a new library and builds it. Secrets go to the secret store,
// never into the config.
func (m *Manager) Add(ctx context.Context, kind, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	return m.AddWithID(ctx, source.NewID(), kind, name, config, secrets)
}

// AddWithID is Add for a library whose id is already chosen: a Quick
// Connect token belongs to the device id made from it.
func (m *Manager) AddWithID(ctx context.Context, id, kind, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	if _, ok := m.registry[kind]; !ok {
		return source.Library{}, fmt.Errorf("unknown library kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	if err := m.checkSingleLibrary(ctx, kind); err != nil {
		return source.Library{}, err
	}
	if anonymous, _ := config[source.ConfigAnonymous].(bool); anonymous {
		if spec, ok := m.SessionSpec(kind); !ok || !spec.Anonymous {
			return source.Library{}, fmt.Errorf("%s can't be used without an account", kind)
		}
		// There is no service to take the hearts.
		config = withSyncFavorites(config, false)
	}
	name = source.Clean(name)
	if address, ok := config["url"].(string); ok {
		config = maps.Clone(config)
		config["url"] = strings.TrimRight(address, "/")
		// A name made from the address loses its slash with it.
		if short := strings.TrimRight(name, "/"); short != name && strings.HasSuffix(config["url"].(string), short) {
			name = short
		}
	}
	if name == "" {
		return source.Library{}, errors.New("a library needs a name")
	}
	lib := source.Library{ID: id, Kind: kind, Name: name, Enabled: true, Config: config}
	if config["auth"] == authQuickConnect && secrets["token"] == "" {
		return source.Library{}, errNoQuickConnectSession
	}
	if err := m.checkConflicts(ctx, id, name, nil, config); err != nil {
		return source.Library{}, err
	}
	for k, v := range secrets {
		if err := m.env.Secrets.Set(lib.ID, k, v); err != nil {
			m.dropSecrets(lib.ID)
			return source.Library{}, fmt.Errorf("store %s: %w", k, err)
		}
	}
	probe, err := m.registry.Build(lib, m.env)
	if err != nil {
		m.dropSecrets(lib.ID)
		return source.Library{}, err
	}
	_ = probe.Close()
	if err := m.addChecked(ctx, lib); err != nil {
		m.dropSecrets(lib.ID)
		return source.Library{}, err
	}
	m.noteOptions(lib)
	m.build(lib)
	m.sessionAccepted(id, secrets)
	m.startCatalogCheck(lib)
	return lib, nil
}

// sessionAccepted tells a library that the user signed in, when secrets hold
// the session that came of it: only one the service accepted gets this far.
func (m *Manager) sessionAccepted(id string, secrets map[string]string) {
	if secrets[source.SecretCookies] == "" {
		return
	}
	m.mu.RLock()
	src, refused := m.sources[id], m.refused[id]
	m.mu.RUnlock()
	if s, ok := src.(source.SessionAccepter); ok && !refused {
		m.endHold(id, nil)
		s.SessionAccepted()
		m.emit(TopicLibraries, map[string]any{"type": "signedIn", "library": id})
	}
}

// addChecked stores lib, re-checking a single-library kind under a lock so
// two adds that passed the early check can't both land. It touches only the
// store, never the network.
func (m *Manager) addChecked(ctx context.Context, lib source.Library) error {
	m.addMu.Lock()
	defer m.addMu.Unlock()
	if err := m.checkSingleLibrary(ctx, lib.Kind); err != nil {
		return err
	}
	return m.store.AddLibrary(ctx, lib)
}

// checkSingleLibrary refuses a second library of a kind that allows one.
func (m *Manager) checkSingleLibrary(ctx context.Context, kind string) error {
	if spec, ok := m.SessionSpec(kind); !ok || !spec.SingleLibrary {
		return nil
	}
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if lib.Kind == kind {
			return Detailed{Reason{CodeKindAdded, "Already added as " + lib.Name}, lib.Name}
		}
	}
	return nil
}

// HostPaths maps each path to the host path it stands for, or to itself.
// In a Flatpak every picked folder is its own document portal path, so a
// folder and its subfolder share no prefix until resolved.
type HostPaths func(ctx context.Context, paths []string) map[string]string

// SetHostPaths sets how folder paths are resolved before they are compared.
func (m *Manager) SetHostPaths(f HostPaths) { m.hostPaths.Store(&f) }

// checkConflicts refuses a library config whose new folders don't exist or
// lie in another library's folder, or whose server account another library
// already has. before is the config being edited, nil for a new library;
// what it already had isn't checked again. name is the library's own name.
func (m *Manager) checkConflicts(ctx context.Context, id, name string, before, config map[string]any) error {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		return err
	}
	libs = slices.DeleteFunc(libs, func(l source.Library) bool { return l.ID == id })
	had, folders := source.ConfigFolders(before), source.ConfigFolders(config)
	var added []string
	for _, folder := range folders {
		if slices.Contains(had, folder) {
			continue
		}
		if st, err := os.Stat(folder); err != nil || !st.IsDir() {
			return Detailed{Reason{CodeFolderNotFound, "Folder not found: " + folder}, folder}
		}
		added = append(added, folder)
	}
	host := m.resolveFolders(ctx, libs, added, folders)
	for _, folder := range added {
		for _, other := range folders {
			// Nested plain folders in one library are allowed; nested portal
			// folders are two documents over the same files.
			if other == folder || (host(folder) == folder && host(other) == other) {
				continue
			}
			if source.InFolder(host(folder), host(other)) || source.InFolder(host(other), host(folder)) {
				return Detailed{Reason{CodeFolderInLibrary, "Already in " + name}, name}
			}
		}
		for _, lib := range libs {
			for _, root := range source.ConfigFolders(lib.Config) {
				if source.InFolder(host(folder), host(root)) {
					return Detailed{Reason{CodeFolderInLibrary, "Already in " + lib.Name}, lib.Name}
				}
			}
		}
	}
	key, user := serverAccount(config)
	if key == "" || user == "" {
		return nil
	}
	if oldKey, oldUser := serverAccount(before); oldKey == key && strings.EqualFold(oldUser, user) {
		return nil
	}
	for _, lib := range libs {
		if k, u := serverAccount(lib.Config); k == key && strings.EqualFold(u, user) {
			return Detailed{Reason{CodeServerAdded, "Already added as " + lib.Name}, lib.Name}
		}
	}
	return nil
}

// resolveFolders looks up the host paths of added, own and every library's
// folders in one call; without a resolver each path stands for itself.
func (m *Manager) resolveFolders(ctx context.Context, libs []source.Library, added, own []string) func(string) string {
	f := m.hostPaths.Load()
	if f == nil || len(added) == 0 {
		return func(p string) string { return p }
	}
	paths := slices.Concat(added, own)
	for _, lib := range libs {
		paths = append(paths, source.ConfigFolders(lib.Config)...)
	}
	hosts := (*f)(ctx, paths)
	return func(p string) string {
		if h, ok := hosts[p]; ok && filepath.IsAbs(h) {
			return filepath.Clean(h)
		}
		return p
	}
}

// serverAccount is a config's server, as ServerKey, and user name.
func serverAccount(config map[string]any) (key, user string) {
	address, _ := config["url"].(string)
	user, _ = config["username"].(string)
	return source.ServerKey(address), user
}

// dropSecrets undoes a half-added library's credentials; a failure leaves them in the keyring.
func (m *Manager) dropSecrets(id string) {
	if err := m.env.Secrets.Delete(id); err != nil {
		log.Warnf("library %s: can't remove its stored credentials: %v", id, err)
	}
}

func (m *Manager) Remove(ctx context.Context, id string) error {
	m.await(ctx, id)
	m.stopWalk(ctx, id)
	if err := m.store.RemoveLibrary(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	src := m.sources[id]
	delete(m.sources, id)
	delete(m.errs, id)
	delete(m.down, id)
	delete(m.refused, id)
	delete(m.held, id)
	delete(m.pacers, id)
	m.changes.Add(1)
	delete(m.syncOff, id)
	delete(m.unsure, id)
	delete(m.lists, id)
	// The user removed it: the queue passes over its tracks without a notice
	// until the player drops them.
	m.noticed[id] = true
	m.mu.Unlock()
	if src != nil {
		_ = src.Close()
	}
	if off := m.offline.Load(); off != nil {
		if err := (*off).Clear(ctx, id); err != nil {
			log.Warnf("clear the cache of library %s: %v", id, err)
		}
	}
	m.removeCovers(id)
	return m.env.Secrets.Delete(id)
}

// removeCovers deletes the covers cached for one library. An id that isn't a
// plain file name would delete something else.
func (m *Manager) removeCovers(id string) {
	if m.env.CacheDir == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return
	}
	if err := os.RemoveAll(filepath.Join(m.env.CacheDir, "covers", id)); err != nil {
		log.Warnf("library %s: can't remove its covers: %v", id, err)
	}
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
	due := (failed || m.down[id] || m.unseenRefusalLocked(id, src)) && !m.checking[id] && time.Since(m.tried[id]) >= retryEvery
	m.mu.RUnlock()
	switch {
	case due && failed:
		m.retry(m.ctx, id)
	case due:
		m.spawn(func() { m.retry(m.ctx, id) })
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
		return nil, fmt.Errorf("library %s is not working: %w", id, err)
	}
	return nil, fmt.Errorf("library %s: %w", id, source.ErrNotFound)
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

// trackLookups bounds the lookups Tracks runs at once; a server answers
// each track with a request of its own.
const trackLookups = 8

// Tracks resolves refs to tracks, in order; the first failing ref's error
// wins. See Resolve.
func (m *Manager) Tracks(ctx context.Context, refs []source.Ref) ([]source.Track, error) {
	out, errs := m.Resolve(ctx, refs)
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Resolve looks every ref up, returning its track or its error at the same
// position. A list takes the tracks of a synced server from the index, the
// rows the list was browsed from, and asks the server only for those the
// index lacks; one track alone is read from the server. A track the server
// has dropped since the last sync fails when it is streamed. A remote track
// resolves from its cached copy, else its synced row, when its library can't
// answer.
func (m *Manager) Resolve(ctx context.Context, refs []source.Ref) ([]source.Track, []error) {
	out := make([]source.Track, len(refs))
	errs := make([]error, len(refs))
	done := make([]bool, len(refs))
	if len(refs) > 1 {
		m.resolveSynced(ctx, refs, out, done)
	}
	sem := make(chan struct{}, trackLookups)
	var wg sync.WaitGroup
	for i, ref := range refs {
		if done[i] {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i], errs[i] = m.track(ctx, ref)
		}()
	}
	wg.Wait()
	for i := range out {
		if errs[i] == nil && out[i].Library == "" {
			out[i].Library = refs[i].Library
		}
	}
	m.OverlayFavorites(ctx, out)
	return out, errs
}

// resolveSynced fills in the refs that the index of a synced library holds.
func (m *Manager) resolveSynced(ctx context.Context, refs []source.Ref, out []source.Track, done []bool) {
	ids := map[string][]string{}
	for _, r := range refs {
		ids[r.Library] = append(ids[r.Library], r.ID)
	}
	found := map[string]map[string]source.Track{}
	for lib, list := range ids {
		if !m.store.Synced(ctx, lib) {
			continue
		}
		// Using a broken library is what retries it.
		_, _ = m.Get(lib)
		// A server that is down has the cached copy's own snapshot come first.
		if _, reason := m.libraryReason(lib); reason.Code == CodeServerUnreachable {
			continue
		}
		tracks, err := m.store.TracksByID(ctx, lib, list)
		if err != nil {
			log.Warnf("library %s: read tracks: %v", lib, err)
			continue
		}
		found[lib] = tracks
	}
	for i, r := range refs {
		out[i], done[i] = found[r.Library][r.ID]
	}
}

func (m *Manager) track(ctx context.Context, ref source.Ref) (source.Track, error) {
	src, err := m.Get(ref.Library)
	if err == nil {
		m.mu.RLock()
		down := m.reasonLocked(ref.Library).Code == CodeServerUnreachable
		m.mu.RUnlock()
		// A server that swallows packets costs a whole timeout per lookup.
		if down && m.store.Synced(ctx, ref.Library) {
			if t, ok := m.storedTrack(ctx, ref); ok {
				return t, nil
			}
		}
		var t source.Track
		if t, err = src.Track(ctx, ref.ID); err == nil {
			return t, nil
		}
	}
	if !errors.Is(err, source.ErrNotFound) {
		if t, ok := m.storedTrack(ctx, ref); ok {
			return t, nil
		}
	}
	return source.Track{}, err
}

// storedTrack is a track as this device knows it: its cached copy, else its
// synced row.
func (m *Manager) storedTrack(ctx context.Context, ref source.Ref) (source.Track, bool) {
	if off := m.offline.Load(); off != nil {
		if snap, ok := (*off).Snapshot(ctx, ref); ok {
			return snap, true
		}
	}
	if m.store.Synced(ctx, ref.Library) {
		if t, err := m.store.Track(ctx, ref.Library, ref.ID); err == nil {
			return t.Track, true
		}
	}
	return source.Track{}, false
}

// Stream implements player.Resolver. A cached or prefetched copy wins over
// the server. A server track without a gain comes with an estimate, as long
// as a measurement can follow.
func (m *Manager) Stream(ctx context.Context, ref source.Ref) (player.Stream, error) {
	st, err := m.stream(ctx, ref)
	off := m.offline.Load()
	if err != nil || st.GainDB != nil || off == nil || !m.Server(ref.Library) {
		return st, err
	}
	if gain, ok := (*off).ProbedGain(ctx, ref); ok {
		st.GainDB = &gain
	} else if m.env.Meter.Available() {
		gain = (*off).TypicalGain(ctx, ref.Library)
		st.GuessDB = &gain
	}
	return st, nil
}

func (m *Manager) stream(ctx context.Context, ref source.Ref) (player.Stream, error) {
	if off := m.offline.Load(); off != nil {
		if st, ok := (*off).Cached(ctx, ref); ok {
			return st, nil
		}
		if st, ok := (*off).Buffered(ctx, ref); ok {
			return st, nil
		}
	}
	m.await(ctx, ref.Library)
	src, err := m.get(ref.Library)
	if err != nil {
		return player.Stream{}, err
	}
	var url string
	if ps, ok := src.(source.PlayableStream); ok && m.playableList() != nil {
		url, err = ps.StreamURLFor(ctx, ref.ID, m.playableList())
	} else {
		url, err = src.StreamURL(ctx, ref.ID)
	}
	if err != nil {
		return player.Stream{}, err
	}
	m.mu.Lock()
	delete(m.noticed, ref.Library)
	m.mu.Unlock()
	st := player.Stream{URL: url}
	if l, ok := src.(source.Loudness); ok {
		if gain, ok := l.LoudnessGain(ctx, ref.ID); ok {
			st.GainDB = &gain
		}
		st.Silence = l.Silence(ctx, ref.ID)
	}
	return st, nil
}

// StreamsDue implements player.DueTeller: each library hears of its own
// tracks, and of none once they are over.
func (m *Manager) StreamsDue(refs []source.Ref) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, src := range m.sources {
		d, ok := src.(source.DueStreams)
		if !ok {
			continue
		}
		var ids []string
		for _, ref := range refs {
			if ref.Library == id {
				ids = append(ids, ref.ID)
			}
		}
		d.StreamsDue(ids)
	}
}

// StreamFailure implements player.FailureTeller.
func (m *Manager) StreamFailure(ref source.Ref) error {
	src, err := m.get(ref.Library)
	if err != nil {
		return nil
	}
	if f, ok := src.(source.FailedStreams); ok {
		return f.StreamFailure(ref.ID)
	}
	return nil
}

// Gated says whether a library's service can refuse streams for a while, so
// that downloads from it are to be spaced out.
func (m *Manager) Gated(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.sources[id].(source.StreamGate)
	return ok
}

// Pacer spaces out all downloads from a library, whoever makes them.
func (m *Manager) Pacer(id string) *holdoff.Pacer {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pacers[id]
	if p == nil {
		p = &holdoff.Pacer{}
		m.pacers[id] = p
	}
	return p
}

// Turn runs ask in its turn among the downloads of a library that can refuse
// them, and starts the pause every after it. Other libraries need no turn.
func (m *Manager) Turn(ctx context.Context, id string, every time.Duration, ask func() error) error {
	if !m.Gated(id) {
		return ask()
	}
	p := m.Pacer(id)
	if err := p.Wait(ctx, every); err != nil {
		return err
	}
	err := ask()
	p.Done(every, err)
	return err
}

// StreamsWait is how long downloads from a library have to wait; see
// source.StreamGate.
func (m *Manager) StreamsWait(id string, ageRestricted bool) time.Duration {
	m.mu.RLock()
	src := m.sources[id]
	m.mu.RUnlock()
	if g, ok := src.(source.StreamGate); ok {
		return g.StreamsWait(ageRestricted)
	}
	return 0
}

// Probe implements player.Prober for server tracks.
func (m *Manager) Probe(ctx context.Context, ref source.Ref, done func(gain float64)) {
	off := m.offline.Load()
	if off == nil {
		return
	}
	// A local library measures its own files, from the whole file, and a
	// server source may already know the gain.
	if !m.Server(ref.Library) {
		return
	}
	src, err := m.Get(ref.Library)
	if err != nil {
		return
	}
	if l, ok := src.(source.Loudness); ok {
		if _, known := l.LoudnessGain(ctx, ref.ID); known {
			return
		}
	}
	m.spawn(func() {
		gain, err := (*off).Probe(ctx, ref)
		if err != nil {
			log.Debugf("loudness probe: %v", err)
			return
		}
		done(gain)
	})
}

// Unavailable says why a track can't play right now, or "" when it can.
func (m *Manager) Unavailable(ctx context.Context, ref source.Ref) Reason {
	if _, ok := m.builtin[ref.Library]; ok {
		return Reason{}
	}
	src, reason := m.libraryReason(ref.Library)
	if a, ok := src.(Availability); ok && reason.Code == "" {
		reason = a.TrackUnavailable(ctx, ref.ID)
	}
	if reason.Code == "" || m.hasCopy(ref) {
		return Reason{}
	}
	return reason
}

// libraryReason is why none of a library's tracks can play, if so, with the
// library's source.
func (m *Manager) libraryReason(id string) (source.Source, Reason) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src, built := m.sources[id]
	_, failed := m.errs[id]
	_, starting := m.starting[id]
	if !built && !failed && !starting {
		return nil, libraryOff
	}
	return src, m.reasonLocked(id)
}

// Refresh brings stored copies of tracks up to date: those the index holds
// are replaced by its rows, and each one without a reason yet says whether it
// can play. Each library is read once.
func (m *Manager) Refresh(ctx context.Context, tracks []source.Track) {
	ids := map[string][]string{}
	for _, t := range tracks {
		ids[t.Library] = append(ids[t.Library], t.ID)
	}
	type state struct {
		rows   map[string]source.Track
		src    source.Source
		reason Reason
	}
	libs := make(map[string]state, len(ids))
	for lib, list := range ids {
		rows, err := m.store.TracksByID(ctx, lib, list)
		if err != nil {
			log.Warnf("library %s: read tracks: %v", lib, err)
		}
		st := state{rows: rows}
		if _, builtin := m.builtin[lib]; !builtin {
			st.src, st.reason = m.libraryReason(lib)
		}
		libs[lib] = st
	}
	for i := range tracks {
		t := &tracks[i]
		st := libs[t.Library]
		row, indexed := st.rows[t.ID]
		if indexed {
			*t = row
		}
		if t.Unavailable != "" {
			continue
		}
		reason := st.reason
		// A row already says what its track's file does.
		if a, ok := st.src.(Availability); ok && reason.Code == "" && !indexed {
			reason = a.TrackUnavailable(ctx, t.ID)
		}
		if reason.Code != "" && !m.hasCopy(t.Ref()) {
			t.Unavailable, t.UnavailableCode = reason.Message, reason.Code
		}
	}
}

// Skip implements player.Availability: the queue passes over tracks that
// can't play, and the first one of each library says why.
func (m *Manager) Skip(ref source.Ref) bool {
	ctx := context.Background()
	reason := m.Unavailable(ctx, ref)
	if reason.Code == "" {
		m.mu.RLock()
		suspect := m.suspect[ref.Library]
		m.mu.RUnlock()
		// Quietly: the notice waits for the ping to confirm the server is down.
		return suspect && !m.hasCopy(ref)
	}
	m.mu.Lock()
	first := !m.noticed[ref.Library]
	m.noticed[ref.Library] = true
	m.mu.Unlock()
	if first {
		name := ref.Library
		if lib, err := m.library(context.Background(), ref.Library); err == nil {
			name = lib.Name
		}
		log.Warnf("skipping tracks from %s: %s", name, reason.Message)
		m.emit(player.TopicError, map[string]string{"message": fmt.Sprintf("skipping tracks from %s: %s", name, reason.Message),
			"library": ref.Library, "code": reason.Code})
	}
	return true
}

// streamHold is a library whose service refused a stream that was due. It ends
// with the refusal, which another network can bring about early, or at until
// where the service has no gate to ask.
type streamHold struct {
	gated bool
	until time.Time
	// looked is when the gate was last asked: the queue asks all the time.
	looked time.Time
}

const (
	// holdFor is how long a library is held that can't say it itself.
	holdFor = time.Minute
	// gateEvery is how often the gate of a held library is asked at most.
	gateEvery = time.Second
)

// StreamFailed implements player.StreamHolder.
func (m *Manager) StreamFailed(ref source.Ref, err error) bool {
	wait, isHeld := source.HeldFor(err)
	refused := source.ConnectionRefused(err)
	switch {
	case errors.Is(err, source.ErrAgeRestricted):
		return false // its own way was refused; other tracks go another one
	case !refused && !isHeld && !errors.Is(err, source.ErrRateLimited) && !errors.Is(err, source.ErrNoConnection):
		return false
	}
	now := time.Now()
	h := &streamHold{until: now.Add(max(wait, holdFor)), looked: now}
	h.gated = refused && m.StreamsWait(ref.Library, false) > 0
	m.mu.Lock()
	m.held[ref.Library] = h
	m.mu.Unlock()
	m.changes.Add(1)
	return true
}

// StreamWorked implements player.StreamHolder. A copy on this device says
// nothing about the service.
func (m *Manager) StreamWorked(ref source.Ref) bool {
	if m.hasCopy(ref) {
		return false
	}
	m.endHold(ref.Library, nil)
	return true
}

// endHold lets a library go, if h still is its hold or whatever it is when h is
// nil.
func (m *Manager) endHold(id string, h *streamHold) {
	m.mu.Lock()
	cur := m.held[id]
	ends := cur != nil && (h == nil || cur == h)
	if ends {
		delete(m.held, id)
	}
	m.mu.Unlock()
	if ends {
		m.changes.Add(1)
	}
}

// Held implements player.StreamHolder.
func (m *Manager) Held(ref source.Ref) bool { return m.holds(ref.Library) && !m.hasCopy(ref) }

// holds says whether a library is held, and ends a hold that is over.
func (m *Manager) holds(id string) bool {
	m.mu.Lock()
	h := m.held[id]
	if h == nil {
		m.mu.Unlock()
		return false
	}
	now := time.Now()
	ask := h.gated && now.Sub(h.looked) >= m.gateEvery
	if ask {
		h.looked = now
	}
	over := !h.gated && !now.Before(h.until)
	m.mu.Unlock()
	if ask {
		over = m.StreamsWait(id, false) <= 0
	}
	if over {
		m.endHold(id, h)
	}
	return !over
}

// Stamp implements player.StreamHolder.
func (m *Manager) Stamp() uint64 {
	m.mu.RLock()
	ids := slices.Collect(maps.Keys(m.held))
	m.mu.RUnlock()
	for _, id := range ids {
		m.holds(id)
	}
	n := m.changes.Load()
	if off := m.offline.Load(); off != nil {
		n += (*off).Changes() // both only grow
	}
	return n
}

// copies remembers which tracks have a copy on this device, until one comes or
// goes.
type copies struct {
	mu    sync.Mutex
	stamp uint64
	has   map[source.Ref]bool
}

// maxCopies bounds it; a longer queue asks the index again.
const maxCopies = 50000

// hasCopy says whether a track has a copy on this device, without noting a
// use, for the many tracks of a queue or a playlist.
func (m *Manager) hasCopy(ref source.Ref) bool {
	p := m.offline.Load()
	if p == nil {
		return false
	}
	off := *p
	stamp := off.Changes()
	m.copies.mu.Lock()
	if m.copies.has == nil || m.copies.stamp != stamp || len(m.copies.has) >= maxCopies {
		m.copies.stamp, m.copies.has = stamp, map[source.Ref]bool{}
	}
	has, known := m.copies.has[ref]
	m.copies.mu.Unlock()
	if known {
		return has
	}
	ctx := context.Background()
	if has, _ = off.Has(ctx, ref); !has {
		_, has = off.Buffered(ctx, ref)
	}
	m.copies.mu.Lock()
	if m.copies.stamp == stamp {
		m.copies.has[ref] = has
	}
	m.copies.mu.Unlock()
	return has
}

// Failed implements player.Availability. A server whose track didn't load
// is pinged at once instead of at the next network change, so a server that
// went down has its tracks skipped instead of failing one by one.
func (m *Manager) Failed(ref source.Ref, recheck func()) {
	src, err := m.get(ref.Library)
	if _, server := src.(source.Pinger); err != nil || !server {
		return
	}
	m.mu.Lock()
	pending := m.suspect[ref.Library]
	m.suspect[ref.Library] = true
	m.mu.Unlock()
	m.changes.Add(1)
	if pending {
		return
	}
	m.spawn(func() {
		m.retry(m.ctx, ref.Library)
		m.mu.Lock()
		delete(m.suspect, ref.Library)
		m.mu.Unlock()
		m.changes.Add(1)
		recheck()
	})
}

const maxDelta = 1000

// SetPublish connects the manager to the event bus: library status changes
// and index changes from the folder watcher are published from then on.
func (m *Manager) SetPublish(publish func(topic string, data any)) {
	m.publish.Store(&publish)
	m.store.OnChange(func(libID string, d *Delta) {
		m.changes.Add(1)
		ev := map[string]any{"type": "indexChanged", "library": libID}
		// Past maxDelta ids the client reloads anyway.
		if d != nil && len(d.Added)+len(d.Changed)+len(d.Removed) <= maxDelta {
			ev["added"], ev["changed"], ev["removed"] = d.Added, d.Changed, d.Removed
		}
		m.emit(TopicLibraries, ev)
		m.PublishChanges(context.Background())
	})
}

// SetPlayable says which containers (file extensions) the player plays;
// nil plays everything. Local files in other formats can't play then, and
// servers are asked for these formats.
func (m *Manager) SetPlayable(containers []string) {
	m.playable.Store(&containers)
	m.store.SetPlayable(containers)
	m.changes.Add(1)
	m.mu.Lock()
	var ids []string
	for id, src := range m.sources {
		if _, ok := src.(Availability); ok {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.emit(TopicLibraries, map[string]any{"type": "indexChanged", "library": id})
	}
}

func (m *Manager) playableList() []string {
	if p := m.playable.Load(); p != nil {
		return *p
	}
	return nil
}

// SetOffline makes cached copies of remote tracks playable.
func (m *Manager) SetOffline(o Offline) { m.offline.Store(&o) }

// AudioFile is a track's audio on this device, if it has any: a local
// library's file, or a server track's cached or prefetched copy.
func (m *Manager) AudioFile(ctx context.Context, ref source.Ref) (string, bool) {
	src, err := m.Get(ref.Library)
	if err != nil {
		return "", false
	}
	if _, remote := src.(source.Pinger); !remote {
		path, err := src.StreamURL(ctx, ref.ID)
		return path, err == nil && filepath.IsAbs(path)
	}
	off := m.offline.Load()
	if off == nil {
		return "", false
	}
	st, ok := (*off).Cached(ctx, ref)
	if !ok {
		st, ok = (*off).Buffered(ctx, ref)
	}
	return st.URL, ok && filepath.IsAbs(st.URL)
}

// HasCopy says whether a server track has a cached copy. known is false when
// the cache is not open or can't answer, and the library is never asked.
func (m *Manager) HasCopy(ctx context.Context, ref source.Ref) (has, known bool) {
	off := m.offline.Load()
	if off == nil {
		return false, false
	}
	return (*off).Has(ctx, ref)
}

const TopicLibraries = "libraries"

func (m *Manager) emit(topic string, data any) {
	if p := m.publish.Load(); p != nil {
		(*p)(topic, data)
	}
}

// PublishChanges sends libraries {type: changed} when any library's status,
// capabilities or notices differ from what was last published.
func (m *Manager) PublishChanges(ctx context.Context) {
	infos, err := m.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("libraries: can't list them to publish changes: %v", err)
		}
		return
	}
	now := make(map[string]string, len(infos))
	for _, info := range infos {
		fav := ""
		if info.SyncFavorites != nil {
			fav = fmt.Sprint(*info.SyncFavorites)
		}
		hide := ""
		if info.HideAI != nil {
			hide = fmt.Sprint(*info.HideAI)
		}
		now[info.ID] = fmt.Sprint(info.Enabled, info.Available, info.Error, info.Capabilities, info.Notices, info.Synced, fav, hide)
	}
	m.mu.Lock()
	changed := len(now) != len(m.reported)
	for id, st := range now {
		if m.reported[id] != st {
			changed = true
			delete(m.noticed, id)
		}
	}
	m.reported = now
	m.mu.Unlock()
	if changed {
		m.changes.Add(1)
	}
	if changed {
		m.emit(TopicLibraries, map[string]any{"type": "changed"})
	}
}

// watchCaps publishes capability changes a little after requests, since a
// server reveals what it supports while answering them.
func (m *Manager) watchCaps() {
	if m.publish.Load() == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.capsTimer == nil {
		m.capsTimer = time.AfterFunc(capsDelay, func() { m.spawn(func() { m.PublishChanges(m.ctx) }) })
		return
	}
	m.capsTimer.Reset(capsDelay)
}

// Recheck retries every enabled library that failed to build and pings
// every server, then publishes what changed. It runs at startup and when
// the network changes.
func (m *Manager) Recheck(ctx context.Context) { m.recheck(ctx, false) }

// RecheckNetwork is Recheck after a network change: a library whose server
// refused its password stays as it is, since asking again would be one more
// failed sign-in per change. Startup and Retry ask again.
func (m *Manager) RecheckNetwork(ctx context.Context) { m.recheck(ctx, true) }

func (m *Manager) recheck(ctx context.Context, network bool) {
	libs, err := m.store.Libraries(ctx)
	if err != nil {
		log.Warnf("libraries: can't read them to recheck: %v", err)
		return
	}
	var wg sync.WaitGroup
	for _, lib := range libs {
		m.mu.RLock()
		skip := network && m.refused[lib.ID] && lib.Config["auth"] != authQuickConnect
		m.mu.RUnlock()
		if lib.Enabled && !skip {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m.check(ctx, lib)
			}()
		}
	}
	wg.Wait()
	m.PublishChanges(ctx)
}

// Retry checks one library again now, as when the user opens it.
func (m *Manager) Retry(ctx context.Context, id string) (Info, error) {
	m.retry(ctx, id)
	infos, err := m.List(ctx)
	if err != nil {
		return Info{}, err
	}
	for _, info := range infos {
		if info.ID == id {
			return info, nil
		}
	}
	return Info{}, fmt.Errorf("library %s: %w", id, source.ErrNotFound)
}

func (m *Manager) retry(ctx context.Context, id string) {
	lib, err := m.library(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("library %s: can't retry: %v", id, err)
		}
		return
	}
	if !lib.Enabled {
		return
	}
	m.check(ctx, lib)
	m.PublishChanges(ctx)
}

// check rebuilds a library that failed to build and pings its server.
func (m *Manager) check(ctx context.Context, lib source.Library) {
	m.await(ctx, lib.ID)
	m.mu.Lock()
	if m.checking[lib.ID] {
		m.mu.Unlock()
		return
	}
	m.checking[lib.ID] = true
	_, failed := m.errs[lib.ID]
	src, built := m.sources[lib.ID]
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.checking, lib.ID)
		m.mu.Unlock()
	}()
	if failed || !built {
		m.build(lib)
		m.mu.RLock()
		src, built = m.sources[lib.ID]
		m.mu.RUnlock()
	}
	p, ok := src.(source.Pinger)
	if !built || !ok {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	srv, err := p.Ping(pctx)
	if errors.Is(err, source.ErrSignInRefused) {
		if renewed, ok := m.renewSession(ctx, lib, src); ok {
			src, srv, err = renewed.src, renewed.srv, renewed.err
		}
	}
	defer m.changes.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tried[lib.ID] = time.Now()
	if m.sources[lib.ID] != src {
		return
	}
	back := m.down[lib.ID]
	delete(m.down, lib.ID)
	if errors.Is(err, source.ErrRateLimited) {
		// It is there, but whether the sign-in holds is as open as before.
		log.Infof("library %s: %v", lib.Name, err)
		return
	}
	delete(m.refused, lib.ID)
	if err != nil {
		log.Infof("library %s is unavailable: %v", lib.Name, err)
		if errors.Is(err, source.ErrSignInRefused) {
			m.refused[lib.ID] = true
			return
		}
		m.down[lib.ID] = true
		return
	}
	m.servers[lib.ID] = srv
	m.spawn(func() { m.catalogCheck(lib.ID, src, back) })
}

// SetEnabled turns a library on or off. A library that is off has no
// source: no watcher, no requests, nothing cached for it.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) error {
	m.await(ctx, id)
	if !enabled {
		m.stopWalk(ctx, id)
	}
	m.cfgMu.Lock()
	err := m.store.SetEnabled(ctx, id, enabled)
	m.cfgMu.Unlock()
	if err != nil {
		return err
	}
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	m.build(lib)
	if enabled {
		m.check(ctx, lib)
		if m.IndexOutdated(ctx, id) {
			m.kick(id)
		}
	}
	m.PublishChanges(ctx)
	return nil
}

// Update renames a library and changes its config keys and secrets, then
// rebuilds it. A nil config value removes the key.
func (m *Manager) Update(ctx context.Context, id, name string, config map[string]any, secrets map[string]string) (source.Library, error) {
	// Switching it needs the clear and reset that only SetOptions does.
	if _, ok := config[source.ConfigSyncFavorites]; ok {
		return source.Library{}, errors.New("sync favorites is changed with the library's options")
	}
	if _, ok := config[source.ConfigHideAI]; ok {
		return source.Library{}, errors.New("hiding AI-generated music is changed with the library's options")
	}
	m.await(ctx, id)
	lib, err := m.library(ctx, id)
	if err != nil {
		return lib, err
	}
	if name = source.Clean(name); name != "" {
		lib.Name = name
	}
	if lib.Config == nil {
		lib.Config = map[string]any{}
	}
	before := maps.Clone(lib.Config)
	oldURL, _ := lib.Config["url"].(string)
	oldAuth, _ := lib.Config["auth"].(string)
	oldUser, _ := lib.Config["username"].(string)
	applyConfig(lib.Config, config)
	if err := m.checkConflicts(ctx, id, lib.Name, before, lib.Config); err != nil {
		return lib, err
	}
	// The stored password must not follow the library to another server. One
	// given empty counts: an account may have none.
	_, given := secrets["password"]
	_, newToken := secrets["token"]
	if newAuth, _ := lib.Config["auth"].(string); !newToken && oldAuth != authQuickConnect && newAuth == authQuickConnect {
		return lib, errNoQuickConnectSession
	}
	if newURL, _ := lib.Config["url"].(string); otherHost(oldURL, newURL) && !given && !newToken {
		if auth, _ := lib.Config["auth"].(string); auth == authQuickConnect {
			return lib, errors.New("a new server address needs a new Quick Connect sign-in")
		}
		return lib, errors.New("a new server address needs the password again")
	}
	// Built with the new values first, so a bad edit changes nothing.
	probe, err := m.registry.Build(lib, source.Env{Secrets: overlay{m.env.Secrets, secrets}, CacheDir: m.env.CacheDir,
		Version: m.env.Version, Metered: m.env.Metered})
	if err != nil {
		return lib, err
	}
	ic, _ := probe.(source.IndexConfig)
	reindex := ic != nil && ic.IndexChanged(before, lib.Config)
	_ = probe.Close()
	_, catalog := probe.(source.CatalogSync)
	newURL, _ := lib.Config["url"].(string)
	newUser, _ := lib.Config["username"].(string)
	// A library that had no account has nothing of another account to forget.
	wasAnonymous, _ := before[source.ConfigAnonymous].(bool)
	otherAccount := !wasAnonymous && !strings.EqualFold(oldUser, newUser)
	if p, ok := probe.(source.AccountPicker); ok && !wasAnonymous && !p.SameAccount(before, lib.Config) {
		otherAccount = true
	}
	forget := catalog && (otherServer(oldURL, newURL) || otherAccount)
	for k, v := range secrets {
		if err := m.env.Secrets.Set(id, k, v); err != nil {
			return lib, fmt.Errorf("store %s: %w", k, err)
		}
	}
	keepHearts := !otherServer(oldURL, newURL) && !m.SyncFavorites(id)
	// The mark goes with the new config, so a restart before the clear still
	// clears, and a config that isn't stored leaves no mark.
	var markForget *bool
	if forget {
		markForget = &keepHearts
	}
	// The first bump comes before the write: a scan that ends from here on
	// doesn't mark the library scanned over the reset. The second, after the
	// build, covers a scan that registered before the new source was in. A
	// failed write leaves one spurious rescan, never a lost one.
	if reindex {
		m.mu.Lock()
		m.indexGen[id]++
		m.mu.Unlock()
	}
	// A config the index follows also resets the last scan, so a restart or
	// turning the library on before its rescan still scans.
	// The probe may have waited long on the keyring, so the changes go onto
	// the library as it is now: an option set meanwhile stays.
	m.cfgMu.Lock()
	fresh, err := m.library(ctx, id)
	if err == nil {
		if name != "" {
			fresh.Name = name
		}
		if fresh.Config == nil {
			fresh.Config = map[string]any{}
		}
		applyConfig(fresh.Config, config)
		lib = fresh
		if reindex && markForget == nil {
			err = m.store.UpdateLibraryIndexed(ctx, lib)
		} else {
			err = m.store.UpdateLibraryAccount(ctx, lib, markForget)
		}
	}
	m.cfgMu.Unlock()
	if err != nil {
		return lib, err
	}
	// Cached copies are named by the old server's ids; a new account on the
	// same server keeps them.
	if off := m.offline.Load(); off != nil && otherServer(oldURL, newURL) {
		if err := (*off).Clear(ctx, id); err != nil {
			log.Warnf("library %s: can't forget the old server's downloads: %v", lib.Name, err)
		}
	}
	// A library that signs in with a code keeps no password.
	if auth, _ := lib.Config["auth"].(string); auth == authQuickConnect {
		if kd, ok := m.env.Secrets.(source.KeyDeleter); ok {
			if err := kd.DeleteKey(id, "password"); err != nil {
				log.Warnf("library %s: can't remove its old password: %v", lib.Name, err)
			}
		}
	}
	if forget {
		// Before the build, so nothing queued for the old account goes out
		// through the new one's source, and no walk starts until the clear.
		m.mu.Lock()
		m.accounts[id]++
		m.forgetting[id] = keepHearts
		delete(m.checked, id)
		delete(m.nextWalk, id)
		m.mu.Unlock()
		if run := m.catalog.Load(); run != nil && run.hooks.DropPending != nil {
			run.hooks.DropPending(id)
		}
	}
	m.build(lib)
	if reindex {
		m.mu.Lock()
		m.indexGen[id]++
		m.mu.Unlock()
		if lib.Enabled {
			m.kick(id)
		}
	}
	// The account did change; a clear that failed is retried by the next
	// catalog check, and after a restart.
	if forget {
		_ = m.forgetAccount(ctx, lib)
	}
	m.check(ctx, lib)
	m.sessionAccepted(id, secrets)
	m.PublishChanges(ctx)
	return lib, nil
}

// applyConfig writes changes into config; a nil value removes its key.
func applyConfig(config, changes map[string]any) {
	for k, v := range changes {
		if v == nil {
			delete(config, k)
			continue
		}
		config[k] = v
	}
}

// editConfig changes keys of a library's stored config, keeping the others.
func (m *Manager) editConfig(ctx context.Context, id string, changes map[string]any) (source.Library, error) {
	m.cfgMu.Lock()
	defer m.cfgMu.Unlock()
	lib, err := m.library(ctx, id)
	if err != nil {
		return lib, err
	}
	if lib.Config == nil {
		lib.Config = map[string]any{}
	}
	applyConfig(lib.Config, changes)
	return lib, m.store.UpdateLibrary(ctx, lib)
}

// forgetTimeout bounds clearing an old account's rows, which goes on when
// the request that changed the account gives up.
const forgetTimeout = time.Minute

// errAccountChanging refuses a walk while an old account's rows are cleared.
var errAccountChanging = errors.New("its account is changing")

// forgetAccount clears the rows a library read from its old account or
// server, once its walk stopped. A failure leaves it for the next catalog
// check, which tries again before anything else.
func (m *Manager) forgetAccount(ctx context.Context, lib source.Library) error {
	m.mu.RLock()
	keepHearts, pending := m.forgetting[lib.ID]
	m.mu.RUnlock()
	if !pending {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	m.stopWalk(ctx, lib.ID)
	err := m.awaitScan(ctx, lib.ID)
	if err == nil {
		m.optMu.Lock()
		err = m.store.ClearCatalog(ctx, lib.ID, keepHearts)
		if err == nil {
			m.mu.Lock()
			delete(m.forgetting, lib.ID)
			m.mu.Unlock()
		}
		m.optMu.Unlock()
	}
	if err != nil {
		log.Warnf("library %s: can't forget the old account's catalog: %v", lib.Name, err)
		return err
	}
	m.emit(TopicLibraries, map[string]any{"type": "accountChanged", "library": lib.ID})
	return nil
}

// awaitScan waits until no scan of the library runs; a walk that was about
// to register when stopWalk looked ends with the scan.
func (m *Manager) awaitScan(ctx context.Context, id string) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.RLock()
		busy := m.scanning[id]
		m.mu.RUnlock()
		if !busy {
			return nil
		}
		m.stopWalk(ctx, id)
		select {
		case <-ctx.Done():
			return fmt.Errorf("the old account's sync didn't stop: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// account is the count of a library's account changes, to tell whether one
// came while something was read.
func (m *Manager) account(id string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.accounts[id]
}

func otherHost(a, b string) bool {
	ua, erra := url.Parse(a)
	ub, errb := url.Parse(b)
	if erra != nil || errb != nil {
		return a != b
	}
	return !strings.EqualFold(ua.Hostname(), ub.Hostname()) || explicitPort(ua) != explicitPort(ub)
}

// explicitPort is the URL's port, empty when it only spells out the scheme's
// default: http://h and http://h:80 are one server, and so are http://h and
// https://h.
func explicitPort(u *url.URL) string {
	port := u.Port()
	if strings.EqualFold(u.Scheme, "http") && port == "80" || strings.EqualFold(u.Scheme, "https") && port == "443" {
		return ""
	}
	return port
}

// otherServer is otherHost for what a server holds: two servers can share a
// host under different paths. The scheme isn't compared, so moving to https
// keeps a catalog.
func otherServer(a, b string) bool {
	return otherHost(a, b) || serverPath(a) != serverPath(b)
}

func serverPath(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.Path, "/")
}

// Test builds a library that isn't stored and pings its server, for
// "Test connection" before adding. Nothing reaches the keyring or the index.
func (m *Manager) Test(ctx context.Context, kind string, config map[string]any, secrets map[string]string) (source.ServerInfo, error) {
	src, done, err := m.buildUnstored(kind, config, secrets)
	if err != nil {
		return source.ServerInfo{}, err
	}
	defer done()
	p, ok := src.(source.Pinger)
	if !ok {
		return source.ServerInfo{}, fmt.Errorf("a %s library has no server to test", kind)
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	info, err := p.Ping(pctx)
	if err != nil {
		log.Infof("test %s server: %v", kind, err)
		return info, testFailure(err)
	}
	return info, nil
}

// Accounts lists the accounts a session holds, for a library that isn't
// stored yet. config picks the account marked as current.
func (m *Manager) Accounts(ctx context.Context, kind string, config map[string]any, secrets map[string]string) ([]source.AccountChoice, error) {
	src, done, err := m.buildUnstored(kind, config, secrets)
	if err != nil {
		return nil, err
	}
	defer done()
	p, ok := src.(source.AccountPicker)
	if !ok {
		return nil, Reason{Code: CodeNoAccounts, Message: fmt.Sprintf("a %s library has no accounts to choose from", kind)}
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	list, err := p.Accounts(pctx)
	if err != nil {
		log.Infof("list %s accounts: %v", kind, err)
		return nil, testFailure(err)
	}
	return list, nil
}

// buildUnstored builds a source that has no library behind it; done removes its scratch directory.
func (m *Manager) buildUnstored(kind string, config map[string]any, secrets map[string]string) (source.Source, func(), error) {
	if _, ok := m.registry[kind]; !ok {
		return nil, nil, fmt.Errorf("unknown library kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	dir, err := os.MkdirTemp("", "dmusic-test-")
	if err != nil {
		return nil, nil, err
	}
	lib := source.Library{ID: "test-" + source.NewID(), Kind: kind, Name: "test", Enabled: true, Config: config}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, secrets}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		_ = os.RemoveAll(dir)
		log.Infof("test %s server: %v", kind, err)
		return nil, nil, testFailure(err)
	}
	return src, func() { _ = src.Close(); _ = os.RemoveAll(dir) }, nil
}

// AddressProbe is what ProbeAddress learned, with the address that answered
// when the one given had no scheme.
type AddressProbe struct {
	source.ProbeResult
	URL string `json:"url,omitempty"`
}

// ProbeAddress checks a server address before any sign-in exists. The placeholder
// user only satisfies the factories; Probe never sends it.
func (m *Manager) ProbeAddress(ctx context.Context, kind, addr string) (AddressProbe, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" || strings.Contains(addr, "://") {
		res, err := m.probeAddress(ctx, kind, addr)
		return AddressProbe{ProbeResult: res}, err
	}
	// Servers print their address without a scheme ("192.168.1.10:4533").
	secure, plain := "https://"+addr, "http://"+addr
	res, err := m.probeAddress(ctx, kind, secure)
	if err == nil {
		return AddressProbe{ProbeResult: res, URL: secure}, nil
	}
	res2, err2 := m.probeAddress(ctx, kind, plain)
	if err2 == nil || !reachedServer(err) && reachedServer(err2) {
		return AddressProbe{ProbeResult: res2, URL: plain}, err2
	}
	return AddressProbe{ProbeResult: res, URL: secure}, err
}

// reachedServer says whether a failed probe got an answer from a server, so
// its error says more than one that never connected.
func reachedServer(err error) bool {
	var r Reason
	return errors.As(err, &r) && r.Code != CodeServerUnreachable && r.Code != CodeTestFailed
}

func (m *Manager) probeAddress(ctx context.Context, kind, addr string) (source.ProbeResult, error) {
	if _, ok := m.registry[kind]; !ok {
		return source.ProbeResult{}, fmt.Errorf("unknown library kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	dir, err := os.MkdirTemp("", "dmusic-probe-")
	if err != nil {
		return source.ProbeResult{}, err
	}
	defer os.RemoveAll(dir)
	lib := source.Library{ID: "probe-" + source.NewID(), Kind: kind, Name: "probe", Enabled: true,
		Config: map[string]any{"url": addr, "username": "probe"}}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, map[string]string{"password": ""}}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		return source.ProbeResult{}, testFailure(err)
	}
	defer src.Close()
	p, ok := src.(source.Prober)
	if !ok {
		return source.ProbeResult{}, fmt.Errorf("a %s library has no server to check", kind)
	}
	res, err := p.Probe(ctx)
	if errors.Is(err, source.ErrNotRecognized) {
		return res, Reason{CodeNotRecognized, "That address isn't a server of this type"}
	}
	if err != nil {
		return res, testFailure(err)
	}
	return res, nil
}

// overlay serves the given secrets first and keeps writes in memory, so a
// trial build never touches the keyring.
type overlay struct {
	base source.Secrets
	vals map[string]string
}

func (o overlay) Get(lib, key string) (string, error) {
	if v, ok := o.vals[key]; ok {
		return v, nil
	}
	if o.base == nil {
		return "", fmt.Errorf("no %s given: %w", key, source.ErrNoSecret)
	}
	return o.base.Get(lib, key)
}

func (o overlay) Set(_, key, value string) error {
	if o.vals != nil {
		o.vals[key] = value
	}
	return nil
}

func (o overlay) Delete(string) error { return nil }

// SetConfig changes one key of a library's config without rebuilding it.
func (m *Manager) SetConfig(ctx context.Context, id, key string, value any) error {
	_, err := m.editConfig(ctx, id, map[string]any{key: value})
	return err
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
	return nil, fmt.Errorf("no working library named %q", key)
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

// Shuffle is what `dmusic shuffle` plays: either a fixed list (favorites,
// a playlist), shuffled whole, or a feed that draws over whole libraries as
// the queue runs.
type Shuffle struct {
	Tracks []source.Track
	Feed   player.Feed
	Origin player.Origin
}

// catalogTracks lets a library whose catalog is synced into the store, and
// that has no random batches of its own, take part in a shuffle.
type catalogTracks struct {
	store *Store
	id    string
}

func (c catalogTracks) TrackCount(ctx context.Context) (int, error) {
	return c.store.TrackCount(ctx, c.id)
}

func (c catalogTracks) RandomTracks(ctx context.Context, n int) ([]source.Track, error) {
	return c.store.RandomTracks(ctx, c.id, n)
}

// available says whether a library is on and can deliver right now: not
// down, signed out or failing to build.
func (m *Manager) available(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reasonLocked(id).Code == ""
}

// randomOf is where a shuffle over src's whole library draws from: the source
// itself, or the stored rows of a synced catalog. False when neither exists,
// as for a library without an account, one not synced yet, or one that is
// down or signed out (its tracks wouldn't play).
func (m *Manager) randomOf(ctx context.Context, src source.Source) (source.RandomTracks, bool) {
	if r, ok := src.(source.RandomTracks); ok {
		return r, true
	}
	id := src.Library().ID
	if !m.store.Synced(ctx, id) || !m.available(id) {
		return nil, false
	}
	if n, err := m.store.TrackCount(ctx, id); err != nil || n == 0 {
		return nil, false
	}
	return catalogTracks{m.store, id}, true
}

// pools turns libraries into weighted pools for the shuffler. Counting a
// server can take a request, so this runs outside the player loop.
func (m *Manager) pools(ctx context.Context, srcs []source.Source) []shuffle.Pool {
	var out []shuffle.Pool
	for _, src := range srcs {
		r, ok := m.randomOf(ctx, src)
		if !ok {
			continue
		}
		n, err := r.TrackCount(ctx)
		if err != nil {
			log.Warnf("track count of %s: %v", src.Library().Name, err)
			continue
		}
		out = append(out, shuffle.Pool{Library: src.Library().ID, Name: src.Library().Name, Total: n, Fetch: r.RandomTracks})
	}
	return out
}

func newShuffler(p []shuffle.Pool) *shuffle.Shuffler {
	return shuffle.New(p, mathrand.New(mathrand.NewPCG(mathrand.Uint64(), mathrand.Uint64())))
}

// ShuffleSource resolves `dmusic shuffle`: every library's tracks, all
// favorites, one library, or one server playlist by name.
func (m *Manager) ShuffleSource(ctx context.Context, from, name string) (Shuffle, error) {
	return m.shuffleSource(ctx, from, name)
}

func (m *Manager) shuffleSource(ctx context.Context, from, name string) (Shuffle, error) {
	switch from {
	case "tracks":
		srcs, err := m.Working(ctx)
		if err != nil {
			return Shuffle{}, err
		}
		return Shuffle{Feed: newShuffler(m.pools(ctx, srcs)), Origin: player.Origin{Kind: "tracks", Name: "All tracks"}}, nil
	case "favorites":
		// Favorites are listed in full, so shuffling their union is already
		// uniform over all of them.
		f, err := m.Favorites(ctx)
		return Shuffle{Tracks: f.Tracks, Origin: player.Origin{Kind: "favorites", Name: "Favorites"}}, err
	case "library":
		src, err := m.Find(ctx, name)
		if err != nil {
			return Shuffle{}, err
		}
		if _, ok := m.randomOf(ctx, src); !ok {
			return Shuffle{}, fmt.Errorf("library %s can't be shuffled as a whole", src.Library().Name)
		}
		lib := src.Library()
		return Shuffle{Feed: newShuffler(m.pools(ctx, []source.Source{src})),
			Origin: player.Origin{Kind: "library", Library: lib.ID, ID: lib.ID, Name: lib.Name}}, nil
	case "playlist":
		srcs, err := m.Working(ctx)
		if err != nil {
			return Shuffle{}, err
		}
		for _, src := range srcs {
			pls, ok := src.(source.Playlists)
			if !ok {
				continue
			}
			list, err := pls.Playlists(ctx)
			if err != nil {
				continue
			}
			for _, pl := range list {
				if strings.EqualFold(pl.Name, name) || pl.ID == name {
					full, err := pls.Playlist(ctx, pl.ID)
					return Shuffle{Tracks: full.Tracks, Origin: player.Origin{Kind: "playlist", Library: pl.Library, ID: pl.ID, Name: pl.Name}}, err
				}
			}
		}
		return Shuffle{}, fmt.Errorf("no playlist named %q", name)
	}
	return Shuffle{}, fmt.Errorf("shuffle what? tracks, favorites, library NAME or playlist NAME")
}

// PickSource is ShuffleSource over albums when albums is set: a shuffle over
// whole libraries then plays each album whole, in track order, and the origin
// says so for the queue.
func (m *Manager) PickSource(ctx context.Context, from, name string, albums bool) (Shuffle, error) {
	sh, err := m.shuffleSource(ctx, from, name)
	if err != nil || !albums {
		return sh, err
	}
	sh.Origin.Albums = true
	if sh.Feed == nil {
		return sh, nil
	}
	sh.Feed = shuffle.ByAlbum(sh.Feed, func(ctx context.Context, t source.Track) ([]source.Track, error) {
		b, err := m.Browser(ctx, t.Library)
		if err != nil {
			return nil, err
		}
		album, err := b.Album(ctx, t.AlbumID)
		return album.Tracks, err
	})
	return sh, nil
}

// ErrScanning refuses a scan of a library that is already scanning.
var ErrScanning = errors.New("already scanning")

// CanScan says why a library can't be scanned or synced; nil when it can.
func (m *Manager) CanScan(id string) error {
	src, err := m.Get(id)
	if err != nil {
		return err
	}
	if !scannable(src) {
		return fmt.Errorf("library %s does not support scanning", id)
	}
	return nil
}

// Answers says whether the server of a library answers at all.
func (m *Manager) Answers(ctx context.Context, id string) bool {
	src, err := m.get(id)
	if err != nil {
		return false
	}
	p, ok := src.(source.Pinger)
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, source.ProbeTimeout)
	defer cancel()
	_, err = p.Ping(ctx)
	return err == nil
}

// TurnIn is how long a call of Turn would wait.
func (m *Manager) TurnIn(id string) time.Duration {
	if !m.Gated(id) {
		return 0
	}
	return m.Pacer(id).In()
}

// NeverSyncs says whether a working remote library has nothing to sync, so that
// no sync ever brings news of it. It waits for a library that is being opened,
// and leaves a broken one alone.
func (m *Manager) NeverSyncs(id string) bool {
	m.await(m.ctx, id)
	src, err := m.get(id)
	if err != nil {
		return false
	}
	_, remote := src.(source.Pinger)
	return remote && !scannable(src)
}

func scannable(src source.Source) bool {
	_, scanner := src.(source.Scanner)
	_, catalog := src.(source.CatalogSync)
	return scanner || catalog
}

// Scan rescans a library or reads its server's catalog; a second scan of the
// same library is refused while one runs.
func (m *Manager) Scan(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncAsked, ClearPending{}, progress)
}

// ScanConfirmed is Scan after the user confirmed what a *ClearPending said:
// a server that lists no tracks, or far fewer, empties the app's copy, as far
// as told. If the server lists less by now, it returns the new *ClearPending.
func (m *Manager) ScanConfirmed(ctx context.Context, id string, told ClearPending, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncConfirmed, told, progress)
}

// Sync is Scan when nobody asked for it: a server that lists under half of
// what is stored keeps its rows, since nobody is there to judge the list.
func (m *Manager) Sync(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
	return m.scan(ctx, id, syncAuto, ClearPending{}, progress)
}

func (m *Manager) scan(ctx context.Context, id string, mode scanMode, told ClearPending, progress func(done, total int)) (stats source.ScanStats, err error) {
	src, err := m.Get(id)
	if err != nil {
		return source.ScanStats{}, err
	}
	if !scannable(src) {
		return source.ScanStats{}, fmt.Errorf("library %s can't be scanned", id)
	}
	// Callers run scans on their own goroutines; Close still cancels and waits for them.
	m.workMu.Lock()
	if m.ctx.Err() != nil {
		m.workMu.Unlock()
		return source.ScanStats{}, fmt.Errorf("library %s: libraries are closing", id)
	}
	m.work.Add(1)
	m.workMu.Unlock()
	defer m.work.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.ctx, cancel)()
	m.mu.Lock()
	if m.scanning[id] {
		m.mu.Unlock()
		return source.ScanStats{}, fmt.Errorf("library %s: %w", id, ErrScanning)
	}
	if _, changing := m.forgetting[id]; changing {
		m.mu.Unlock()
		return source.ScanStats{}, fmt.Errorf("library %s: %w", id, errAccountChanging)
	}
	// An update may have rebuilt the library since Get.
	if cur, ok := m.sources[id]; ok {
		src = cur
	}
	m.scanning[id] = true
	gen := m.indexGen[id]
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.scanning, id)
		m.mu.Unlock()
		// The config moved while this scan read the old one, failed or not.
		// A plain failure doesn't, so it doesn't loop.
		if m.indexMoved(id, gen) {
			_ = m.store.ClearScanned(context.WithoutCancel(ctx), id)
			m.kick(id)
		}
	}()
	// Deferred last, so it compares before the next scan can start.
	changes := m.watchChanges(ctx, id)
	defer func() {
		if changed := changes(ctx, src, err); err == nil {
			stats.Changed = changed
		}
	}()
	if cs, ok := src.(source.CatalogSync); ok {
		stats, err := m.runWalk(ctx, id, src, cs, mode, told, progress)
		switch {
		case errors.Is(err, source.ErrSignInRefused):
			// The ping makes it a refused library, which nothing asks again.
			m.retry(ctx, id)
		case err != nil && testFailure(err).Code == CodeServerUnreachable:
			// The ping marks it down, so it shows as unreachable with Try again.
			m.retry(ctx, id)
			m.mu.RLock()
			down := m.down[id]
			m.mu.RUnlock()
			if down {
				err = fmt.Errorf("%w: %w", unreachable, err)
			}
		}
		return stats, err
	}
	stats, err = src.(source.Scanner).Scan(ctx, progress)
	if err == nil && !m.indexMoved(id, gen) {
		err = m.store.SetScanned(ctx, id)
	}
	return stats, err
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
