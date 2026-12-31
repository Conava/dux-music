package lyrics

import (
	"context"
	"errors"
	"slices"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Register adds the lyrics methods. svc is read per request: the service
// exists only in the daemon.
func Register(r *ipc.Registry, svc func() *Service) {
	r.Topics(TopicProviders)
	r.OnSubscribe(func() { svc().Subscribed() })
	r.Group("lyrics", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		switch req.Method {
		case "lyrics.get":
			lib, id := ipc.Str(req.Params, "library"), ipc.Str(req.Params, "id")
			if lib == "" || id == "" {
				w.RespondError(req.ID, "library and id are required")
				return
			}
			res, err := s.Get(ctx, source.Ref{Library: lib, ID: id})
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			w.Respond(req.ID, res)
		case "lyrics.choices":
			list, err := s.Choices(ctx, source.Ref{Library: ipc.Str(req.Params, "library"), ID: ipc.Str(req.Params, "id")})
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			w.Respond(req.ID, list)
		case "lyrics.choose":
			ref := source.Ref{Library: ipc.Str(req.Params, "library"), ID: ipc.Str(req.Params, "id")}
			if err := s.Choose(ctx, ref, ipc.Str(req.Params, "source")); err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			w.Respond(req.ID, true)
		case "lyrics.setOffset":
			to, hasTo, err := ipc.Num(req.Params, "to")
			by, hasBy, errBy := ipc.Num(req.Params, "by")
			switch {
			case err != nil:
			case errBy != nil:
				err = errBy
			case hasTo == hasBy:
				err = errors.New("give one of to and by")
			case hasTo:
				to, err = s.SetOffset(to, false)
			default:
				to, err = s.SetOffset(by, true)
			}
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			w.Respond(req.ID, map[string]float64{"offset": to})
		case "lyrics.providers":
			w.Respond(req.ID, s.providers.get())
		case "lyrics.setProviders":
			list, err := providerParam(req.Params["providers"])
			if err == nil {
				list, err = s.providers.set(list)
			}
			if err != nil {
				w.RespondError(req.ID, err.Error())
				return
			}
			s.forget()
			s.cfg.Publish(TopicProviders, list)
			w.Respond(req.ID, list)
		}
	},
		ipc.MethodSpec{Name: "lyrics.get", Desc: "Lyrics of a track (dux-go lyrics Result)", Params: []ipc.ParamSpec{ipc.Req("library", ""), ipc.Req("id", "")}, Read: true},
		ipc.MethodSpec{Name: "lyrics.choices", Desc: "What each enabled source has for a track, and what the automatic pick makes of it: {choices, auto}", Params: []ipc.ParamSpec{ipc.Req("library", ""), ipc.Req("id", "")}, Read: true},
		ipc.MethodSpec{Name: "lyrics.choose", Desc: "Keep one source's lyrics for a track; no source goes back to automatic", Params: []ipc.ParamSpec{ipc.Req("library", ""), ipc.Req("id", ""), ipc.Opt("source", "")}},
		ipc.MethodSpec{Name: "lyrics.setOffset", Desc: "Set or move the playing track's lyrics timing, rounded to 0.5 s within ±20 s; returns {offset} in seconds", Params: []ipc.ParamSpec{ipc.Opt("to", "seconds, later when positive; 0 resets"), ipc.Opt("by", "seconds to move it by, instead of to")}},
		ipc.MethodSpec{Name: "lyrics.providers", Desc: "Lyrics providers in priority order", Read: true},
		ipc.MethodSpec{Name: "lyrics.setProviders", Desc: "Set the provider order and which are on", Params: []ipc.ParamSpec{ipc.Req("providers", "[{id,enabled}] in priority order; from the CLI, the ids to turn on, in order")}},
	)
}

// providerParam reads [{id, enabled}] objects (the UI) or bare ids (the
// CLI: those are on, in that order, the rest off).
func providerParam(v any) ([]Provider, error) {
	raw, ok := v.([]any)
	if !ok {
		if v == nil {
			return nil, errors.New("providers is required")
		}
		raw = []any{v}
	}
	var out []Provider
	bare := false
	for _, x := range raw {
		switch p := x.(type) {
		case string:
			bare = true
			out = append(out, Provider{ID: p, Enabled: true})
		case map[string]any:
			id, _ := p["id"].(string)
			on, _ := p["enabled"].(bool)
			out = append(out, Provider{ID: id, Enabled: on})
		default:
			return nil, errors.New("providers: expected ids or {id, enabled} objects")
		}
	}
	if bare {
		for _, p := range defaultProviders() {
			if !slices.ContainsFunc(out, func(q Provider) bool { return q.ID == p.ID }) {
				out = append(out, Provider{ID: p.ID})
			}
		}
	}
	return out, nil
}
