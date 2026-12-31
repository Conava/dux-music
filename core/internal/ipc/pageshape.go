package ipc

import (
	"context"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// pageShapeTimeout bounds one page read and its report.
const pageShapeTimeout = 60 * time.Second

// RegisterDev adds the developer diagnostics.
func RegisterDev(r *Registry, d *Deps) {
	r.Group("dev", func(ctx context.Context, w *ConnWriter, req Request) { handleDev(ctx, w, req, *d) },
		MethodSpec{Name: "dev.pageShape", Desc: "Structure of one page of a source's service as its session receives it, without any of its text: renderer names, counts, id prefixes and what the parser takes", Params: []ParamSpec{Req("library", ""), Req("page", "songs, liked, albums, artists, subscriptions, mixes, home, explore or moods (YouTube Music)")}, Read: true},
	)
}

func handleDev(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	lib, page := Str(req.Params, "library"), source.Clean(Str(req.Params, "page"))
	switch {
	case lib == "":
		w.RespondError(req.ID, "library is required")
		return
	case page == "":
		w.RespondError(req.ID, "page is required")
		return
	}
	c, err := Capability[source.PageShaper](deps.Libraries, lib, "page shapes")
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, pageShapeTimeout)
	defer cancel()
	report, err := c.PageShape(ctx, page)
	replyServer(w, req.ID)(map[string]string{"report": report}, err)
}
