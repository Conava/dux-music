package ipc

import (
	"context"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/searches"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// SearchDeps is what the search field's suggestions need. Online says whether services may be asked,
// Record whether searches are kept and shown.
type SearchDeps struct {
	// Recent is opened after the methods are registered.
	Recent         func() *searches.Recent
	Online, Record func() bool
}

const (
	minSuggestRunes = 2
	maxSuggestRunes = 200
	ownSuggestions  = 6
	perKind         = 5
)

// onlineAsk is the one online request under way: the field has one text.
type onlineAsk struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// next cancels the request under way and returns the context of a new one.
func (a *onlineAsk) next(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, catalogTimeout)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	a.cancel = cancel
	return ctx, cancel
}

func (a *onlineAsk) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

// RegisterSearch adds the suggestions and recent searches of the search field.
func RegisterSearch(r *Registry, d *Deps, s SearchDeps) {
	ask := &onlineAsk{}
	r.Group("search", func(ctx context.Context, w *ConnWriter, req Request) { handleSearch(ctx, w, req, *d, s, ask) },
		MethodSpec{Name: "search.suggest", Desc: "Names in the sources' indexes that complete a search", Params: []ParamSpec{Req("query", "")}, Read: true},
		MethodSpec{Name: "search.online", Desc: "What the sources' services suggest for a search; a later call or search.cancel stops it", Params: []ParamSpec{Req("query", "")}, Read: true},
		MethodSpec{Name: "search.cancel", Desc: "Stop the online suggestions under way"},
		MethodSpec{Name: "search.recent", Desc: "The last searches, newest first", Read: true},
		MethodSpec{Name: "search.remember", Desc: "Keep a search among the last ones", Params: []ParamSpec{Req("query", "")}},
		MethodSpec{Name: "search.forget", Desc: "Remove one of the last searches", Params: []ParamSpec{Req("query", "")}},
		MethodSpec{Name: "search.clear", Desc: "Remove all the last searches"},
	)
}

func handleSearch(ctx context.Context, w *ConnWriter, req Request, deps Deps, s SearchDeps, ask *onlineAsk) {
	query := Str(req.Params, "query")
	switch req.Method {
	case "search.suggest":
		w.Respond(req.ID, ownMatches(ctx, deps, source.Clean(query)))
	case "search.online":
		w.Respond(req.ID, onlineMatches(ctx, deps, s, ask, source.Clean(query)))
	case "search.cancel":
		ask.stop()
		ReplyOK(w, req.ID, nil)
	case "search.recent":
		recent := []string{}
		if s.Record() {
			recent = s.Recent().List()
		}
		w.Respond(req.ID, recent)
	case "search.remember":
		var err error
		if s.Record() {
			err = s.Recent().Add(query)
		}
		ReplyOK(w, req.ID, err)
	case "search.forget":
		ReplyOK(w, req.ID, s.Recent().Remove(query))
	case "search.clear":
		ReplyOK(w, req.ID, s.Recent().Clear())
	}
}

// suggestable says whether a text is worth completing: not too short or long, and no link.
func suggestable(query string) bool {
	n := utf8.RuneCountInString(query)
	return n >= minSuggestRunes && n <= maxSuggestRunes && !strings.Contains(query, "://")
}

// ownMatches reads the indexes only, so it answers at once and asks no server.
func ownMatches(ctx context.Context, deps Deps, query string) []string {
	store := deps.Libraries.Store()
	if !suggestable(query) || store == nil {
		return []string{}
	}
	libs, err := store.Libraries(ctx)
	if err != nil {
		log.Warnf("search suggestions: %v", err)
		return []string{}
	}
	var artists, albums, tracks []string
	for _, lib := range libs {
		if !lib.Enabled {
			continue
		}
		res, err := store.Search(ctx, lib.ID, query, perKind)
		if err != nil {
			log.Warnf("search suggestions: %v", err)
			continue
		}
		for _, a := range res.Artists {
			artists = append(artists, a.Name)
		}
		for _, a := range res.Albums {
			albums = append(albums, a.Name)
		}
		for _, t := range res.Tracks {
			tracks = append(tracks, t.Title)
		}
	}
	return searches.Matching(query, slices.Concat(artists, albums, tracks), ownSuggestions)
}

func onlineMatches(ctx context.Context, deps Deps, s SearchDeps, ask *onlineAsk, query string) []string {
	out := []string{}
	ctx, cancel := ask.next(ctx)
	defer cancel()
	if !s.Online() || !suggestable(query) {
		return out
	}
	srcs, err := deps.Libraries.Working(ctx)
	if err != nil {
		return out
	}
	for _, src := range srcs {
		suggest, ok := src.(source.SearchSuggester)
		if !ok {
			continue
		}
		got, err := suggest.SearchSuggestions(ctx, query)
		if err != nil {
			if ctx.Err() == nil {
				log.Infof("search suggestions of %s: %s", src.Library().ID, logtext.Clean(err.Error()))
			}
			continue
		}
		// One service is asked: one request per pause in typing.
		for _, q := range got {
			if !strings.EqualFold(q, query) {
				out = append(out, q)
			}
		}
		break
	}
	// Turned off while the request ran.
	if !s.Online() {
		return []string{}
	}
	return out
}
