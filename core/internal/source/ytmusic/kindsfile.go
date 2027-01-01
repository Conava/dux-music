package ytmusic

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// What was learned of the shelf headers outlasts a restart, so the first feed
// after one has its kinds and the day's reads stay counted.

const (
	kindsVersion = 1
	// maxKindsFile is well over what maxShelfKinds hashed entries take.
	maxKindsFile = 256 << 10
	// kindsLoadWait is only ever reached on a disk that hangs.
	kindsLoadWait = 200 * time.Millisecond
)

type kindsState struct {
	Version    int               `json:"version"`
	Account    string            `json:"account"`
	Lang       string            `json:"lang"`
	Headers    map[string]string `json:"headers,omitempty"`
	Straplines map[string]string `json:"straplines,omitempty"`
	// times are unix seconds
	Paused      map[string]int64 `json:"paused,omitempty"`
	FailedUntil int64            `json:"failedUntil,omitempty"`
	Reads       []int64          `json:"reads,omitempty"`
}

func (k *shelfKinds) keepIn(path, account, lang string) {
	k.path, k.account, k.lang = path, account, lang
}

// loadKinds starts reading the file, once. English needs none.
func (d *discovery) loadKinds() {
	k := &d.kinds
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.loaded != nil || k.path == "" || d.c.English() {
		return
	}
	loaded := make(chan struct{})
	now := d.now()
	if d.work.Go(func() {
		defer close(loaded)
		k.load(now)
	}) {
		k.loaded = loaded
	}
}

func (d *discovery) awaitKinds(ctx context.Context) {
	d.kinds.mu.Lock()
	loaded := d.kinds.loaded
	d.kinds.mu.Unlock()
	if loaded == nil {
		return
	}
	timer := time.NewTimer(d.loadWait)
	defer timer.Stop()
	select {
	case <-loaded:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// ready says the file, if any, has been read.
func (k *shelfKinds) ready() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.path == "" {
		return true
	}
	select {
	case <-k.loaded:
		return true
	default:
		return false
	}
}

func readKinds(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return source.ReadCapped(f, maxKindsFile)
}

// load takes the file over, if it is this account's and language's. An
// unusable one counts as absent.
func (k *shelfKinds) load(now time.Time) {
	data, err := readKinds(k.path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		log.Warnf("youtube music: ignoring the kept shelf kinds: %v", err)
		return
	}
	var head struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &head) == nil && head.Version > kindsVersion {
		log.Warnf("youtube music: ignoring the shelf kinds kept by a newer version")
		k.mu.Lock()
		defer k.mu.Unlock()
		k.readOnly = true
		return
	}
	var st kindsState
	if json.Unmarshal(data, &st) != nil || st.Version != kindsVersion {
		log.Warnf("youtube music: ignoring the kept shelf kinds, the file is damaged")
		return
	}
	if st.Account != k.account || st.Lang != k.lang {
		if err := os.Remove(k.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warnf("youtube music: can't remove another account's shelf kinds: %v", err)
		}
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	take := func(into *map[string]string, from map[string]string) {
		for key, name := range from {
			// a kind is a slug, a pattern's name being one too
			if len(*into) < maxShelfKinds && len(key) == len(hashed("")) && len(name) <= 128 && shelfSlug(name) == name {
				remember(into, key, name)
			}
		}
	}
	take(&k.headers, st.Headers)
	take(&k.straplines, st.Straplines)
	// no time in the file holds anything back for longer than it would now
	until := func(unix int64, most time.Duration) time.Time {
		at := time.Unix(unix, 0)
		if latest := now.Add(most); at.After(latest) {
			return latest
		}
		return at
	}
	for key, unix := range st.Paused {
		if len(k.retryAt) < maxShelfKinds && len(key) == len(hashed("")) {
			remember(&k.retryAt, key, until(unix, unmatchedRetry))
		}
	}
	k.failedUntil = until(st.FailedUntil, failureRetry)
	for _, unix := range st.Reads {
		if len(k.reads) < maxDailyReferenceReads {
			k.reads = append(k.reads, until(unix, 0))
		}
	}
}

// save writes what is known, off the lock.
func (k *shelfKinds) save() {
	k.mu.Lock()
	if k.path == "" || k.readOnly {
		k.mu.Unlock()
		return
	}
	st := kindsState{Version: kindsVersion, Account: k.account, Lang: k.lang,
		Headers: maps.Clone(k.headers), Straplines: maps.Clone(k.straplines),
		Paused: map[string]int64{}, FailedUntil: max(k.failedUntil.Unix(), 0)}
	for key, at := range k.retryAt {
		st.Paused[key] = at.Unix()
	}
	for _, at := range k.reads {
		st.Reads = append(st.Reads, at.Unix())
	}
	k.unsaved = false
	k.mu.Unlock()
	data, err := json.Marshal(st)
	if err == nil {
		err = atomicfile.WriteFile(k.path, data, 0o600)
	}
	if err != nil {
		log.Warnf("youtube music: can't keep the shelf kinds: %v", err)
	}
}

// flush writes the reads and pauses that taught nothing, as the source closes,
// so saving the library or restarting doesn't reset the day's count.
func (k *shelfKinds) flush() {
	k.mu.Lock()
	unsaved := k.unsaved
	k.mu.Unlock()
	if unsaved {
		k.save()
	}
}
