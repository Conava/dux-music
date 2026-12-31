package ipc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/logtext"
	"github.com/duxlabs-dev/dux-music/core/internal/pendingmarks"
	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const defaultSearchLimit = 20

// remote says a library's calls go to a server.
func remote(deps Deps, lib string) bool {
	if lib == "" {
		return false
	}
	src, err := deps.Libraries.Get(lib)
	if err != nil {
		return false
	}
	_, ok := src.(source.Pinger)
	return ok
}

func browser(deps Deps, lib string) (source.Browser, error) {
	return deps.Libraries.Browser(deps.Ctx, lib)
}

func RegisterLibraries(r *Registry, d *Deps) {
	r.Topics(library.TopicLibraries, TopicPlaylists)
	r.Group("libraries", func(ctx context.Context, w *ConnWriter, req Request) { handleLibraries(ctx, w, req, *d) },
		MethodSpec{Name: "libraries.list", Desc: "Configured sources with capabilities and errors", Read: true},
		MethodSpec{Name: "libraries.kinds", Desc: "Source kinds that can be added: local (folders), subsonic ((Open)Subsonic), jellyfin, ytmusic (YouTube Music)", Read: true},
		MethodSpec{Name: "libraries.quickConnectKinds", Desc: "The kinds that sign in with Quick Connect", Read: true},
		MethodSpec{Name: "libraries.add", Desc: "Add a source; a local one is scanned right away", Params: []ParamSpec{Req("kind", "one of libraries.kinds"), Req("name", ""), Opt("folders", "local: absolute folders"), Opt("subfolders", "local: true|false, read folders below each folder; default true"), Opt("url", "server address"), Opt("username", "server account"), Opt("password", "server password; stored in the keyring"), Opt("auth", "(Open)Subsonic: auto|token|password|apiKey"), Opt("session", "browser sign-in: a ticket from libraries.importSession, instead of url, username and password; name defaults to the kind's"), Opt("anonymous", "true|false: a browser sign-in kind without an account (libraries.sessionKinds says which); no session is stored, hearts stay in the app; instead of session"), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "full path of a PKCS #12 file (.p12, .pfx)"), Opt("clientCertPassword", "stored in the keyring"), Opt("headers", headersDesc)}},
		MethodSpec{Name: "libraries.remove", Desc: "Remove a source and its index", Params: []ParamSpec{Req("library", "")}},
		MethodSpec{Name: "libraries.scan", Desc: "Rescan a source or sync a server's catalog; progress on the libraries topic. A sync that would remove much of the app's copy (the server lists no tracks, under half of them, or under half of the favorites) removes nothing and sends a scanConfirm event with tracks and favorites to remove; confirm=true runs it again and lets it through", Params: []ParamSpec{Req("library", ""), Opt("confirm", "true|false: let a sync remove what scanConfirm reported; default false"), Opt("tracks", "with confirm: the tracks scanConfirm reported; a sync that would remove more asks again"), Opt("favorites", "with confirm: the favorites scanConfirm reported; a sync that would remove more asks again")}},
		MethodSpec{Name: "libraries.ping", Desc: "Check a remote source's server", Params: []ParamSpec{Req("library", "")}, Read: true},
		MethodSpec{Name: "libraries.update", Desc: "Rename a source or change its folders, server, password or browser session", Params: []ParamSpec{Req("library", ""), Opt("name", ""), Opt("folders", "local: absolute folders, replacing the old ones"), Opt("subfolders", "local: true|false, read folders below each folder"), Opt("url", ""), Opt("username", ""), Opt("password", "stored in the keyring"), Opt("auth", "(Open)Subsonic: auto|token|password|apiKey"), Opt("session", "browser sign-in again: a ticket from libraries.importSession; also signs in a source added without an account"), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "with another server: full path of its PKCS #12 file"), Opt("clientCertPassword", "stored in the keyring"), Opt("headers", "with another server: "+headersDesc)}},
		MethodSpec{Name: "libraries.setEnabled", Desc: "Turn a source on or off", Params: []ParamSpec{Req("library", ""), Req("enabled", "true|false")}},
		MethodSpec{Name: "libraries.setOptions", Desc: "Change a source's options; answers the source", Params: []ParamSpec{Req("library", ""), Opt("syncFavorites", "true|false: take the service's likes and send hearts to it; off keeps hearts in the app and still reads the followed artists"), Opt("hideAI", "true|false: hide AI-generated music from what the service suggests or finds (YouTube Music); default true"), Opt("syncQueue", "true|false: keep the play queue on the server for other devices ((Open)Subsonic); default true"), Opt("preferSongs", "true|false: play the song in place of a music video in radios and autoplay (YouTube Music); default true")}},
		MethodSpec{Name: "libraries.retry", Desc: "Check an unavailable source again now", Params: []ParamSpec{Req("library", "")}},
		MethodSpec{Name: "libraries.quickConnect", Desc: "Request a Quick Connect code for a new source (kind, url, name) or to sign in again to one (library); the source is added or updated once the code is approved, reported by a quickConnect event", Params: []ParamSpec{Opt("library", "sign in again to this source"), Opt("kind", "a server kind from libraries.kinds"), Opt("url", ""), Opt("name", ""), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "full path of a PKCS #12 file (.p12, .pfx)"), Opt("clientCertPassword", "stored in the keyring"), Opt("headers", headersDesc)}},
		MethodSpec{Name: "libraries.quickConnectCancel", Desc: "Stop waiting for a Quick Connect approval", Params: []ParamSpec{Req("session", "from libraries.quickConnect")}},
		MethodSpec{Name: "libraries.probe", Desc: "Check that a server address answers like the kind, without signing in", Params: []ParamSpec{Req("kind", "a server kind from libraries.kinds"), Req("url", ""), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "full path of a PKCS #12 file (.p12, .pfx)"), Opt("clientCertPassword", "stored in the keyring"), Opt("headers", headersDesc)}, Read: true},
		MethodSpec{Name: "libraries.test", Desc: "Ping a server without adding it", Params: []ParamSpec{Opt("library", "editing: reach the server as this source does while the host is unchanged"), Req("kind", "a server kind from libraries.kinds"), Req("url", ""), Opt("username", ""), Opt("password", ""), Opt("auth", "(Open)Subsonic: auto|token|password|apiKey"), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "full path of a PKCS #12 file (.p12, .pfx)"), Opt("clientCertPassword", "stored in the keyring"), Opt("headers", headersDesc)}, Read: true},
		MethodSpec{Name: "libraries.setConnection", Desc: "Change how a server is reached: a second address, an accepted certificate, a client certificate, an extra request header", Params: []ParamSpec{Req("library", ""), Opt("secondAddress", "used when the first doesn't answer; empty removes it"), Opt("certificate", "host:port of an address whose certificate to accept; with an empty fingerprint it is forgotten"), Opt("fingerprint", fingerprintDesc), Opt("clientCert", "full path of a PKCS #12 file (.p12, .pfx); empty removes it"), Opt("clientCertPassword", "stored in the keyring"), Opt("header", "name of an extra request header"), Opt("value", "its value, stored in the keyring; empty removes the header"), Opt("useHere", "true: use the plain first address on the current network")}},
	)
	r.Group("browse", func(ctx context.Context, w *ConnWriter, req Request) { handleBrowse(ctx, w, req, *d) },
		MethodSpec{Name: "browse.artists", Desc: "Artists of a source", Params: []ParamSpec{Req("library", "")}, Read: true},
		MethodSpec{Name: "browse.albums", Desc: "Albums of a source or one artist", Params: []ParamSpec{Req("library", ""), Opt("artist", "artist id")}, Read: true},
		MethodSpec{Name: "browse.album", Desc: "An album with its tracks", Params: []ParamSpec{Req("library", ""), Req("id", "album id")}, Read: true},
		MethodSpec{Name: "browse.folders", Desc: "One folder of a local source: its folders and tracks, from the index", Params: []ParamSpec{Req("library", ""), Opt("path", "root/folder/folder as an earlier answer gave it; default the list of roots"), Opt("query", "list what below the folder matches instead"), Opt("all", "true: the refs of every track below, in folder order")}, Read: true},
		MethodSpec{Name: "browse.tracks", Desc: "One page of all tracks of a source", Params: []ParamSpec{Req("library", ""), Opt("offset", "default 0"), Opt("limit", "1-1000, default 500"), Opt("sort", "title|album|year|added; default album artist, album, track"), Opt("artist", "artist id: only this artist's tracks, album by album")}, Read: true},
		MethodSpec{Name: "browse.items", Desc: "Tracks, albums and artists of an indexed source by id, as its lists show them; what is gone is left out. moves is browse.albumMoves", Params: []ParamSpec{Req("library", ""), Opt("tracks", "track ids"), Opt("albums", "album ids"), Opt("artists", "artist ids")}, Read: true},
		MethodSpec{Name: "browse.search", Desc: "Search one source", Params: []ParamSpec{Req("library", ""), Req("query", ""), Opt("limit", "per kind, default 20")}, Read: true},
		MethodSpec{Name: "browse.details", Desc: "Everything known about a track or album: its fields plus file, format, tags, ReplayGain, cache", Params: []ParamSpec{Req("library", ""), Req("kind", "track|album"), Req("id", "track id or album id")}, Read: true},
		MethodSpec{Name: "browse.cover", Desc: "Local file path of cover art", Params: []ParamSpec{Req("library", ""), Req("id", "coverId"), Opt("size", "pixels, if the server scales")}, Read: true},
		MethodSpec{Name: "browse.recent", Desc: "Recently added across all enabled sources, newest first: albums, and songs that came alone", Params: []ParamSpec{Opt("limit", "1-500, default 100")}, Read: true},
		MethodSpec{Name: "browse.albumMoves", Desc: "Ids of albums a scan merged, each mapped to the album it is now", Params: []ParamSpec{Req("library", "")}, Read: true},
	)
	r.Group("playlists", func(ctx context.Context, w *ConnWriter, req Request) { handlePlaylists(ctx, w, req, *d) },
		MethodSpec{Name: "playlists.list", Desc: "Server playlists of a source", Params: []ParamSpec{Req("library", "")}, Read: true},
		MethodSpec{Name: "playlists.get", Desc: "A server playlist with its tracks", Params: []ParamSpec{Req("library", ""), Req("id", ""), Opt("first", firstDesc)}, Read: true},
		MethodSpec{Name: "playlists.create", Desc: "Create a server playlist", Params: []ParamSpec{Req("library", ""), Req("name", ""), Opt("tracks", "track ids in that source"), Opt("reason", EditReasonDesc)}},
		MethodSpec{Name: "playlists.update", Desc: "Rename or edit a server playlist", Params: []ParamSpec{Req("library", ""), Req("id", ""), Opt("name", ""), Opt("add", "track ids to append"), Opt("remove", "positions to remove"), Opt("expect", expectDesc), Opt("reason", EditReasonDesc), Opt("duplicates", DuplicatesDesc)}},
		MethodSpec{Name: "playlists.move", Desc: "Move a track within a server playlist", Params: []ParamSpec{Req("library", ""), Req("id", ""), Req("from", "position"), Req("to", "position"), Opt("expect", expectDesc)}},
		MethodSpec{Name: "playlists.delete", Desc: "Delete a server playlist", Params: []ParamSpec{Req("library", ""), Req("id", "")}},
		MethodSpec{Name: "playlists.sharing", Desc: "Who can see an own server playlist", Params: []ParamSpec{Req("library", ""), Req("id", "")}, Read: true},
		MethodSpec{Name: "playlists.setVisibility", Desc: "Change who can see an own server playlist", Params: []ParamSpec{Req("library", ""), Req("id", ""), Req("visibility", "private|unlisted|public")}},
		MethodSpec{Name: "playlists.createInvite", Desc: "Create a link that lets others add to a server playlist", Params: []ParamSpec{Req("library", ""), Req("id", ""), Opt("unlist", "true: make a private playlist unlisted, which a link needs")}},
		MethodSpec{Name: "playlists.withdrawInvite", Desc: "Stop a server playlist's invite link", Params: []ParamSpec{Req("library", ""), Req("id", "")}},
	)
}

// RegisterCopies adds the methods about a song that several libraries have.
func RegisterCopies(r *Registry, d *Deps) {
	song := []ParamSpec{Req("library", "the song's source"), Req("id", ""), Opt("title", "for a song that is in no index or queue"), Opt("artist", ""), Opt("artists", "names as a JSON list"), Opt("album", ""), Opt("duration", "seconds")}
	r.Group("tracks", func(ctx context.Context, w *ConnWriter, req Request) {
		Reply(w, req.ID)(handleCopies(ctx, req.Method, req.Params, *d))
	},
		MethodSpec{Name: "tracks.copies", Desc: "The sources a song can play from, the one that plays marked; empty when only one has it", Params: song, Read: true},
		MethodSpec{Name: "tracks.pickCopy", Desc: "Play a song from another source's copy from now on; a playing song goes on there", Params: append(slices.Clone(song), Req("from", "a source of tracks.copies"))},
	)
}

type copyInfo struct {
	Library string `json:"library"`
	ID      string `json:"id"`
	Format  string `json:"format,omitempty"`
	Bitrate int    `json:"bitrate,omitempty"`
	Plays   bool   `json:"plays"`
}

func handleCopies(ctx context.Context, method string, p map[string]any, deps Deps) (any, error) {
	entry, err := copiesEntry(ctx, p, deps)
	if err != nil {
		return nil, err
	}
	if method == "tracks.pickCopy" {
		from := Str(p, "from")
		if err := deps.Libraries.PickCopy(ctx, entry, from); err != nil {
			return nil, err
		}
		versions, err := deps.Libraries.Versions(ctx, entry)
		if err != nil {
			return nil, err
		}
		refs := make([]source.Ref, len(versions))
		for i, v := range versions {
			refs[i] = v.Ref()
		}
		if err := deps.Player.Repick(ctx, refs, true); err != nil {
			return nil, err
		}
		return map[string]string{"library": from}, nil
	}
	versions, err := deps.Libraries.Versions(ctx, entry)
	if err != nil {
		return nil, err
	}
	out := []copyInfo{}
	if len(versions) > 1 {
		for _, v := range versions {
			out = append(out, copyInfo{Library: v.Library, ID: v.ID, Format: v.Format, Bitrate: v.Bitrate, Plays: v.Plays})
		}
	}
	return map[string]any{"copies": out}, nil
}

// copiesEntry is the song asked about: as given, as queued, or as indexed. It
// never asks a library's service.
func copiesEntry(ctx context.Context, p map[string]any, deps Deps) (source.Track, error) {
	ref := source.Ref{Library: Str(p, "library"), ID: Str(p, "id")}
	if ref.Library == "" || ref.ID == "" {
		return source.Track{}, errors.New("library and id are required")
	}
	if title := Str(p, "title"); title != "" {
		t := source.Track{Library: ref.Library, ID: ref.ID, Title: title, Artist: Str(p, "artist"), Album: Str(p, "album")}
		t.Duration, _ = strconv.ParseFloat(fmt.Sprint(p["duration"]), 64)
		names, _ := p["artists"].([]any)
		for _, n := range names {
			if name, ok := n.(string); ok && name != "" {
				t.Artists = append(t.Artists, source.ArtistRef{Name: name})
			}
		}
		return t, nil
	}
	queue, err := deps.Player.Queue(ctx)
	if err != nil {
		return source.Track{}, err
	}
	for _, it := range queue.Items {
		if it.Track.Ref() == ref {
			return it.Track, nil
		}
	}
	row, err := deps.Libraries.Store().Track(ctx, ref.Library, ref.ID)
	return row.Track, err
}

// preferLibrary takes a changed preference: the choices made per song go, and
// the next song is looked up again.
func preferLibrary(ctx context.Context, deps Deps, id string) error {
	deps.Libraries.SetPreferred(id)
	if err := deps.Libraries.ForgetPicks(ctx); err != nil {
		return err
	}
	return deps.Player.Repick(ctx, nil, false)
}

const headersDesc = "extra request headers as {name: value}, stored in the keyring"

const fingerprintDesc = "SHA-256 fingerprint of a certificate that isn't publicly trusted, to accept it"

func handleLibraries(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	lib := Str(p, "library")
	// answer words the failures of the methods that reach a server only for
	// some libraries.
	answer := Reply
	if remote(deps, lib) || req.Method == "libraries.add" && p["folders"] == nil {
		answer = replyServer
	}
	switch req.Method {
	case "libraries.list":
		Reply(w, req.ID)(deps.Libraries.List(ctx))
	case "libraries.kinds":
		w.Respond(req.ID, deps.Libraries.Kinds())
	case "libraries.quickConnectKinds":
		w.Respond(req.ID, deps.Libraries.QuickConnectKinds())
	case "libraries.add":
		config, secrets := libraryParams(p, false)
		if _, server := config["url"]; server {
			if err := connectionParams(p).Apply(config, secrets); err != nil {
				respondErr(w, req.ID, err)
				return
			}
		}
		kind, name, ticket := Str(p, "kind"), Str(p, "name"), Str(p, "session")
		if err := kindOnlyParams(deps.KindOptions, p, config, kind); err != nil {
			respondErr(w, req.ID, err)
			return
		}
		anonymous, err := anonymousParam(p, ticket)
		if err != nil {
			respondErr(w, req.ID, err)
			return
		}
		if ticket != "" || anonymous {
			var spec source.SessionSpec
			if anonymous {
				spec, err = withoutAccount(deps, kind, config)
			} else {
				spec, err = applySession(deps, ticket, kind, config, secrets, true)
			}
			if err != nil {
				respondErr(w, req.ID, err)
				return
			}
			name = cmp.Or(name, spec.DefaultName)
		}
		added, err := deps.Libraries.Add(ctx, kind, name, config, secrets)
		if err == nil {
			sessions.drop(ticket)
			deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "changed"})
			if _, serr := Capability[source.Scanner](deps.Libraries, added.ID, "scanning"); serr == nil {
				go scan(deps, added.ID, false)
			}
		}
		answer(w, req.ID)(added, err)
	case "libraries.remove":
		err := deps.Libraries.Remove(ctx, lib)
		if err == nil {
			deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "changed"})
			deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "removed", "library": lib})
			// The reply doesn't wait for the next track to resolve.
			go func() {
				if derr := deps.Player.DropLibrary(context.WithoutCancel(ctx), lib); derr != nil {
					log.Warnf("queue tracks of removed library %s: %v", lib, derr)
				}
			}()
		}
		ReplyOK(w, req.ID, err)
	case "libraries.scan":
		if err := deps.Libraries.CanScan(lib); err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		var told *library.ClearPending
		if confirm, _ := Bool(p, "confirm"); confirm {
			tracks, _ := Int(p, "tracks", 0)
			favorites, _ := Int(p, "favorites", 0)
			told = &library.ClearPending{Tracks: tracks, Favorites: favorites}
		}
		go scanAs(deps, lib, false, told)
		w.Respond(req.ID, map[string]bool{"started": true})
	case "libraries.ping":
		pinger, err := Capability[source.Pinger](deps.Libraries, lib, "ping")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		replyServer(w, req.ID)(pinger.Ping(ctx))
	case "libraries.update":
		config, secrets := libraryParams(p, true)
		ticket := Str(p, "session")
		if _, ok := p[source.ConfigSubfolders]; ok {
			existing, err := deps.Libraries.Library(ctx, lib)
			if err == nil {
				err = kindOnlyParams(deps.KindOptions, p, config, existing.Kind)
			}
			if err != nil {
				respondErr(w, req.ID, err)
				return
			}
		}
		signsIn := false
		if ticket != "" {
			existing, err := deps.Libraries.Library(ctx, lib)
			if err == nil {
				signsIn, _ = existing.Config[source.ConfigAnonymous].(bool)
				_, err = applySession(deps, ticket, existing.Kind, config, secrets, false)
			}
			if err != nil {
				respondErr(w, req.ID, err)
				return
			}
		}
		if err := connectionParams(p).Apply(config, secrets); err != nil {
			respondErr(w, req.ID, err)
			return
		}
		updated, err := deps.Libraries.Update(ctx, lib, Str(p, "name"), config, secrets)
		if err == nil && ticket != "" {
			sessions.drop(ticket)
		}
		if err == nil && signsIn {
			updated = syncAfterSignIn(ctx, deps, updated)
		}
		answer(w, req.ID)(updated, err)
	case "libraries.setEnabled":
		enabled, ok := Bool(p, "enabled")
		if !ok {
			w.RespondError(req.ID, "enabled must be true or false")
			return
		}
		ReplyOK(w, req.ID, deps.Libraries.SetEnabled(ctx, lib, enabled))
	case "libraries.setOptions":
		setOptions(ctx, w, req, deps)
	case "libraries.retry":
		answer(w, req.ID)(deps.Libraries.Retry(ctx, lib))
	case "libraries.quickConnect":
		config, _ := libraryParams(p, false)
		secrets := map[string]string{}
		if lib == "" {
			if err := connectionParams(p).Apply(config, secrets); err != nil {
				respondErr(w, req.ID, err)
				return
			}
		}
		session, code, err := deps.Libraries.QuickConnectStart(ctx, lib, Str(p, "kind"), Str(p, "name"), config, secrets)
		replyServer(w, req.ID)(map[string]string{"session": session, "code": code}, err)
	case "libraries.quickConnectCancel":
		deps.Libraries.QuickConnectCancel(Str(p, "session"))
		ReplyOK(w, req.ID, nil)
	case "libraries.probe":
		replyServer(w, req.ID)(deps.Libraries.ProbeAddress(ctx, Str(p, "kind"), Str(p, "url"), connectionParams(p)))
	case "libraries.setConnection":
		change := connectionChange(p)
		err := deps.Libraries.SetConnection(ctx, lib, change)
		saved := connectionSaved{OK: err == nil}
		// Saved, but the address the user just typed doesn't work.
		if err == nil && change.SecondAddress != nil && *change.SecondAddress != "" {
			if problem := deps.Libraries.SecondAddressProblem(lib); problem != nil {
				warning := serverReply(problem)
				saved.Warning = &warning
			}
		}
		replyServer(w, req.ID)(saved, err)
	case "libraries.test":
		config, secrets := libraryParams(p, true)
		if lib != "" {
			replyServer(w, req.ID)(deps.Libraries.TestLibrary(ctx, lib, Str(p, "kind"), config, secrets))
			return
		}
		if err := connectionParams(p).Apply(config, secrets); err != nil {
			respondErr(w, req.ID, err)
			return
		}
		replyServer(w, req.ID)(deps.Libraries.Test(ctx, Str(p, "kind"), config, secrets))
	}
}

// setOptions changes the options a library has: Sync favorites, hiding
// AI-generated music and preferring songs. Switching Sync favorites on queues the hearts set while
// it was off, sends them, and then reads the service's likes.
func setOptions(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	lib := Str(req.Params, "library")
	var o library.Options
	for key, dst := range map[string]**bool{"syncFavorites": &o.SyncFavorites, "hideAI": &o.HideAI, "syncQueue": &o.SyncQueue, "preferSongs": &o.PreferSongs} {
		if _, given := req.Params[key]; !given {
			continue
		}
		v, ok := Bool(req.Params, key)
		if !ok {
			w.RespondError(req.ID, key+" must be true or false")
			return
		}
		*dst = &v
	}
	if o.SyncFavorites == nil && o.HideAI == nil && o.SyncQueue == nil && o.PreferSongs == nil {
		w.RespondError(req.ID, "syncFavorites, hideAI, syncQueue or preferSongs is required")
		return
	}
	if err := applyOptions(ctx, deps, lib, o); err != nil {
		respondErr(w, req.ID, err)
		return
	}
	infos, err := deps.Libraries.List(ctx)
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	for _, info := range infos {
		if info.ID == lib {
			w.Respond(req.ID, info)
			return
		}
	}
	w.RespondError(req.ID, "source "+lib+" not found")
}

// applyOptions stores a library's options. Sync favorites switched on sends
// the hearts set while it was off and reads the service's likes.
func applyOptions(ctx context.Context, deps Deps, lib string, o library.Options) error {
	// One a second, however many there are: a burst of likes is what an account
	// gets blocked for.
	if deps.Marks != nil {
		o.Owe = func(send []library.MarkRef) error {
			fav := true
			owed := make([]pendingmarks.Change, len(send))
			for i, m := range send {
				owed[i] = pendingmarks.Change{Library: lib, Kind: m.Kind, ID: m.ID, Favorite: &fav}
			}
			if len(owed) == 0 {
				return nil
			}
			return deps.Marks.AddPaced(owed)
		}
	}
	if _, err := deps.Libraries.SetOptions(ctx, lib, o); err != nil {
		return err
	}
	if o.SyncFavorites != nil && *o.SyncFavorites {
		queueOwedDislikes(deps, lib)
		go func() {
			FlushMarks(deps.Ctx, deps)
			ctx, cancel := context.WithTimeout(deps.Ctx, library.CheckTimeout)
			defer cancel()
			if err := deps.Libraries.RefreshFavorites(ctx, lib); err != nil {
				log.Warnf("read the likes of %s: %v", lib, err)
			}
		}()
	}
	return nil
}

// syncAfterSignIn switches Sync favorites on for a library that was used
// without an account, where the add had switched it off: there was no service
// to take the hearts. A source that keeps no favorites stays as it is.
func syncAfterSignIn(ctx context.Context, deps Deps, lib source.Library) source.Library {
	on := true
	if err := applyOptions(ctx, deps, lib.ID, library.Options{SyncFavorites: &on}); err != nil {
		log.Warnf("sync the favorites of %s: %v", lib.Name, err)
		return lib
	}
	if fresh, err := deps.Libraries.Library(ctx, lib.ID); err == nil {
		return fresh
	}
	return lib
}

// applySession lays a sign-in ticket over the config and secrets of an add
// (withURL) or an update. The ticket stays valid until the call succeeds.
func applySession(deps Deps, ticket, kind string, config map[string]any, secrets map[string]string, withURL bool) (source.SessionSpec, error) {
	spec, ok := deps.Libraries.SessionSpec(kind)
	if !ok {
		return spec, fmt.Errorf("kind %q has no browser sign-in", kind)
	}
	s, err := ticketFor(ticket, kind)
	if err != nil {
		return spec, err
	}
	if s.unchosen {
		return spec, library.Reason{Code: codeAccountNeeded, Message: "Choose an account first"}
	}
	for k, v := range sessionConfig(spec, s, withURL) {
		config[k] = v
	}
	// A sign-in makes a library used without an account the account's.
	if !withURL {
		config[source.ConfigAnonymous] = nil
	}
	secrets[source.SecretCookies] = s.cookies
	return spec, nil
}

// anonymousParam reads the add's anonymous flag; with a ticket it is refused,
// as the library would be signed in and without an account at once.
func anonymousParam(p map[string]any, ticket string) (bool, error) {
	if _, given := p[source.ConfigAnonymous]; !given {
		return false, nil
	}
	v, ok := Bool(p, source.ConfigAnonymous)
	switch {
	case !ok:
		return false, errors.New("anonymous must be true or false")
	case v && ticket != "":
		return false, errors.New("give either session or anonymous")
	case v && p["password"] != nil:
		return false, errors.New("a source without an account has no password")
	}
	return v, nil
}

// withoutAccount lays the marks of a library used without an account over the
// config of an add: the service's address, as a sign-in would give it.
func withoutAccount(deps Deps, kind string, config map[string]any) (source.SessionSpec, error) {
	spec, ok := deps.Libraries.SessionSpec(kind)
	if !ok || !spec.Anonymous {
		return spec, fmt.Errorf("kind %q can't be used without an account", kind)
	}
	for k, v := range sessionConfig(spec, sessionTicket{}, true) {
		config[k] = v
	}
	// Nobody is signed in, so there is no identity to keep.
	delete(config, "username")
	delete(config, "account")
	config[source.ConfigAnonymous] = true
	return spec, nil
}

// libraryParams splits a request into config keys and secrets. Each kind's
// factory checks the keys it needs, so IPC never switches on the kind. An
// edit keeps empty values, which clear a key; a new library drops them.
func libraryParams(p map[string]any, keepEmpty bool) (map[string]any, map[string]string) {
	config := map[string]any{}
	if _, ok := p["folders"]; ok {
		folders := []any{}
		for _, f := range Strs(p, "folders") {
			folders = append(folders, f)
		}
		config["folders"] = folders
	}
	for _, k := range []string{"url", "username", "auth"} {
		if v, ok := p[k].(string); ok && (keepEmpty || v != "") {
			config[k] = v
		}
	}
	if t := trusted(p); t != nil {
		config[source.ConfigTrust] = t
	}
	secrets := map[string]string{}
	// An empty password is a real one: Jellyfin accounts may have none.
	if pw, ok := p["password"].(string); ok {
		secrets["password"] = pw
	}
	return config, secrets
}

// trusted is the certificate accepted for the address in url, if one is given.
func trusted(p map[string]any) map[string]any {
	u, err := source.ServerURL(Str(p, "url"))
	print := reach.Fingerprint(Str(p, "fingerprint"))
	if err != nil || print == "" {
		return nil
	}
	return map[string]any{reach.HostPort(u): print}
}

type connectionSaved struct {
	OK      bool        `json:"ok"`
	Warning *codedError `json:"warning,omitempty"`
}

// connectionParams is what reaching a server that isn't a library yet takes.
func connectionParams(p map[string]any) library.Connection {
	c := library.Connection{Trust: trusted(p), ClientCert: strings.TrimSpace(Str(p, "clientCert")),
		ClientCertPassword: Str(p, "clientCertPassword"), Headers: map[string]string{}}
	headers, _ := p["headers"].(map[string]any)
	for name, v := range headers {
		if value, ok := v.(string); ok {
			c.Headers[strings.TrimSpace(name)] = value
		}
	}
	return c
}

func connectionChange(p map[string]any) library.ConnectionChange {
	given := func(key string) *string {
		if v, ok := p[key].(string); ok {
			return &v
		}
		return nil
	}
	c := library.ConnectionChange{SecondAddress: given("secondAddress"), ClientCert: given("clientCert"),
		ClientCertPassword: given("clientCertPassword"), Header: strings.TrimSpace(Str(p, "header")), HeaderValue: Str(p, "value")}
	c.UseHere, _ = Bool(p, "useHere")
	if address := Str(p, "certificate"); address != "" {
		c.Accept = &source.Certificate{Address: address, Fingerprint: Str(p, "fingerprint")}
	}
	return c
}

// kindOnlyParams copies the option only some kinds have into config, and
// refuses it for a kind that doesn't declare it. The factory checks the type.
func kindOnlyParams(kinds map[string][]string, p, config map[string]any, kind string) error {
	v, ok := p[source.ConfigSubfolders]
	if !ok || v == nil {
		return nil
	}
	if !slices.Contains(kinds[kind], source.ConfigSubfolders) {
		return fmt.Errorf("%s applies to local sources only", source.ConfigSubfolders)
	}
	config[source.ConfigSubfolders] = v
	return nil
}

// Rescan scans a library the manager found out of date with its config,
// reporting like a scan the user asked for.
func Rescan(deps Deps, lib string) {
	// Tells the window a scan runs before its first file is read.
	deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "scanProgress", "library": lib, "done": 0, "total": 0})
	scan(deps, lib, false)
}

// RescanStale scans the libraries whose index has files to reread, folders
// left ungrouped by a scan that stopped, or a config it doesn't follow yet.
func RescanStale(deps Deps) {
	ids, err := deps.Libraries.Store().Stale(deps.Ctx)
	if err != nil {
		log.Warnf("libraries to rescan: %v", err)
		return
	}
	for _, id := range ids {
		if deps.Libraries.CanScan(id) == nil {
			scan(deps, id, false)
		}
	}
	// One at a time: checking a library waits for its build, which a server
	// may hold up, and nothing before it should wait for that.
	unscanned, err := deps.Libraries.Store().Unscanned(deps.Ctx)
	if err != nil {
		log.Warnf("libraries to rescan: %v", err)
		return
	}
	for _, id := range unscanned {
		if !slices.Contains(ids, id) && deps.Libraries.IndexOutdated(deps.Ctx, id) && deps.Libraries.CanScan(id) == nil {
			scan(deps, id, false)
		}
	}
}

// SyncCatalog reads a server's catalog by itself, so a failure shows no toast.
func SyncCatalog(deps Deps, lib string) { scan(deps, lib, true) }

func scan(deps Deps, lib string, background bool) { scanAs(deps, lib, background, nil) }

// scanAs runs a scan; told lets it remove as much as a *library.ClearPending
// reported, no more.
func scanAs(deps Deps, lib string, background bool, told *library.ClearPending) {
	progress := func(done, total int) {
		deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "scanProgress", "library": lib, "done": done, "total": total})
	}
	run := deps.Libraries.Scan
	switch {
	case background:
		run = deps.Libraries.Sync
	case told != nil:
		run = func(ctx context.Context, id string, progress func(done, total int)) (source.ScanStats, error) {
			return deps.Libraries.ScanConfirmed(ctx, id, *told, progress)
		}
	}
	stats, err := run(deps.Ctx, lib, progress)
	if errors.Is(err, library.ErrScanning) {
		// Another scan runs; a confirmed one must not vanish without a word.
		if told != nil {
			deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "scanFailed", "library": lib,
				"code": library.CodeScanFailed, "error": "Couldn't scan the source", "background": false})
		}
		return
	}
	var pending *library.ClearPending
	if errors.As(err, &pending) {
		log.Infof("scan %s: waiting for a confirmation: %v", lib, pending)
		deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "scanConfirm", "library": lib,
			"tracks": pending.Tracks, "favorites": pending.Favorites, "empty": pending.Empty, "shrunk": pending.Shrunk})
		return
	}
	if err != nil {
		log.Warnf("scan %s: %s", lib, logtext.Clean(err.Error()))
		code, message := library.CodeScanFailed, "Couldn't scan the source"
		var r library.Reason
		if errors.As(err, &r) && r.Code == library.CodeServerUnreachable {
			code, message = r.Code, r.Message
		}
		deps.Bus.Publish(library.TopicLibraries, map[string]any{"type": "scanFailed", "library": lib,
			"code": code, "error": message, "background": background || errors.Is(err, context.Canceled)})
		return
	}
	log.Infof("scan %s: %+v", lib, stats)
	deps.Bus.Publish(library.TopicLibraries, scanDone(lib, stats))
}

func scanDone(lib string, stats source.ScanStats) map[string]any {
	changed := stats.Changed == nil || *stats.Changed
	ev := map[string]any{"type": "scanDone", "library": lib, "stats": stats, "changed": changed}
	if stats.Items != nil {
		ev["items"] = stats.Items
	}
	return ev
}

func handleBrowse(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	if req.Method == "browse.recent" {
		Reply(w, req.ID)(recentlyAdded(ctx, deps, p))
		return
	}
	lib := Str(p, "library")
	answer := Reply
	if remote(deps, lib) {
		answer = replyServer
	}
	if req.Method == "browse.cover" {
		c, err := Capability[source.CoverArt](deps.Libraries, lib, "cover art")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		size, _ := Int(p, "size", 0)
		path, err := c.Cover(ctx, Str(p, "id"), size)
		if errors.Is(err, source.ErrNoCover) {
			w.Respond(req.ID, map[string]string{"path": "", "color": ""})
			return
		}
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		w.Respond(req.ID, map[string]string{"path": path, "color": source.CoverColor(filepath.Join(deps.CacheDir, "colors"), path)})
		return
	}
	if req.Method == "browse.albumMoves" {
		Reply(w, req.ID)(albumMoves(ctx, deps, lib))
		return
	}
	if req.Method == "browse.details" {
		answer(w, req.ID)(details(ctx, deps, lib, Str(p, "kind"), Str(p, "id")))
		return
	}
	if req.Method == "browse.folders" {
		f, err := Capability[source.FolderBrowser](deps.Libraries, lib, "folders")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		page, err := f.Folders(ctx, source.FolderQuery{Path: Str(p, "path"), Search: Str(p, "query"), All: params.BoolLoose(p, "all")})
		annotate(deps, &page.Tracks)
		Reply(w, req.ID)(page, err)
		return
	}
	b, err := browser(deps, lib)
	if err != nil {
		respondErr(w, req.ID, err)
		return
	}
	switch req.Method {
	case "browse.artists":
		as, err := b.Artists(ctx)
		answer(w, req.ID)(orEmpty(as), err)
	case "browse.albums":
		as, err := b.Albums(ctx, Str(p, "artist"))
		as = orEmpty(as)
		annotate(deps, as)
		answer(w, req.ID)(as, err)
	case "browse.album":
		a, err := b.Album(ctx, Str(p, "id"))
		annotate(deps, &a)
		answer(w, req.ID)(a, err)
	case "browse.tracks":
		page, err := trackPage(ctx, b, p)
		annotate(deps, &page)
		answer(w, req.ID)(page, err)
	case "browse.items":
		answer(w, req.ID)(indexedItems(ctx, deps, lib, source.Items{Tracks: Strs(p, "tracks"), Albums: Strs(p, "albums"), Artists: Strs(p, "artists")}))
	case "browse.search":
		limit, err := Int(p, "limit", defaultSearchLimit)
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		r, err := b.Search(ctx, Str(p, "query"), min(max(limit, 1), 500))
		r.Artists, r.Albums, r.Tracks = orEmpty(r.Artists), orEmpty(r.Albums), orEmpty(r.Tracks)
		annotate(deps, &r)
		answer(w, req.ID)(r, err)
	}
}

type itemsReply struct {
	source.SearchResult
	Moves map[string]string `json:"moves"`
}

func indexedItems(ctx context.Context, deps Deps, lib string, ids source.Items) (out itemsReply, err error) {
	store := deps.Libraries.Store()
	if store == nil {
		return out, errors.New("this source has no index")
	}
	if out.Moves, err = store.AlbumMoves(ctx, lib); err != nil {
		return out, err
	}
	if out.SearchResult, err = store.Items(ctx, lib, ids); err != nil {
		return out, err
	}
	annotate(deps, &out.SearchResult)
	return out, nil
}

// albumMoves answers for any library id, also one that is off or gone:
// without moves it is an empty object.
func albumMoves(ctx context.Context, deps Deps, lib string) (map[string]string, error) {
	store := deps.Libraries.Store()
	if store == nil {
		return map[string]string{}, nil
	}
	return store.AlbumMoves(ctx, lib)
}

// details is the Track or Album with the source's Details laid over it,
// plus libraryName and, for a track, cached. A source without Details still
// answers with the item's own fields.
func details(ctx context.Context, deps Deps, lib, kind, id string) (map[string]any, error) {
	var item any
	switch kind {
	case "track":
		tracks, err := deps.Libraries.Tracks(ctx, []source.Ref{{Library: lib, ID: id}})
		if err != nil {
			return nil, err
		}
		if len(tracks) == 0 {
			return nil, source.ErrNotFound
		}
		annotate(deps, &tracks[0])
		item = tracks[0]
	case "album":
		b, err := browser(deps, lib)
		if err != nil {
			return nil, err
		}
		a, err := b.Album(ctx, id)
		if err != nil {
			return nil, err
		}
		annotate(deps, &a)
		a.Tracks = nil
		item = a
	default:
		return nil, errors.New("kind must be track or album")
	}
	out := map[string]any{}
	if err := mergeJSON(out, item); err != nil {
		return nil, err
	}
	src, err := deps.Libraries.Get(lib)
	if err != nil {
		// A synced library answers with its item's fields without a source.
		info, lerr := deps.Libraries.Library(ctx, lib)
		if lerr != nil {
			return nil, err
		}
		out["libraryName"] = info.Name
		return out, nil
	}
	out["libraryName"] = src.Library().Name
	var d source.Details
	if dt, ok := src.(source.Detailer); ok {
		if d, err = dt.Details(ctx, kind, id); err != nil {
			// The item's own fields still make a useful answer.
			log.Infof("details of %s %s: %v", kind, id, err)
		}
	}
	if _, remote := src.(source.Pinger); remote && kind == "track" {
		cached, gain := deps.Libraries.Cached(ctx, source.Ref{Library: lib, ID: id})
		out["cached"] = cached
		if gain != nil {
			if d.ReplayGain == nil {
				d.ReplayGain = &source.GainDetails{}
			}
			d.ReplayGain.Measured = gain
		}
	}
	return out, mergeJSON(out, d)
}

// mergeJSON lays v's JSON fields over m.
func mergeJSON(m map[string]any, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &m)
}

const expectDesc = "position:track id of rows in the playlist before the edit; without an id, the playlist ends there. The edit is refused (playlistChanged) if a row differs"

// PlaylistChanged publishes a server playlist edit, so every window reloads it.
// removed is how many tracks the server took off it.
func PlaylistChanged(bus *Bus, lib, id string, removed int) {
	ev := map[string]string{"library": lib, "id": id}
	if removed > 0 {
		ev["removed"] = strconv.Itoa(removed)
	}
	bus.Publish(TopicPlaylists, ev)
}

func handlePlaylists(ctx context.Context, w *ConnWriter, req Request, deps Deps) {
	p := req.Params
	lib := Str(p, "library")
	removes := 0
	done := func(err error) {
		if err != nil {
			removes = 0
		}
		// A failed edit may have changed a part, or failed because the
		// playlist isn't what the windows show.
		PlaylistChanged(deps.Bus, lib, Str(p, "id"), removes)
		replyServer(w, req.ID)(map[string]bool{"ok": err == nil}, err)
	}
	switch req.Method {
	case "playlists.list", "playlists.get":
		pls, err := Capability[source.Playlists](deps.Libraries, lib, "server playlists")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if req.Method == "playlists.list" {
			list, err := pls.Playlists(ctx)
			if err == nil {
				ids := make([]string, len(list))
				for i, p := range list {
					ids[i] = p.ID
				}
				deps.Libraries.PlaylistsListed(ctx, lib, ids)
				if deps.PlaylistsListed != nil {
					deps.PlaylistsListed(ctx, lib, ids)
				}
			}
			if errors.Is(err, source.ErrNoMusic) {
				deps.Libraries.PublishChanges(ctx) // the source's page says it
			}
			replyServer(w, req.ID)(list, err)
			return
		}
		id := Str(p, "id")
		pl, err := readPlaylist(ctx, deps, pls, lib, id, false, first(p), func() (source.Playlist, error) { return pls.Playlist(ctx, id) })
		reply := playlistReply(deps, pl)
		if err == nil {
			deps.Libraries.DatePlaylist(ctx, lib, &reply)
		}
		if errors.Is(err, source.ErrNoMusic) {
			deps.Libraries.PublishChanges(ctx)
		}
		replyServer(w, req.ID)(reply, err)
	case "playlists.create", "playlists.update":
		ed, err := Capability[source.PlaylistEditor](deps.Libraries, lib, "editing playlists")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if req.Method == "playlists.create" {
			name := source.Clean(Str(p, "name"))
			if name == "" {
				w.RespondError(req.ID, "a playlist needs a name")
				return
			}
			tracks := Strs(p, "tracks")
			pl, err := ed.CreatePlaylist(ctx, name, tracks)
			if err == nil {
				PlaylistChanged(deps.Bus, lib, pl.ID, 0)
				playlistEdited(deps.Bus, lib, true, tracks, Str(p, "reason"))
			}
			replyServer(w, req.ID)(pl, err)
			return
		}
		edit := source.PlaylistEdit{Add: Strs(p, "add")}
		if name, ok := p["name"].(string); ok {
			edit.Name = &name
		}
		remove, err := Ints(p, "remove")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		edit.RemoveIndexes, removes = remove, len(remove)
		if edit.Expect, err = playlistRows(p, "expect"); err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if edit.Add, err = unheldOnServer(ctx, deps, lib, Str(p, "id"), edit, Str(p, "duplicates"), Str(p, "reason")); err != nil {
			replyServer(w, req.ID)(nil, err)
			return
		}
		if len(edit.Add) == 0 && edit.Name == nil && removes == 0 {
			done(nil)
			return
		}
		gone := removedRows(ctx, deps, lib, Str(p, "id"), edit)
		undo := Str(p, "reason") == EditUndo
		if len(gone) > 0 {
			deps.Libraries.RememberRemoval(ctx, lib, Str(p, "id"), gone)
		}
		if !undo && len(edit.Add) > 0 {
			deps.Libraries.ForgetRemoval(lib, Str(p, "id"), edit.Add)
		}
		err = ed.UpdatePlaylist(ctx, Str(p, "id"), edit)
		if err == nil {
			if undo {
				// before the change is announced and the playlist read again
				deps.Libraries.UndoRemoval(ctx, lib, Str(p, "id"), edit.Add)
			}
			playlistEdited(deps.Bus, lib, false, gone, "")
			playlistEdited(deps.Bus, lib, true, edit.Add, Str(p, "reason"))
		}
		done(err)
	case "playlists.move":
		mv, err := Capability[source.PlaylistReorderer](deps.Libraries, lib, "reordering playlists")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		from, ferr := Int(p, "from", -1)
		to, terr := Int(p, "to", -1)
		expect, eerr := playlistRows(p, "expect")
		if err := errors.Join(ferr, terr, eerr); err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		done(mv.MovePlaylistTrack(ctx, Str(p, "id"), from, to, expect))
	case "playlists.delete":
		del, err := Capability[source.PlaylistDeleter](deps.Libraries, lib, "deleting playlists")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		err = del.DeletePlaylist(ctx, Str(p, "id"))
		if err == nil {
			deps.Libraries.ForgetRemoval(lib, Str(p, "id"), nil)
		}
		done(err)
	case "playlists.sharing", "playlists.setVisibility":
		vis, err := Capability[source.PlaylistVisibility](deps.Libraries, lib, "sharing playlists")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if req.Method == "playlists.setVisibility" {
			done(vis.SetPlaylistVisibility(ctx, Str(p, "id"), Str(p, "visibility")))
			return
		}
		v, err := vis.PlaylistVisibility(ctx, Str(p, "id"))
		replyServer(w, req.ID)(map[string]string{"visibility": v}, err)
	case "playlists.createInvite", "playlists.withdrawInvite":
		inv, err := Capability[source.PlaylistInviter](deps.Libraries, lib, "playlist links")
		if err != nil {
			w.RespondError(req.ID, err.Error())
			return
		}
		if req.Method == "playlists.withdrawInvite" {
			done(inv.WithdrawPlaylistInvite(ctx, Str(p, "id")))
			return
		}
		unlist, _ := Bool(p, "unlist")
		link, err := inv.CreatePlaylistInvite(ctx, Str(p, "id"), unlist)
		replyServer(w, req.ID)(map[string]string{"link": link}, err)
	}
}

// unheldOnServer is what of edit.Add goes to the server playlist. It reads the
// playlist, from a kept copy where the source has one.
func unheldOnServer(ctx context.Context, deps Deps, lib, id string, edit source.PlaylistEdit, choice, reason string) ([]string, error) {
	check, err := CheckDuplicates(choice, reason)
	if err != nil || !check || len(edit.Add) == 0 {
		return edit.Add, err
	}
	pls, err := Capability[source.Playlists](deps.Libraries, lib, "server playlists")
	if err != nil {
		return nil, err
	}
	var pl source.Playlist
	if pg, ok := pls.(source.PlaylistPager); ok {
		pl, err = pg.ReadPlaylist(ctx, id, false)
	} else {
		pl, err = pls.Playlist(ctx, id)
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't check the playlist for duplicates: %w", err)
	}
	var held []string
	for i, t := range pl.Tracks {
		if !slices.Contains(edit.RemoveIndexes, i) {
			held = append(held, t.ID)
		}
	}
	return Unheld(edit.Add, func(id string) string { return id }, held, choice)
}

// playlistEdited tells of tracks the user put into or took out of a server
// playlist by hand.
func playlistEdited(bus *Bus, lib string, added bool, ids []string, reason string) {
	if len(ids) == 0 || reason == EditQueueSaved {
		return
	}
	refs := make([]source.Ref, len(ids))
	for i, id := range ids {
		refs[i] = source.Ref{Library: lib, ID: id}
	}
	bus.Publish(TopicReaction, PlaylistChange{Added: added, Undo: reason == EditUndo, Tracks: refs, Told: time.Now()})
}

// removedRows is the tracks an edit is about to remove: as the client named
// them in expect, else as the playlist holds them now.
func removedRows(ctx context.Context, deps Deps, lib, id string, edit source.PlaylistEdit) []string {
	rows := slices.Compact(slices.Sorted(slices.Values(edit.RemoveIndexes)))
	var now []source.Track
	if slices.ContainsFunc(rows, func(i int) bool { return edit.Expect[i] == "" }) {
		pls, err := Capability[source.Playlists](deps.Libraries, lib, "server playlists")
		if err == nil {
			var pl source.Playlist
			pl, err = pls.Playlist(ctx, id)
			now = pl.Tracks
		}
		if err != nil {
			log.Warnf("playlists: which tracks are removed: %v", err)
		}
	}
	var out []string
	for _, i := range rows {
		switch {
		case edit.Expect[i] != "":
			out = append(out, edit.Expect[i])
		case i >= 0 && i < len(now):
			out = append(out, now[i].ID)
		}
	}
	return out
}

// annotate adds play counts to the tracks and albums in a reply and the
// app's hearts to those of libraries with Sync favorites off. It changes the
// items in place: pass a copy of anything a source may cache.
func annotate(deps Deps, v any) {
	annotateStats(deps, v)
	deps.Libraries.Overlay(deps.Ctx, v)
}

func annotateStats(deps Deps, v any) {
	if deps.Stats != nil {
		deps.Stats.Annotate(v)
	}
}

// recentItem is one entry of browse.recent, with its type's field set.
type recentItem struct {
	Type  string        `json:"type"`
	Album *source.Album `json:"album,omitempty"`
	Track *source.Track `json:"track,omitempty"`
}

const defaultRecent = 100

func recentlyAdded(ctx context.Context, deps Deps, p map[string]any) (map[string]any, error) {
	limit, err := Int(p, "limit", defaultRecent)
	if err != nil {
		return nil, err
	}
	entries, err := deps.Libraries.Recent(ctx, max(limit, 1))
	if err != nil {
		return nil, err
	}
	// marks and play counts go on in one go, not an entry at a time
	var found source.SearchResult
	for _, e := range entries {
		if e.Album != nil {
			found.Albums = append(found.Albums, *e.Album)
		} else {
			found.Tracks = append(found.Tracks, *e.Track)
		}
	}
	annotate(deps, &found)
	items := make([]recentItem, 0, len(entries))
	albums, tracks := found.Albums, found.Tracks
	for _, e := range entries {
		if e.Album != nil {
			items = append(items, recentItem{Type: source.ItemAlbum, Album: &albums[0]})
			albums = albums[1:]
		} else {
			items = append(items, recentItem{Type: source.ItemTrack, Track: &tracks[0]})
			tracks = tracks[1:]
		}
	}
	return map[string]any{"items": items}, nil
}

// A page of the whole list is defaultTrackPage rows unless asked for up to maxTrackPage.
const (
	defaultTrackPage = 500
	maxTrackPage     = 1000
)

func trackPage(ctx context.Context, b source.Browser, p map[string]any) (source.TrackPage, error) {
	offset, oerr := Int(p, "offset", 0)
	limit, lerr := Int(p, "limit", defaultTrackPage)
	if err := errors.Join(oerr, lerr); err != nil {
		return source.TrackPage{}, err
	}
	q := source.TrackQuery{Offset: max(offset, 0), Limit: min(max(limit, 1), maxTrackPage), Sort: Str(p, "sort")}
	if !source.ValidTrackSort(q.Sort) {
		return source.TrackPage{}, fmt.Errorf("sort %q is not title, album, year or added", q.Sort)
	}
	if artist := Str(p, "artist"); artist != "" {
		all, err := artistTracks(ctx, b, artist)
		return source.TrackPage{Total: len(all), Tracks: source.Window(all, q.Offset, q.Limit), Sort: artistSort(q.Sort)}, err
	}
	tp, ok := b.(source.TrackPager)
	if !ok {
		return source.TrackPage{}, errors.New("this source can't list all its tracks")
	}
	page, err := tp.TrackPage(ctx, q)
	if page.Tracks == nil {
		page.Tracks = []source.Track{}
	}
	return page, err
}

// An artist's tracks come album by album, in the order the library lists
// the albums; no other sort.
func artistSort(asked string) string {
	if asked == source.SortDefault {
		return source.SortDefault
	}
	return source.SortNone
}

// albumLookups bounds the album requests artistTracks runs at once.
const albumLookups = 8

func artistTracks(ctx context.Context, b source.Browser, artist string) ([]source.Track, error) {
	albums, err := b.Albums(ctx, artist)
	if err != nil {
		return nil, err
	}
	tracks := make([][]source.Track, len(albums))
	errs := make([]error, len(albums))
	sem := make(chan struct{}, albumLookups)
	var wg sync.WaitGroup
	for i, a := range albums {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			full, err := b.Album(ctx, a.ID)
			tracks[i], errs[i] = full.Tracks, err
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := []source.Track{}
	for i, ts := range tracks {
		whole := source.HasArtist(albums[i].Artists, albums[i].ArtistID, artist)
		for _, t := range ts {
			// An album the artist only appears on gives just their tracks.
			if whole || source.HasArtist(t.Artists, t.ArtistID, artist) {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// maxListTracks bounds a list played or queued without refs; every track of
// it goes into the queue (and its snapshots).
const maxListTracks = 5000

// around cuts all to maxListTracks around row index.
func around(all []source.Track, index int) ([]source.Track, int) {
	skip := min(max(index-maxListTracks/2, 0), max(len(all)-maxListTracks, 0))
	return source.Window(all, skip, maxListTracks), skip
}

// listTracks is up to maxListTracks of a library's track list (sort and
// artist as in browse.tracks) around row index; skip is how many rows come
// before the first returned one.
func listTracks(ctx context.Context, b source.Browser, p map[string]any, index int) (tracks []source.Track, skip int, err error) {
	skip = max(index-maxListTracks/2, 0)
	if artist := Str(p, "artist"); artist != "" {
		all, err := artistTracks(ctx, b, artist)
		tracks, skip := around(all, index)
		return tracks, skip, err
	}
	sort := Str(p, "sort")
	for len(tracks) < maxListTracks {
		q := map[string]any{"offset": float64(skip + len(tracks)), "limit": float64(min(maxTrackPage, maxListTracks-len(tracks))), "sort": sort}
		page, err := trackPage(ctx, b, q)
		if err != nil {
			return nil, 0, err
		}
		// Near the end, the window starts earlier so it stays full.
		if start := max(page.Total-maxListTracks, 0); len(tracks) == 0 && skip > start {
			skip = start
			continue
		}
		tracks = append(tracks, page.Tracks...)
		if len(page.Tracks) == 0 || skip+len(tracks) >= page.Total {
			break
		}
	}
	return tracks, skip, nil
}
