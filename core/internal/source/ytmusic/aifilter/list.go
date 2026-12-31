// Package aifilter hides AI-generated music from what YouTube Music suggests:
// a public blocklist of channel ids (AiSList, CC BY-NC 4.0, downloaded at
// runtime and cached, never shipped) and YouTube's own AI label on a track,
// which takes one request per track.
package aifilter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
)

const (
	// ListURL is the blocklist of channel ids, one per line.
	ListURL = "https://raw.githubusercontent.com/Override92/AiSList/main/AiSList/aislist_blocklist_channelids.txt"

	listMaxBytes = 16 << 20
	listMinIDs   = 1000
	listMaxAge   = 24 * time.Hour
	listTimeout  = 60 * time.Second
	// listLoadWait is how long Listed waits for the copy on disk at the
	// first call; the network is never waited for.
	listLoadWait = 300 * time.Millisecond

	// A line is a channel id, or a comment after "!". A few stray lines are
	// forgiven; a page that isn't the list is not.
	maxInvalidShare = 100
	maxLineBytes    = 512

	listFile = "blocklist.txt"
	metaFile = "blocklist.json"
)

var (
	errMetered = errors.New("the connection is metered")
	errSmall   = errors.New("the list is implausibly small")
)

// recLen is the size of a packed channel id: 22 characters of 6 bits.
const recLen = 17

type rec [recLen]byte

// Set is the channel ids of a list in 17 bytes each.
type Set struct{ recs []rec }

// pack turns "UC" and 22 base64url characters into 17 bytes.
func pack(id string) (rec, bool) {
	var r rec
	if len(id) != 24 || id[0] != 'U' || id[1] != 'C' {
		return r, false
	}
	var acc uint32
	bits, n := 0, 0
	for i := 2; i < len(id); i++ {
		c := id[i]
		var v uint32
		switch {
		case c >= 'A' && c <= 'Z':
			v = uint32(c - 'A')
		case c >= 'a' && c <= 'z':
			v = uint32(c-'a') + 26
		case c >= '0' && c <= '9':
			v = uint32(c-'0') + 52
		case c == '-':
			v = 62
		case c == '_':
			v = 63
		default:
			return r, false
		}
		acc = acc<<6 | v
		bits += 6
		for bits >= 8 {
			bits -= 8
			r[n] = byte(acc >> bits)
			n++
		}
	}
	if bits > 0 {
		r[n] = byte(acc << (8 - bits))
	}
	return r, true
}

// Len is the number of ids.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.recs)
}

// Has says whether id is in the set; anything that isn't a channel id isn't.
func (s *Set) Has(id string) bool {
	r, ok := pack(id)
	if !ok || s == nil {
		return false
	}
	_, found := slices.BinarySearchFunc(s.recs, r, func(a, b rec) int { return bytes.Compare(a[:], b[:]) })
	return found
}

// ParseList reads the blocklist. Lines starting with "!" and blank lines are
// skipped. A line that isn't a channel id is skipped too, unless they make up
// more than one in a hundred: then the text isn't the list.
func ParseList(r io.Reader) (*Set, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1024), maxLineBytes)
	var recs []rec
	lines, bad := 0, 0
	first := true
	for sc.Scan() {
		line := sc.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '!' {
			continue
		}
		lines++
		if id, ok := pack(line); ok {
			recs = append(recs, id)
		} else {
			bad++
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("the list has a line that is too long or can't be read: %w", err)
	}
	if bad*maxInvalidShare > lines {
		return nil, fmt.Errorf("%d of %d lines aren't channel ids", bad, lines)
	}
	slices.SortFunc(recs, func(a, b rec) int { return bytes.Compare(a[:], b[:]) })
	recs = slices.CompactFunc(recs, func(a, b rec) bool { return a == b })
	return &Set{recs: slices.Clip(recs)}, nil
}

// ListOptions configure a List; only URL and Dir are needed.
type ListOptions struct {
	URL string
	// Dir keeps the copy and the ETag.
	Dir    string
	Client *http.Client
	// Metered says whether the connection is metered; the list isn't asked
	// for then.
	Metered func() bool
	Now     func() time.Time
	// MinIDs and MaxBytes bound an answer; zero is the default.
	MinIDs   int
	MaxBytes int
}

type listMeta struct {
	ETag    string `json:"etag"`
	Fetched int64  `json:"fetched"`
}

// List is the blocklist: read from the copy on disk, refreshed when it is a
// day old. A failed refresh keeps what is loaded.
type List struct {
	opt  ListOptions
	set  atomic.Pointer[Set]
	work *lifecycle.Group

	mu       sync.Mutex
	loaded   chan struct{}
	started  bool
	meta     listMeta
	running  bool
	failures int
	retryAt  time.Time
}

// NewList returns a list that has read nothing yet.
func NewList(o ListOptions) *List {
	o.MinIDs = cmpOr(o.MinIDs, listMinIDs)
	o.MaxBytes = cmpOr(o.MaxBytes, listMaxBytes)
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: listTimeout}
	}
	return &List{opt: o, work: lifecycle.New(), loaded: make(chan struct{})}
}

func cmpOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// Listed says whether a channel is on the list. It never waits for the
// network: the first call waits a moment for the copy on disk, and starts the
// refresh when the copy is old.
func (l *List) Listed(channel string) bool {
	l.start()
	select {
	case <-l.loaded:
	default:
		timer := time.NewTimer(listLoadWait)
		select {
		case <-l.loaded:
		case <-timer.C:
		}
		timer.Stop()
	}
	return l.set.Load().Has(channel)
}

// Warm starts the read and the refresh without asking a question.
func (l *List) Warm() { l.start() }

// start reads the copy on disk once, then refreshes in the background when
// the copy is due.
func (l *List) start() {
	l.mu.Lock()
	first := !l.started
	l.started = true
	due := l.dueLocked()
	l.mu.Unlock()
	switch {
	case first:
		if !l.work.Go(func() {
			l.load()
			close(l.loaded)
			l.refreshQuietly()
		}) {
			close(l.loaded)
		}
	case due:
		l.work.Go(l.refreshQuietly)
	}
}

// Close ends the download in progress and waits for it. A closed list starts
// no other.
func (l *List) Close() {
	if !l.work.Close(closeWait) {
		log.Warnf("AI list: the download didn't end in time")
	}
}

func (l *List) dueLocked() bool {
	now := l.opt.Now()
	if l.running || now.Before(l.retryAt) {
		return false
	}
	age := now.Sub(time.Unix(l.meta.Fetched, 0))
	// A fetch time in the future comes from a clock that was ahead.
	return l.set.Load() == nil || age >= listMaxAge || age < 0
}

func (l *List) refreshQuietly() {
	ctx, cancel := context.WithTimeout(l.work.Context(), listTimeout)
	defer cancel()
	if err := l.Refresh(ctx); err != nil && !errors.Is(err, errMetered) && l.work.Context().Err() == nil {
		log.Warnf("AI list: %v", err)
	}
}

// load reads the copy on disk, if there is one.
func (l *List) load() {
	if l.opt.Dir == "" {
		return
	}
	data, err := readCapped(filepath.Join(l.opt.Dir, listFile), l.opt.MaxBytes)
	if err != nil {
		return
	}
	set, err := ParseList(bytes.NewReader(data))
	if err == nil && set.Len() < l.opt.MinIDs {
		err = fmt.Errorf("%w (%d ids)", errSmall, set.Len())
	}
	if err != nil {
		log.Warnf("AI list: the copy on disk is unusable: %v", err)
		return
	}
	var meta listMeta
	if raw, err := os.ReadFile(filepath.Join(l.opt.Dir, metaFile)); err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	l.mu.Lock()
	l.meta = meta
	l.mu.Unlock()
	l.set.Store(set)
}

func readCapped(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err == nil && len(data) > limit {
		err = errors.New("the file is too large")
	}
	return data, err
}

// retryAfter is the pause after the n-th failure in a row: 30 minutes, doubling up to 12 hours.
func retryAfter(n int) time.Duration {
	return min(30*time.Minute<<min(max(n-1, 0), 5), 12*time.Hour)
}

// Refresh makes the list as fresh as a day. It reads the copy on disk first
// when that hasn't happened, asks nothing while the list is fresh or a failure
// is being waited out, and keeps the loaded list on any failure.
func (l *List) Refresh(ctx context.Context) error {
	l.mu.Lock()
	first := !l.started
	l.started = true
	l.mu.Unlock()
	if first {
		l.load()
		close(l.loaded)
	}
	l.mu.Lock()
	if !l.dueLocked() {
		l.mu.Unlock()
		return nil
	}
	l.running = true
	etag := l.meta.ETag
	l.mu.Unlock()

	err := l.fetch(ctx, etag)

	l.mu.Lock()
	defer l.mu.Unlock()
	l.running = false
	switch {
	case err == nil:
		l.failures, l.retryAt = 0, time.Time{}
	case errors.Is(err, errMetered):
	default:
		l.failures++
		l.retryAt = l.opt.Now().Add(retryAfter(l.failures))
	}
	return err
}

func (l *List) fetch(ctx context.Context, etag string) error {
	if l.opt.Metered != nil && l.opt.Metered() {
		return errMetered
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.opt.URL, nil)
	if err != nil {
		return errors.New("couldn't build the request")
	}
	if etag != "" && l.set.Load() != nil {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := l.opt.Client.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't download the list: %w", errCause(err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified && l.set.Load() != nil:
		l.saveMeta(listMeta{ETag: etag, Fetched: l.opt.Now().Unix()})
		return nil
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("the list server answered with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(l.opt.MaxBytes)+1))
	if err != nil {
		return fmt.Errorf("couldn't read the list: %w", errCause(err))
	}
	if len(data) > l.opt.MaxBytes {
		return fmt.Errorf("the list is larger than %d bytes", l.opt.MaxBytes)
	}
	set, err := ParseList(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if old := l.set.Load(); set.Len() < l.opt.MinIDs || old != nil && set.Len() < old.Len()/2 {
		return fmt.Errorf("%w (%d ids)", errSmall, set.Len())
	}
	if l.opt.Dir != "" {
		if err := atomicfile.WriteFile(filepath.Join(l.opt.Dir, listFile), data, 0o600); err != nil {
			log.Warnf("AI list: couldn't keep a copy: %v", err)
		}
	}
	l.saveMeta(listMeta{ETag: resp.Header.Get("ETag"), Fetched: l.opt.Now().Unix()})
	l.set.Store(set)
	return nil
}

func (l *List) saveMeta(m listMeta) {
	l.mu.Lock()
	l.meta = m
	l.mu.Unlock()
	if l.opt.Dir == "" {
		return
	}
	raw, _ := json.Marshal(m)
	if err := atomicfile.WriteFile(filepath.Join(l.opt.Dir, metaFile), raw, 0o600); err != nil {
		log.Warnf("AI list: couldn't keep the state: %v", err)
	}
}

// errCause drops the URL a url.Error quotes.
func errCause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
