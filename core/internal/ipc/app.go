package ipc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	TopicSettings = "settings"
	TopicUI       = "ui"
	TopicMarks    = library.TopicMarks
	// TopicReaction carries a Reaction. Unlike TopicMarks it has nothing a
	// sync found or a queued change being sent.
	TopicReaction = "reaction"
)

// Reaction is a favorite or rating the user set; the other one is nil.
type Reaction struct {
	Library, Kind, ID string
	Favorite          *bool
	Rating            *int
	// Told is when it was published.
	Told time.Time
}

// Why tracks go into a playlist, the reason param. By default they were added
// by hand, which counts for them; a saved queue doesn't, and undoing a removal
// takes that back.
const (
	EditQueueSaved = "queue"
	EditUndo       = "undo"
	EditReasonDesc = "queue: the tracks are the queue being saved; undo: a removal is being taken back; default: added by hand"
)

// PlaylistChange is published on TopicReaction for tracks the user added to a
// playlist or removed from one by hand.
type PlaylistChange struct {
	Added bool
	// Undo marks tracks a removal is being taken back from.
	Undo   bool
	Tracks []source.Ref
	// Told is when it was published.
	Told time.Time
}

func RegisterSettings(r *Registry, d *Deps) {
	r.Topics(TopicSettings)
	registerServices(r, d)
	r.Group("settings", func(ctx context.Context, w *ConnWriter, req Request) { handleSettings(ctx, w, req, *d) },
		MethodSpec{Name: "settings.get", Desc: "Playback settings and what limits them", Read: true},
		MethodSpec{Name: "settings.set", Desc: "Change playback settings; all or nothing", Params: []ParamSpec{Opt("allowVolumeBoost", "true|false"), Opt("gaplessMode", "weak|yes|no"), Opt("replayGainMode", "track|album|off"), Opt("keepPlayingOnClose", "true|false"), Opt("speed", "0.5-2; needs mpv (player status.canChangeSpeed)"), Opt("preservePitch", "true|false: keep the pitch at another speed; needs mpv (player status.canPreservePitch)"), Opt("equalizer", "JSON from the CLI: {enabled, perOutput, preset, bands[10], output: device key, correction: null, save: name, rename: {from, to}, delete: name}"), Opt("crossfade", "{enabled, seconds 1-12} (JSON from the CLI); needs mpv (player status.canCrossfade)"), Opt("autoContinue", "off|random|similar"), Opt("mpvIdleExit", "minutes mpv stays with nothing playing, 0-1440; 0 keeps it"), Opt("volumeTarget", "app|system: what the volume controls drive; system needs wpctl (status.systemVolume)"), Opt("skipSilence", "true|false; needs ffmpeg (status.ffmpeg)"), Opt("skipNonMusic", "true|false: skip the parts of music videos without music, asking SponsorBlock"), Opt("prefetchOnMetered", "true|false: prefetch on a metered connection too"), Opt("checkNewReleases", "true|false: check followed artists for new releases about once a day"), Opt("proxyUrl", "http://, https:// or socks5:// [user@]host:port for requests to the internet; empty keeps the environment variables"), Opt("proxyBypassLocal", "true|false: reach the home network without the proxy"), Opt("fadeOnPause", "true|false: short fade around pause and resume (status.canFade)"), Opt("startAtLogin", "true|false: start hidden at login"), Opt("keepAwake", "true|false: no suspend while something plays (status.sleepInhibit)"), Opt("lyrics", "true|false: look up lyrics"), Opt("lyricsAudioTiming", "true|false: fit word timing to the audio; needs ffmpeg (status.ffmpeg)"), Opt("discordPresence", "true|false: show the playing track in Discord"), Opt("discordDetails", "template of the Discord card's first line"), Opt("discordState", "template of its second line"), Opt("discordLargeText", "template of its third line"), Opt("discordStatus", "name|details|state: what the profile shows, the app name or the first or second line"), Opt("discordCover", "true|false: show the album cover instead of the logo"), Opt("discordCoverServer", "true|false: take the cover from the source's server instead of MusicBrainz"), Opt("recordHistory", "true|false: store listens, reactions and suggestion counts"), Opt("recordSuggestions", "true|false: store what became of suggestions; needs recordHistory"), Opt("similarArtistsOnline", "true|false: ask ListenBrainz for similar artists, after services.confirm"), Opt("onlineSearch", "true|false: search the online catalogs too"), Opt("discoverAllSources", "true|false: suggestions search online catalogs for the music of all sources"), Opt("reportPlays", "true|false: report plays to YouTube"), Opt("backupFolder", "absolute path of the folder for automatic backups"), Opt("backupInterval", "off|daily|weekly: how often an automatic backup is written; needs backupFolder"), Opt("preferredLibrary", "source id a song in several sources plays from; empty picks the best quality. A change forgets the choices made with tracks.pickCopy")}},
	)
	r.Group("equalizer", func(ctx context.Context, w *ConnWriter, req Request) { handleEqualizer(ctx, w, req, *d) },
		MethodSpec{Name: "equalizer.import", Desc: "Import a headphone correction file into the equalizer", Params: []ParamSpec{Req("file", "absolute path of an AutoEQ or Equalizer APO parametric file"), Opt("output", "device key, with a preset per output; default the current output")}},
	)
}

func handleEqualizer(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	path := Str(req.Params, "file")
	if !filepath.IsAbs(path) {
		w.RespondError(req.ID, "file must be an absolute path")
		return
	}
	correction, err := settings.LoadCorrection(path)
	if err != nil {
		respondLocal(w, req.ID, fmt.Errorf("couldn't read the correction file: %w", err))
		return
	}
	change := map[string]any{"correction": &correction}
	if output, ok := req.Params["output"]; ok {
		change["output"] = output
	}
	Reply(w, req.ID)(SetSettings(ctx, deps, map[string]any{"equalizer": change}))
}

func RegisterUI(r *Registry, d *Deps) {
	r.Topics(TopicUI)
	r.Group("ui", func(ctx context.Context, w *ConnWriter, req Request) { handleUI(ctx, w, req, *d) },
		MethodSpec{Name: "ui.show", Desc: "Open a window, or raise the open one", Params: []ParamSpec{Opt("shellDir", "quickshell dir instead of the embedded UI"), Opt("window", "main (default) | mini")}},
		MethodSpec{Name: "ui.window", Desc: "The window process reports which window it shows", Params: []ParamSpec{Req("window", "main | mini")}},
		MethodSpec{Name: "ui.status", Desc: "Whether the window process runs", Read: true},
		MethodSpec{Name: "ui.closing", Desc: "The window is about to close"},
	)
}

func RegisterMarks(r *Registry, d *Deps) {
	r.Topics(TopicMarks)
	r.Group("marks", func(ctx context.Context, w *ConnWriter, req Request) { handleMarks(ctx, w, req, *d) },
		MethodSpec{Name: "marks.setFavorite", Desc: "Set or clear a favorite", Params: []ParamSpec{Req("library", ""), Req("kind", "track|album|artist"), Req("id", ""), Req("favorite", "true|false")}},
		MethodSpec{Name: "marks.setRating", Desc: "Set a 1-5 star rating, 0 clears", Params: []ParamSpec{Req("library", ""), Req("kind", "track|album|artist"), Req("id", ""), Req("rating", "0-5")}},
		MethodSpec{Name: "marks.favorites", Desc: "Favorite tracks, albums and artists of every source", Read: true},
	)
}

func handleSettings(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	switch req.Method {
	case "settings.get":
		w.Respond(req.ID, settingsReply(deps))
	case "settings.set":
		reply, err := SetSettings(ctx, deps, req.Params)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		w.Respond(req.ID, reply)
	}
}

// SetSettings applies a settings.set request: it saves the values, tells the
// player and publishes the new settings. Every writer of a setting uses it.
func SetSettings(ctx context.Context, deps Deps, params map[string]any) (map[string]any, error) {
	if err := startAtLogin(ctx, deps, params); err != nil {
		return nil, err
	}
	preferred := deps.Settings.Get().PreferredLibrary
	next, err := deps.Settings.Set(params)
	if err != nil {
		return nil, err
	}
	if next.PreferredLibrary != preferred {
		if err := preferLibrary(ctx, deps, next.PreferredLibrary); err != nil {
			return nil, err
		}
	}
	deps.Libraries.Meter().SetWanted(next.ReplayGainMode != "off", next.SkipSilence)
	return applySettings(ctx, deps, next)
}

// applySettings hands next to the player and publishes the settings.
func applySettings(ctx context.Context, deps Deps, next settings.Settings) (map[string]any, error) {
	options := next.PlayerOptions()
	if deps.ApplyProxy != nil {
		options.HTTPProxy = deps.ApplyProxy(next)
	}
	if err := deps.Player.Configure(ctx, options); err != nil {
		return nil, err
	}
	reply := settingsReply(deps)
	deps.Bus.Publish(TopicSettings, reply)
	return reply, nil
}

// startAtLogin adds or removes the login entry before the setting is saved, so
// a refusal leaves both as they were.
func startAtLogin(ctx context.Context, deps Deps, params map[string]any) error {
	v, ok := params["startAtLogin"]
	if !ok || deps.SetStartAtLogin == nil {
		return nil
	}
	on, err := settings.Bool("startAtLogin", v)
	if err != nil {
		return err
	}
	return deps.SetStartAtLogin(ctx, on)
}

// PublishSettings sends the settings again, for a capability found after start.
func PublishSettings(deps Deps) { deps.Bus.Publish(TopicSettings, settingsReply(deps)) }

// The reply carries what the settings page needs to explain a disabled or
// ineffective option, such as loudness measuring without ffmpeg.
func settingsReply(deps Deps) map[string]any {
	return map[string]any{
		"settings": deps.Settings.Get(),
		"status": map[string]any{"ffmpeg": deps.FFmpeg, "equalizerPresets": settings.Presets, "equalizerBands": settings.EQBands,
			"systemVolume":  deps.Player.SystemVolumeAvailable(),
			"sleepInhibit":  deps.CanStayAwake != nil && deps.CanStayAwake(),
			"onlineSearch":  deps.Settings.Get().Allows(settings.Search),
			"proxyPassword": deps.ProxyPassword != nil && deps.ProxyPassword()},
	}
}

func handleUI(_ context.Context, w *ConnWriter, req Request, deps Deps) {
	switch req.Method {
	case "ui.show":
		// The window process owns the window; a running one is asked to
		// raise itself, the way Dux Files does it.
		name := cmp.Or(Str(req.Params, "window"), "main")
		var env []string
		switch name {
		case "main":
		case "mini":
			env = []string{"DMUSIC_WINDOW=mini"}
		default:
			w.RespondError(req.ID, "window must be main or mini")
			return
		}
		started, err := deps.Window.Start(Str(req.Params, "shellDir"), env...)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if !started {
			deps.Bus.Publish(TopicUI, map[string]any{"action": "show", "window": name})
		}
		w.Respond(req.ID, map[string]bool{"started": started})
	case "ui.closing":
		deps.Window.Closing()
		w.Respond(req.ID, map[string]bool{})
	case "ui.window":
		name := Str(req.Params, "window")
		if name != "main" && name != "mini" {
			w.RespondError(req.ID, "window must be main or mini")
			return
		}
		deps.Window.SetMini(name == "mini")
		w.Respond(req.ID, map[string]bool{})
	case "ui.status":
		w.Respond(req.ID, map[string]bool{"running": deps.Window.Running()})
	}
}

func handleMarks(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	if req.Method == "marks.favorites" {
		r, err := deps.Libraries.Favorites(ctx)
		annotate(deps, &r)
		Reply(w, req.ID)(r, err)
		return
	}
	event, err := setMark(ctx, deps, req.Method, p)
	if err != nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	if _, hearted := event["favorite"]; hearted && event["kind"] == source.ItemTrack {
		ref := source.Ref{Library: Str(p, "library"), ID: Str(p, "id")}
		SettleDislike(deps, ref)
	}
	w.Respond(req.ID, event)
}

// setMark is marks.setFavorite or marks.setRating: the user's own heart or
// rating. The event is what changed.
func setMark(ctx context.Context, deps Deps, method string, p map[string]any) (map[string]any, error) {
	lib, kind, id := Str(p, "library"), Str(p, "kind"), Str(p, "id")
	if !source.ValidItemKind(kind) || id == "" {
		return nil, errors.New("kind must be track, album or artist, and id is required")
	}
	event := map[string]any{"library": lib, "kind": kind, "id": id}
	var send func() error
	var err error
	switch method {
	case "marks.setFavorite":
		var f source.Favorites
		if f, err = deps.Libraries.FavoritesFor(lib); err == nil {
			fav := params.BoolLoose(p, "favorite")
			send = func() error { return f.SetFavorite(ctx, kind, id, fav) }
			event["favorite"] = fav
		}
	case "marks.setRating":
		var r source.Ratings
		var rating int
		if r, err = Capability[source.Ratings](deps.Libraries, lib, "ratings"); err != nil {
			break
		}
		if rating, err = Int(p, "rating", -1); err != nil {
			break
		}
		if rating < 0 || rating > 5 {
			err = errors.New("rating must be 0 to 5")
			break
		}
		send = func() error { return r.SetRating(ctx, kind, id, rating) }
		event["rating"] = rating
	}
	if err != nil {
		return nil, err
	}
	// Only what goes to an account takes turns; a heart kept in the app doesn't.
	turn := takeTurn(deps, lib, kind, id, method == "marks.setRating" || deps.Libraries.SyncFavorites(lib))
	defer turn.done()
	if !turn.busy {
		err = send()
		// A newer change of the same came in meanwhile: it has the last word.
		outdated := turn.outdated(method)
		if err == nil {
			sentDirectly(ctx, deps, lib, kind, id, method, turn.since)
		}
		// A refused sign-in is not an outage, and Retry would send the password again.
		if err != nil && !outdated && !errors.Is(err, source.ErrSignInRefused) && queueMark(ctx, deps, event) {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		if outdated {
			return event, nil
		}
	}
	var fav *bool
	var rating *int
	if v, ok := event["favorite"].(bool); ok {
		fav = &v
	}
	if v, ok := event["rating"].(int); ok {
		rating = &v
	}
	applyMark(ctx, deps, event, fav, rating)
	// Before the turn ends: a flush in between would see a blocked song whose
	// dislike the heart just replaced, and send it again.
	if deps.Hearted != nil && kind == source.ItemTrack && fav != nil && *fav {
		deps.Hearted(ctx, source.Ref{Library: lib, ID: id})
	}
	// Queued once the app shows it: a flush reads the heart from there.
	if turn.busy {
		if err := queueBehind(deps, markOf(event)); err != nil {
			return nil, err
		}
	}
	deps.Bus.Publish(TopicReaction, Reaction{Library: lib, Kind: kind, ID: id, Favorite: fav, Rating: rating, Told: time.Now()})
	return event, nil
}

// markTurn is a direct request's claim on an item, or says that another one has
// it.
type markTurn struct {
	deps          Deps
	lib, kind, id string
	release       func()
	busy          bool
	since         uint64
}

// takeTurn claims an item for one request to its account, when toAccount says
// it is one. While another is on its way the change has to queue instead:
// nothing waits for a request, and what an account gets for one item arrives in
// the order it was asked for.
func takeTurn(deps Deps, lib, kind, id string, toAccount bool) markTurn {
	t := markTurn{deps: deps, lib: lib, kind: kind, id: id}
	if deps.Marks == nil {
		return t
	}
	switch {
	case !toAccount || !deps.Libraries.Server(lib):
	case deps.Libraries.Uncompared(lib):
		// Nothing goes to a new address before its server was compared.
		t.busy = true
	default:
		release, ok := deps.Marks.Take(lib, kind, id)
		t.release, t.busy = release, !ok
	}
	t.since = deps.Marks.Seq()
	return t
}

// outdated says whether what the method sets was queued anew since the turn
// began.
func (t markTurn) outdated(method string) bool {
	if t.release == nil {
		return false
	}
	favorite, rating := t.deps.Marks.Newer(t.lib, t.kind, t.id, t.since)
	return method == "marks.setFavorite" && favorite || method == "marks.setRating" && rating
}

// done ends the turn and sends what queued up behind it.
func (t markTurn) done() {
	if t.release == nil {
		return
	}
	t.release()
	if t.deps.Marks.Has(t.lib, t.kind, t.id) {
		t.deps.flushMarksSoon()
	}
}

// queueBehind queues a change behind the request on its way.
func queueBehind(deps Deps, c pendingmarks.Change) error {
	if err := deps.Marks.Add(c); err != nil {
		return err
	}
	// That request may have ended just before the change was queued.
	deps.flushMarksSoon()
	return nil
}

func markOf(event map[string]any) pendingmarks.Change {
	c := pendingmarks.Change{Library: event["library"].(string), Kind: event["kind"].(string), ID: event["id"].(string)}
	if fav, ok := event["favorite"].(bool); ok {
		c.Favorite = &fav
	}
	if rating, ok := event["rating"].(int); ok {
		c.Rating = &rating
	}
	return c
}

// sentDirectly has a heart or rating that reached its server replace what
// still waited to say something else.
func sentDirectly(ctx context.Context, deps Deps, lib, kind, id, method string, since uint64) {
	heart := method == "marks.setFavorite"
	if heart {
		accountHearted(ctx, deps, lib, kind, id)
	}
	if deps.Marks != nil {
		deps.Marks.Sent(lib, kind, id, heart, !heart, since)
	}
}

// queueMark keeps a favorite or rating its server couldn't take because it
// is unreachable, to send once it is back. The event is the change; false
// when it failed for another reason.
func queueMark(ctx context.Context, deps Deps, event map[string]any) bool {
	_, hasFav := event["favorite"].(bool)
	_, hasRating := event["rating"].(int)
	if deps.Marks == nil || !hasFav && !hasRating {
		return false
	}
	lib := event["library"].(string)
	if info, err := deps.Libraries.Retry(ctx, lib); err != nil || info.ErrorCode != library.CodeServerUnreachable {
		return false
	}
	if err := deps.Marks.Add(markOf(event)); err != nil {
		log.Warnf("queue a mark: %v", err)
		return false
	}
	return true
}

// flushMarksSoon runs FlushMarks on its own, waited for as the libraries close.
func (d Deps) flushMarksSoon() {
	d.Libraries.Go(func() { FlushMarks(d.Ctx, d) })
}

// FlushMarks sends the queued favorites and ratings of the libraries that
// are reachable again.
func FlushMarks(ctx context.Context, deps Deps) {
	if deps.Marks == nil || deps.Marks.Len() == 0 {
		return
	}
	online, send := marksSender(ctx, deps)
	deps.Marks.Flush(ctx, online, send)
	if deps.Marks.Paced() {
		go FlushPaced(deps.Ctx, deps)
	}
}

// FlushPaced sends the dislikes and removals that accounts are owed, slowly.
func FlushPaced(ctx context.Context, deps Deps) {
	online, send := marksSender(ctx, deps)
	deps.Marks.FlushPaced(ctx, online, send)
}

func marksSender(ctx context.Context, deps Deps) (func() map[string]bool, func(context.Context, pendingmarks.Change) error) {
	online := func() map[string]bool {
		infos, err := deps.Libraries.List(ctx)
		if err != nil {
			log.Warnf("send queued marks: %v", err)
			return nil
		}
		libs := make(map[string]bool, len(infos))
		for _, info := range infos {
			libs[info.ID] = info.Available && !deps.Libraries.Uncompared(info.ID)
		}
		return libs
	}
	send := func(ctx context.Context, c pendingmarks.Change) error {
		err := sendMark(ctx, deps, c)
		switch {
		case errors.Is(err, source.ErrRateLimited):
			// Says nothing about this item, so it costs no try.
			err = fmt.Errorf("%w: %w", pendingmarks.ErrUnreachable, err)
		case err != nil:
			if info, rerr := deps.Libraries.Retry(ctx, c.Library); rerr == nil && info.ErrorCode == library.CodeServerUnreachable {
				err = fmt.Errorf("%w: %w", pendingmarks.ErrUnreachable, err)
			}
		}
		return err
	}
	return online, send
}

func sendMark(ctx context.Context, deps Deps, c pendingmarks.Change) error {
	ctx, cancel := context.WithTimeout(ctx, source.CallTimeout)
	defer cancel()
	event := map[string]any{"library": c.Library, "kind": c.Kind, "id": c.ID}
	if c.Favorite != nil {
		f, err := deps.Libraries.FavoritesFor(c.Library)
		if err == nil {
			err = f.SetFavorite(ctx, c.Kind, c.ID, *c.Favorite)
		}
		if err != nil {
			return err
		}
		event["favorite"] = *c.Favorite
		accountHearted(ctx, deps, c.Library, c.Kind, c.ID)
	}
	if c.Rating != nil {
		r, err := Capability[source.Ratings](deps.Libraries, c.Library, "ratings")
		if err == nil {
			err = r.SetRating(ctx, c.Kind, c.ID, *c.Rating)
		}
		if err != nil {
			return err
		}
		event["rating"] = *c.Rating
	}
	if c.Kind == source.ItemTrack && (c.Dislike || c.Favorite != nil) {
		if err := tellDislike(ctx, deps, source.Ref{Library: c.Library, ID: c.ID}); err != nil {
			return err
		}
	}
	if c.Favorite == nil && c.Rating == nil {
		return nil
	}
	// The cache's favorites rule resyncs on it.
	deps.Bus.Publish(TopicMarks, event)
	return nil
}
