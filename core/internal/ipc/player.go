package ipc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
)

// maxPathTracks bounds a play-by-path request; every file's tags are read
// before playback starts.
const maxPathTracks = 5000

const (
	tracksDesc = "track refs: library:id strings or {library,id} objects"
	pathsDesc  = "absolute files or folders, played through the built-in file source"
	albumDesc  = "library:albumId, the album's tracks in order"
	listDesc   = "source id: its whole track list (with sort, artist as in browse.tracks), at most 5000 around index"
)

func RegisterPlayer(r *Registry, d *Deps) {
	r.Topics(player.TopicStatus, player.TopicPosition, player.TopicQueue, player.TopicError)
	// A new subscriber gets the current state right away instead of waiting
	// for the next change.
	r.Greet(func(send func(string, any)) {
		if err := d.Player.Snapshot(d.Ctx, func(st player.Status, q player.QueueSnapshot) {
			send(player.TopicStatus, st)
			send(player.TopicQueue, q)
		}); err != nil {
			log.Warnf("player: can't greet a new subscriber: %v", err)
		}
	})
	r.OnRequest(func(ctx context.Context) context.Context { return d.Player.Given(ctx) })
	r.Group("player", func(ctx context.Context, w *ConnWriter, req Request) { handlePlayer(ctx, w, req, *d) },
		MethodSpec{Name: "player.status", Desc: "Playback state, position, volume, modes and current track", Read: true},
		MethodSpec{Name: "player.play", Desc: "Replace the queue and play; with nothing given, resume. Files in paths whose tags can't be read are left out; the reply's skipped counts them", Params: []ParamSpec{Opt("tracks", tracksDesc), Opt("paths", pathsDesc), Opt("album", albumDesc), Opt("playlist", "library:playlistId, a server playlist"), Opt("library", listDesc), Opt("sort", "with source"), Opt("artist", "with source"), Opt("favorites", "true: every favorite track"), Opt("index", "queue index (with source or favorites: list row) to start at; that track plays also while blocked, without it the list starts at its first unblocked one"), Opt("shuffle", "true: shuffle these tracks; otherwise they play in order with shuffle off"), Opt("origin", "{kind,library,id,name,albums,shelf}: what the UI is playing (playlist, favorites, …); albums true when it is a list of albums, which shuffle orders by album; shelf the id of the shelf or page it was started from")}},
		MethodSpec{Name: "player.radio", Desc: "Replace the queue with the radio of a track and play: the track at once, the tracks like it follow when they arrive", Params: []ParamSpec{Req("library", ""), Req("id", "seed track id"), Opt("shelf", "the id of the shelf or page it was started from")}},
		MethodSpec{Name: "player.resume", Desc: "Play the saved queue from the saved position"},
		MethodSpec{Name: "player.shuffleFrom", Desc: "Replace the queue with shuffled tracks and play", Params: []ParamSpec{Req("from", "tracks|favorites|library|playlist"), Opt("name", "source or playlist name (or id)"), Opt("play", "false: fill the queue and stay paused"), Opt("stage", "true: fill the queue and load nothing until Play"), Opt("albums", "true: shuffle the order of the albums and keep each album in track order"), Opt("origin", "{kind,shelf}: only the shelf is taken, the id of the shelf or page it was started from")}},
		MethodSpec{Name: "player.shuffle", Desc: "Shuffle the queue, or restore its order", Params: []ParamSpec{Req("on", "true|false")}},
		MethodSpec{Name: "player.repeat", Desc: "Set the repeat mode", Params: []ParamSpec{Req("mode", "off|all|one")}},
		MethodSpec{Name: "player.pause", Desc: "Pause"},
		MethodSpec{Name: "player.toggle", Desc: "Play or pause"},
		MethodSpec{Name: "player.stop", Desc: "Stop and unload the current track"},
		MethodSpec{Name: "player.next", Desc: "Skip to the next track"},
		MethodSpec{Name: "player.previous", Desc: "Restart the track, or go back if it just started"},
		MethodSpec{Name: "player.seek", Desc: "Seek", Params: []ParamSpec{Req("position", "seconds"), Opt("relative", "true: seek by position instead of to it")}},
		MethodSpec{Name: "player.mute", Desc: "Mute or unmute; kept across restarts", Params: []ParamSpec{Opt("muted", "true|false; default: toggle")}},
		MethodSpec{Name: "player.sleep", Desc: "Sleep timer: stop after minutes, at the end of the track or a queue entry, or off; a cast receiver gets the queue only up to that entry, and an entry behind the current track clears the rule unless repeat all is on", Params: []ParamSpec{Opt("minutes", "1-1440"), Opt("mode", "afterEntry: stop when the queue entry at index ends"), Opt("index", "required with mode"), Opt("endOfTrack", "true: stop when the current track ends"), Opt("off", "true: cancel")}},
		MethodSpec{Name: "player.volume", Desc: "Set the volume", Params: []ParamSpec{Req("level", "0-100, 130 with volume boost"), Opt("relative", "true: change by level")}},
	)
	r.Group("queue", func(ctx context.Context, w *ConnWriter, req Request) { handleQueue(ctx, w, req, *d) },
		MethodSpec{Name: "queue.list", Desc: "The queue and the current index", Read: true},
		MethodSpec{Name: "queue.add", Desc: "Add tracks to the queue", Params: []ParamSpec{Opt("tracks", tracksDesc), Opt("paths", pathsDesc), Opt("album", albumDesc), Opt("playlist", "library:playlistId, a server playlist"), Opt("library", listDesc), Opt("sort", "with source"), Opt("artist", "with source"), Opt("favorites", "true: every favorite track"), Opt("next", "true: insert after the current track"), Opt("at", "insert at this queue index, clamped to the queue; not with next"), Opt("origin", "{kind,library,id,name,shelf}: where these tracks were queued from, kept with each of them for the listening history; the queue's own origin stays")}},
		MethodSpec{Name: "queue.remove", Desc: "Remove a queue entry", Params: []ParamSpec{Req("index", "")}},
		MethodSpec{Name: "queue.move", Desc: "Move a queue entry", Params: []ParamSpec{Req("from", ""), Req("to", "")}},
		MethodSpec{Name: "queue.jump", Desc: "Play the queue entry at index", Params: []ParamSpec{Req("index", "")}},
		MethodSpec{Name: "queue.clear", Desc: "Stop and empty the queue; it stops continuing, status continuing turns false", Params: []ParamSpec{Opt("keepCurrent", "true: keep the current track playing and drop the rest")}},
		MethodSpec{Name: "queue.continue", Desc: "Extend this queue endlessly, whatever autoContinue says, starting now; status continuing turns true. Mode off stops continuing for this queue", Params: []ParamSpec{Opt("mode", "similar|random|off; default similar")}},
		MethodSpec{Name: "queue.keepPlaying", Desc: "Turn Keep playing on or off: the autoContinue setting, back to what it was before; the running queue follows it", Params: []ParamSpec{Req("on", "true|false")}},
	)
}

var originKinds = map[string]bool{"track": true, "album": true, "playlist": true, "library": true, "favorites": true,
	"tracks": true, "adhoc": true, "artist": true, "genre": true, "view": true, "search": true, "history": true, "radio": true, "folder": true}

// tracksFrom gathers tracks from the tracks, paths, album and playlist
// params, in that order, or a whole list (library or favorites), and works
// out where they came from. An explicit origin param wins. A list is cut to
// maxListTracks around row index; skip is the rows cut before it.
func tracksFrom(ctx context.Context, p map[string]any, deps Deps, index int) ([]source.Track, player.Origin, int, int, error) {
	var tracks []source.Track
	var origin player.Origin
	var skip, skipped int
	var err error
	if Str(p, "library") != "" || params.BoolLoose(p, "favorites") {
		tracks, origin, skip, err = listFrom(ctx, p, deps, index)
	} else {
		tracks, origin, skipped, err = pickedFrom(ctx, p, deps)
	}
	if err != nil {
		return nil, origin, 0, 0, err
	}
	if o, ok, oerr := originParam(p); oerr != nil || ok {
		return tracks, o, skip, skipped, oerr
	}
	return tracks, origin, skip, skipped, nil
}

const maxOriginID = 512

// originParam is the origin the UI says it plays from, if it sent one.
func originParam(p map[string]any) (player.Origin, bool, error) {
	o, ok := p["origin"].(map[string]any)
	if text, isText := p["origin"].(string); isText {
		// The CLI sends the object as JSON text.
		ok = json.Unmarshal([]byte(text), &o) == nil
	}
	if !ok {
		return player.Origin{}, false, nil
	}
	kind := Str(o, "kind")
	if !originKinds[kind] {
		return player.Origin{}, false, fmt.Errorf("origin kind %q is unknown", kind)
	}
	shelf := Str(o, "shelf")
	if shelf != "" && !IsShelfID(shelf) {
		return player.Origin{}, false, errors.New("origin shelf is not a shelf id")
	}
	// Every queued item stores these two, so they are bounded.
	for _, field := range []string{"library", "id"} {
		if v := Str(o, field); len(v) > maxOriginID || strings.ContainsFunc(v, unicode.IsControl) {
			return player.Origin{}, false, fmt.Errorf("origin %s is too long or has control characters", field)
		}
	}
	return player.Origin{Kind: kind, Library: Str(o, "library"), ID: Str(o, "id"), Name: source.Clean(Str(o, "name")), Albums: params.BoolLoose(o, "albums"), Shelf: shelf}, true, nil
}

var shelfID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

// IsShelfID reports whether s can name a shelf or page.
func IsShelfID(s string) bool { return shelfID.MatchString(s) }

// OriginShelf is the shelf named by the origin param, for a play whose origin
// the daemon works out itself.
func OriginShelf(p map[string]any) (string, error) {
	o, _, err := originParam(p)
	return o.Shelf, err
}

func listFrom(ctx context.Context, p map[string]any, deps Deps, index int) ([]source.Track, player.Origin, int, error) {
	for _, k := range []string{"tracks", "paths", "album", "playlist"} {
		if p[k] != nil {
			return nil, player.Origin{}, 0, fmt.Errorf("library and favorites play a whole list; leave out %s", k)
		}
	}
	if params.BoolLoose(p, "favorites") {
		f, err := deps.Libraries.Favorites(ctx)
		tracks, skip := around(f.Tracks, index)
		return tracks, player.Origin{Kind: "favorites", Name: "Favorites"}, skip, err
	}
	lib := Str(p, "library")
	b, err := browser(deps, lib)
	if err != nil {
		return nil, player.Origin{}, 0, err
	}
	tracks, skip, err := listTracks(ctx, b, p, index)
	origin := player.Origin{Kind: "library", Library: lib, ID: lib}
	if l, lerr := deps.Libraries.Library(ctx, lib); lerr == nil {
		origin.Name = l.Name
	}
	if artist := Str(p, "artist"); artist != "" {
		origin = player.Origin{Kind: "artist", Library: lib, ID: artist}
		if len(tracks) > 0 {
			origin.Name = tracks[0].Artist
		}
	}
	return tracks, origin, skip, err
}

// pathRef is the library track of an indexed file, so it gets the library's
// cover and marks; any other file plays from the built-in files library.
func pathRef(ctx context.Context, store *library.Store, path string) source.Ref {
	if ref, ok := store.TrackByPath(ctx, path); ok {
		return ref
	}
	return source.Ref{Library: local.FilesLibrary, ID: path}
}

func pickedFrom(ctx context.Context, p map[string]any, deps Deps) ([]source.Track, player.Origin, int, error) {
	var origin player.Origin
	rs, err := Refs(p, "tracks")
	if err != nil {
		return nil, origin, 0, err
	}
	paths := Strs(p, "paths")
	var pathRefs []source.Ref
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return nil, origin, 0, fmt.Errorf("path %q is not absolute", path)
		}
		files, err := local.Collect(ctx, filepath.Clean(path))
		if err != nil {
			return nil, origin, 0, err
		}
		for _, f := range files {
			pathRefs = append(pathRefs, pathRef(ctx, deps.Libraries.Store(), f))
		}
		if len(rs)+len(pathRefs) > maxPathTracks {
			return nil, origin, 0, fmt.Errorf("more than %d files; add a source for this folder instead", maxPathTracks)
		}
	}
	tracks, err := deps.Libraries.Tracks(ctx, rs)
	if err != nil {
		return nil, origin, 0, err
	}
	// A file with unreadable tags is left out instead of refusing the folder.
	found, skipped := resolveEach(ctx, deps, pathRefs)
	tracks = append(tracks, found...)
	switch {
	case len(paths) == 0 || len(tracks) > 0:
	case len(pathRefs) == 0:
		return nil, origin, 0, errors.New("no audio files in these folders")
	default:
		return nil, origin, 0, errors.New("none of these files could be read")
	}
	switch {
	case len(tracks) == 1 && len(paths) == 0:
		origin = player.Origin{Kind: "track", Library: tracks[0].Library, ID: tracks[0].ID, Name: tracks[0].Title}
	case len(paths) == 1:
		origin = player.Origin{Kind: "adhoc", Name: filepath.Base(paths[0])}
	case len(tracks) > 0:
		origin = player.Origin{Kind: "adhoc"}
	}
	if album := Str(p, "album"); album != "" {
		lib, id, ok := strings.Cut(album, ":")
		if !ok {
			return nil, origin, 0, fmt.Errorf("album %q is not library:id", album)
		}
		b, err := browser(deps, lib)
		if err != nil {
			return nil, origin, 0, err
		}
		a, err := b.Album(ctx, id)
		if err != nil {
			return nil, origin, 0, err
		}
		if len(tracks) == 0 {
			origin = player.Origin{Kind: "album", Library: lib, ID: id, Name: a.Name}
		} else {
			origin = player.Origin{Kind: "adhoc"}
		}
		tracks = append(tracks, a.Tracks...)
	}
	if ref := Str(p, "playlist"); ref != "" {
		lib, id, ok := strings.Cut(ref, ":")
		if !ok {
			return nil, origin, 0, fmt.Errorf("playlist %q is not library:id", ref)
		}
		pls, err := Capability[source.Playlists](deps.Libraries, lib, "server playlists")
		if err != nil {
			return nil, origin, 0, err
		}
		pl, err := pls.Playlist(ctx, id)
		if err != nil {
			return nil, origin, 0, err
		}
		if len(tracks) == 0 {
			origin = player.Origin{Kind: "playlist", Library: lib, ID: id, Name: pl.Name}
		} else {
			origin = player.Origin{Kind: "adhoc"}
		}
		tracks = append(tracks, pl.Tracks...)
	}
	return tracks, origin, skipped, nil
}

func handlePlayer(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	pl := deps.Player
	p := req.Params
	var err error
	var skipped int
	switch req.Method {
	case "player.status":
	case "player.play":
		var index int
		if index, err = Int(p, "index", 0); err != nil {
			break
		}
		// An index names the track the user chose; without one the list plays
		// from the top, past a blocked track.
		_, named := p["index"]
		if refs, ok, rerr := refsOnly(p); rerr != nil || ok {
			if err = rerr; err == nil {
				if !named {
					index = player.FromTop
				}
				err = playRefs(ctx, p, deps, refs, index)
			}
			break
		}
		var tracks []source.Track
		var origin player.Origin
		var skip int
		var terr error
		tracks, origin, skip, skipped, terr = tracksFrom(ctx, p, deps, index)
		if err = terr; err != nil {
			break
		}
		if len(tracks) == 0 {
			err = pl.Resume(ctx)
			break
		}
		if params.BoolLoose(p, "shuffle") {
			err = pl.PlayShuffled(ctx, tracks, origin, player.StartPlaying)
			break
		}
		start := index - skip
		// One track named alone is the track the user chose.
		if !named && len(tracks) > 1 {
			start = player.FromTop
		}
		err = pl.Play(ctx, tracks, start, origin)
	case "player.radio":
		err = playRadio(ctx, p, deps)
	case "player.resume":
		err = pl.Resume(ctx)
	case "player.shuffleFrom":
		sh, serr := deps.Libraries.PickSource(ctx, Str(p, "from"), Str(p, "name"), params.BoolLoose(p, "albums"))
		if serr != nil {
			err = serr
			break
		}
		err = startShuffle(ctx, pl, sh, p)
	case "player.shuffle":
		on, ok := Bool(p, "on")
		if !ok {
			err = errors.New("on must be true or false")
			break
		}
		err = pl.SetShuffle(ctx, on)
	case "player.repeat":
		err = pl.SetRepeat(ctx, Str(p, "mode"))
	case "player.pause":
		err = pl.Pause(ctx)
	case "player.toggle":
		err = pl.Toggle(ctx)
	case "player.stop":
		err = pl.Stop(ctx)
	case "player.next":
		err = pl.Next(ctx)
	case "player.previous":
		err = pl.Previous(ctx)
	case "player.seek":
		pos, ok, perr := Num(p, "position")
		switch {
		case perr != nil:
			err = perr
		case !ok:
			err = errors.New("missing position")
		default:
			err = pl.Seek(ctx, pos, params.BoolLoose(p, "relative"))
		}
	case "player.mute":
		st, _ := pl.Status(ctx)
		muted := !st.Muted
		if _, ok := p["muted"]; ok {
			muted = params.BoolLoose(p, "muted")
		}
		err = pl.SetMute(ctx, muted)
	case "player.sleep":
		minutes, ok, perr := Num(p, "minutes")
		switch {
		case perr != nil:
			err = perr
		case params.BoolLoose(p, "off"):
			err = pl.SetSleep(ctx, player.SleepOff, 0)
		case Str(p, "mode") == player.SleepAfterEntry:
			var i int
			if i, err = Int(p, "index", -1); err == nil {
				err = pl.SetSleepAfter(ctx, i)
			}
		case params.BoolLoose(p, "endOfTrack"):
			err = pl.SetSleep(ctx, player.SleepEndOfTrack, 0)
		case ok:
			err = pl.SetSleep(ctx, player.SleepTimer, time.Duration(minutes*float64(time.Minute)))
		default:
			err = errors.New("give minutes, endOfTrack=true, mode=afterEntry with index, or off=true")
		}
	case "player.volume":
		level, ok, perr := Num(p, "level")
		switch {
		case perr != nil:
			err = perr
		case !ok:
			err = errors.New("missing level")
		default:
			err = pl.SetVolume(ctx, level, params.BoolLoose(p, "relative"))
		}
	}
	if err != nil {
		switch req.Method {
		// These may look their tracks up on a server.
		case "player.play", "player.radio", "player.shuffleFrom":
			respondErr(w, req.ID, err)
		default:
			respondLocal(w, req.ID, err)
		}
		return
	}
	st, err := pl.Status(ctx)
	if err != nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	w.Respond(req.ID, struct {
		player.Status
		Skipped int `json:"skipped,omitempty"`
	}{st, skipped})
}

func handleQueue(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	pl := deps.Player
	p := req.Params
	var err error
	switch req.Method {
	case "queue.list":
	case "queue.add":
		tracks, _, _, _, terr := tracksFrom(ctx, p, deps, 0)
		if err = terr; err == nil {
			if len(tracks) == 0 {
				err = errors.New("nothing to add")
				break
			}
			err = enqueue(ctx, pl, p, tracks)
		}
	case "queue.remove":
		var i int
		if i, err = Int(p, "index", -1); err == nil {
			err = pl.Remove(ctx, i)
		}
	case "queue.move":
		from, ferr := Int(p, "from", -1)
		to, terr := Int(p, "to", -1)
		if err = errors.Join(ferr, terr); err == nil {
			err = pl.Move(ctx, from, to)
		}
	case "queue.jump":
		var i int
		if i, err = Int(p, "index", -1); err == nil {
			err = pl.Jump(ctx, i)
		}
	case "queue.clear":
		err = pl.Clear(ctx, params.BoolLoose(p, "keepCurrent"))
	case "queue.continue":
		err = pl.Continue(ctx, cmp.Or(Str(p, "mode"), player.ContinueSimilar))
	case "queue.keepPlaying":
		err = keepPlaying(ctx, deps, p["on"])
	}
	if err != nil {
		if req.Method == "queue.add" {
			respondErr(w, req.ID, err)
		} else {
			respondLocal(w, req.ID, err)
		}
		return
	}
	q, err := pl.Queue(ctx)
	if err != nil {
		w.RespondError(req.ID, err.Error())
		return
	}
	w.Respond(req.ID, q)
}

// keepPlaying turns the autoContinue setting on, to what it was before, or
// off, and has the running queue follow it.
func keepPlaying(ctx context.Context, deps Deps, v any) error {
	on, err := settings.Bool("on", v)
	if err != nil {
		return err
	}
	mode := player.ContinueOff
	if on {
		mode = deps.Settings.Get().AutoContinueLast
	}
	if _, err := SetSettings(ctx, deps, map[string]any{"autoContinue": mode}); err != nil {
		return err
	}
	return deps.Player.FollowSetting(ctx)
}

// enqueue adds at the index "at" when given, so Undo can put entries back in
// two calls whatever the queue length; otherwise appends or plays next.
func enqueue(ctx context.Context, pl *player.Player, p map[string]any, tracks []source.Track) error {
	at, hasAt, err := Num(p, "at")
	next := params.BoolLoose(p, "next")
	origin, given, oerr := originParam(p)
	var from *player.Origin
	if given {
		from = &origin
	}
	switch {
	case oerr != nil:
		return oerr
	case err != nil:
		return err
	case hasAt && next:
		return errors.New("give at or next, not both")
	case hasAt:
		return pl.InsertFrom(ctx, tracks, int(at), from)
	}
	return pl.EnqueueFrom(ctx, tracks, next, from)
}

// refsOnly reports a play of nothing but track refs, longer than what
// resolves before playback starts: those play while the rest resolves.
func refsOnly(p map[string]any) ([]source.Ref, bool, error) {
	for _, k := range []string{"paths", "album", "playlist", "library", "favorites"} {
		if p[k] != nil {
			return nil, false, nil
		}
	}
	refs, err := Refs(p, "tracks")
	if err != nil {
		return nil, false, err
	}
	if len(refs) > maxListTracks {
		return nil, false, fmt.Errorf("more than %d tracks; play the source or playlist instead", maxListTracks)
	}
	return refs, len(refs) > 1, nil
}

func playRefs(ctx context.Context, p map[string]any, deps Deps, refs []source.Ref, index int) error {
	origin, ok, err := originParam(p)
	if err != nil {
		return err
	}
	if !ok {
		origin = player.Origin{Kind: "adhoc"}
	}
	return deps.Player.PlayRefs(ctx, refs, index, origin, params.BoolLoose(p, "shuffle"), func(ctx context.Context, refs []source.Ref) ([]source.Track, int) {
		return resolveEach(ctx, deps, refs)
	})
}

func playRadio(ctx context.Context, p map[string]any, deps Deps) error {
	ref := source.Ref{Library: Str(p, "library"), ID: Str(p, "id")}
	shelf := Str(p, "shelf")
	switch {
	case ref.Library == "" || ref.ID == "":
		return errors.New("library and id are required")
	case shelf != "" && !IsShelfID(shelf):
		return errors.New("shelf is not a shelf id")
	}
	rd, err := Capability[source.Radio](deps.Libraries, ref.Library, "radio")
	if err != nil {
		return err
	}
	seeds, err := deps.Libraries.Tracks(ctx, []source.Ref{ref})
	if err != nil {
		return err
	}
	seed := seeds[0]
	origin := player.Origin{Kind: "radio", Library: ref.Library, ID: ref.ID, Name: seed.Title, Shelf: shelf}
	return deps.Player.PlayRadio(ctx, seed, origin, func(ctx context.Context) ([]source.Track, error) {
		ctx, cancel := context.WithTimeout(source.WithPriority(ctx, source.PriorityForeground), catalogTimeout)
		defer cancel()
		tracks, err := rd.Radio(ctx, ref.ID, defaultRadioTracks)
		if err != nil {
			return nil, err
		}
		rest := slices.DeleteFunc(slices.Clone(tracks), func(t source.Track) bool { return t.ID == ref.ID })
		deps.Libraries.Overlay(ctx, &rest)
		return rest, nil
	})
}

// resolveEach resolves refs, leaving out those that fail.
func resolveEach(ctx context.Context, deps Deps, refs []source.Ref) ([]source.Track, int) {
	tracks, errs := deps.Libraries.Resolve(ctx, refs)
	out := make([]source.Track, 0, len(refs))
	var first error
	for i, err := range errs {
		if err != nil {
			first = cmp.Or(first, err)
			continue
		}
		out = append(out, tracks[i])
	}
	if first != nil {
		log.Warnf("player: %d of %d tracks couldn't be resolved, first: %v", len(refs)-len(out), len(refs), first)
	}
	return out, len(refs) - len(out)
}

// startShuffle plays a shuffle source, or with "play": false only queues it
// and leaves the first track paused.
func startShuffle(ctx context.Context, pl *player.Player, sh library.Shuffle, p map[string]any) error {
	shelf, err := OriginShelf(p)
	if err != nil {
		return err
	}
	sh.Origin.Shelf = shelf
	mode := player.StartPlaying
	if play, given := Bool(p, "play"); given && !play {
		mode = player.StartPaused
	}
	if params.BoolLoose(p, "stage") {
		mode = player.StartStaged
	}
	if sh.Feed != nil {
		return pl.PlayFeed(ctx, sh.Feed, sh.Origin, mode)
	}
	return pl.PlayShuffled(ctx, sh.Tracks, sh.Origin, mode)
}
