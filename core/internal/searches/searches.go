// Package searches keeps the last searches typed and picks suggestions from names.
package searches

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
)

const (
	// Max is how many searches are kept.
	Max      = 20
	maxRunes = 200
	maxFile  = 64 << 10
)

// Recent are the last searches, newest first, kept in one file on this device.
type Recent struct {
	mu   sync.Mutex
	path string
	// doc is the whole file, so that keys of a newer version survive a write.
	doc  map[string]json.RawMessage
	list []string
}

// Open reads the file at path; a missing or damaged one holds nothing.
func Open(path string) *Recent {
	r := &Recent{path: path, doc: map[string]json.RawMessage{}}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r
	}
	var data []byte
	if err == nil && info.Size() <= maxFile {
		data, err = os.ReadFile(path)
	}
	var doc map[string]json.RawMessage
	var list []string
	if err == nil && len(data) > 0 {
		if err = json.Unmarshal(data, &doc); err == nil && doc["recent"] != nil {
			err = json.Unmarshal(doc["recent"], &list)
		}
	}
	if err != nil || doc == nil {
		log.Warnf("recent searches: %s isn't readable, starting empty", path)
		return r
	}
	r.doc = doc
	for _, q := range list {
		if q, ok := clean(q); ok && len(r.list) < Max {
			r.list = append(r.list, q)
		}
	}
	return r
}

// clean is the query as it is kept; links and what couldn't have been typed aren't.
func clean(q string) (string, bool) {
	q = strings.TrimSpace(q)
	lower := strings.ToLower(q)
	ok := q != "" && utf8.RuneCountInString(q) <= maxRunes && !strings.ContainsFunc(q, unicode.IsControl) &&
		!strings.Contains(lower, "://")
	return q, ok
}

// List is a copy of the searches, newest first.
func (r *Recent) List() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.list...)
}

// Add puts a search in front.
func (r *Recent) Add(q string) error {
	q, ok := clean(q)
	if !ok {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rest := slices.DeleteFunc(slices.Clone(r.list), func(old string) bool { return strings.EqualFold(old, q) })
	return r.save(append([]string{q}, rest[:min(len(rest), Max-1)]...))
}

// Remove drops one search.
func (r *Recent) Remove(q string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.save(slices.DeleteFunc(slices.Clone(r.list), func(old string) bool { return old == q }))
}

// Clear drops them all.
func (r *Recent) Clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.save(nil)
}

func (r *Recent) save(list []string) error {
	raw, err := json.Marshal(append([]string{}, list...))
	if err != nil {
		return err
	}
	r.doc["recent"] = raw
	data, err := json.Marshal(r.doc)
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(r.path, data, 0o600); err != nil {
		return err
	}
	r.list = list
	return nil
}

// Matching are the names that hold every word of query, as suggestions for it: in their order, each
// once, at most n, and never the query itself.
func Matching(query string, names []string, n int) []string {
	words := strings.Fields(strings.ToLower(query))
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(query)): true}
	out := []string{}
	for _, name := range names {
		lower := strings.ToLower(name)
		if len(words) == 0 || seen[lower] || len(out) >= n || slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(lower, w) }) {
			continue
		}
		seen[lower] = true
		out = append(out, name)
	}
	return out
}
