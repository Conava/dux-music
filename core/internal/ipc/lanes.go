package ipc

import (
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-go/ipc/params"
)

// The requests of one connection take effect by lane. A method that writes a
// lane runs after the earlier writes of the lanes it writes or reads; one that
// only reads runs after the earlier writes of the lanes it reads. Nothing else
// waits, so a write stuck on a server holds up only what depends on it.
//
// queue.add and links.open may wait for a server, so transport commands pass them and what waits
// behind them, except what loads tracks: pause and skip act on what plays now.
const (
	lanePlay      = "play"      // the player and its queue
	laneVolume    = "volume"    // apart from what plays, which may still be fetched
	laneMarks     = "marks"     // favorites and ratings, per library
	laneLibs      = "libraries" // library configuration and state, per library
	lanePlaylists = "playlists" // server playlists, per library
	laneLocal     = "localPlaylists"
	laneLogin     = "login"
	laneSettings  = "settings"
	laneCache     = "cache"
	laneSave      = "save"
	laneHistory   = "history"
	// What was suggested has a lane of its own: no page shows it.
	laneSuggestions = "suggestions"
	laneRecs        = "recs"
	laneRedraw      = "redraw"
	laneScrobble    = "scrobble"
	laneLyrics      = "lyrics"
	laneDevices     = "devices"
	laneSignIn      = "signIn"
	laneRetry       = "retry"
	laneMarkFiles   = "markFiles"
	laneArtists     = "artistInfo"
	laneFiles       = "files"
	laneRules       = "winrules"
	laneUI          = "ui"
	laneSubscribe   = "subscriptions"
	laneSearches    = "searches"
	laneSearchAsk   = "searchAsk"
	laneBackup      = "backup"
	laneImports     = "imports"
	// A search for one song may take a while and holds up nothing else.
	laneImportSearch = "importSearch"

	// laneNewLibrary writes the libraries lane for a library that has no id
	// yet: only reads of all libraries wait for it.
	laneNewLibrary = "newLibrary"
)

// perLibrary lanes are kept apart by the request's library; a request that
// names none means all of them.
var perLibrary = map[string]bool{laneMarks: true, laneLibs: true, lanePlaylists: true}

type access struct{ writes, reads []string }

func writes(lane string, reads ...string) access {
	return access{writes: []string{lane}, reads: reads}
}

func reads(lanes ...string) access { return access{reads: lanes} }

var transport = map[string]bool{
	"player.pause": true, "player.resume": true, "player.toggle": true, "player.stop": true,
	"player.next": true, "player.previous": true, "player.seek": true,
	"player.repeat": true, "player.sleep": true,
}

// loads are the methods that replace what plays. A transport command sent
// after one is meant for the new tracks, so it waits for it.
var loads = map[string]bool{
	"player.play": true, "player.radio": true, "player.shuffleFrom": true, "queue.jump": true, "localPlaylists.play": true,
	"queue.takeRemote": true,
}

// fetches ask a server before they touch the queue.
var fetches = map[string]bool{"queue.add": true, "links.open": true, "queue.takeRemote": true}

// lanes has a row for every method but daemon.quit and daemon.restart. A
// method without one is strict: a write runs after every write sent before it
// and holds back everything sent after, a read waits for every earlier write.
var lanes = map[string]access{
	// Connection and daemon facts. subscribe and unsubscribe keep their own
	// order, and the state sent on subscribe follows earlier commands.
	"ping": {}, "version": {}, "describe": {},
	// Suggestions wait for nothing: search.cancel must pass the request it stops.
	"search.suggest": {}, "search.online": {}, "search.cancel": writes(laneSearchAsk),
	"search.recent": reads(laneSearches), "search.remember": writes(laneSearches),
	"search.forget": writes(laneSearches), "search.clear": writes(laneSearches),
	"links.resolve": reads(laneLibs), "links.share": reads(laneLibs), "links.pending": writes(laneUI),
	"links.open":  writes(lanePlay, laneLibs),
	"subscribe":   writes(laneSubscribe, lanePlay, laneVolume, laneSettings),
	"unsubscribe": writes(laneSubscribe),

	// Playback and the queue keep one order among themselves and wait for
	// nothing else that could hang. Settings change how the player behaves.
	"player.status": reads(lanePlay, laneVolume), "queue.list": reads(lanePlay),
	"player.play": writes(lanePlay), "player.radio": writes(lanePlay), "player.resume": writes(lanePlay), "player.shuffleFrom": writes(lanePlay),
	"player.shuffle": writes(lanePlay), "player.repeat": writes(lanePlay), "player.pause": writes(lanePlay),
	"player.toggle": writes(lanePlay), "player.stop": writes(lanePlay), "player.next": writes(lanePlay),
	"player.previous": writes(lanePlay), "player.seek": writes(lanePlay), "player.mute": writes(laneVolume),
	"player.sleep": writes(lanePlay), "player.volume": writes(laneVolume),
	"queue.add": writes(lanePlay), "queue.remove": writes(lanePlay), "queue.move": writes(lanePlay),
	"queue.jump": writes(lanePlay), "queue.clear": writes(lanePlay), "queue.continue": writes(lanePlay),
	"queue.keepPlaying": {writes: []string{laneSettings, lanePlay}},
	// The other device's queue is read from a server, so nothing waits for it.
	"queue.remote": {}, "queue.takeRemote": writes(lanePlay),
	"settings.get":      reads(laneSettings),
	"settings.set":      {writes: []string{laneSettings, lanePlay}},
	"playreport.status": reads(laneSettings),
	"services.seen":     reads(laneSettings),
	"services.confirm":  {writes: []string{laneSettings, lanePlay}},
	"proxy.setPassword": {writes: []string{laneSettings, lanePlay}},
	"equalizer.import":  {writes: []string{laneSettings, lanePlay}},

	// Hearts and ratings of a library stay in order, and the pages of that
	// library that show them wait, or they would undo what the window shows.
	// Online catalog pages don't: the marks event corrects them.
	"marks.setFavorite":      writes(laneMarks, laneLibs),
	"marks.setRating":        writes(laneMarks, laneLibs),
	"marks.favorites":        reads(laneMarks, laneLibs),
	"marks.setWriteToFiles":  writes(laneLibs, laneMarks),
	"marks.writeFiles":       writes(laneMarkFiles, laneLibs, laneMarks),
	"marks.fileStatus":       reads(laneMarkFiles),
	"browse.artists":         reads(laneLibs, laneMarks, laneHistory),
	"browse.albums":          reads(laneLibs, laneMarks, laneHistory),
	"browse.album":           reads(laneLibs, laneMarks, laneHistory),
	"browse.tracks":          reads(laneLibs, laneMarks, laneHistory),
	"browse.folders":         reads(laneLibs, laneMarks, laneHistory),
	"browse.items":           reads(laneLibs, laneMarks, laneHistory),
	"browse.search":          reads(laneLibs, laneMarks, laneHistory),
	"browse.recent":          reads(laneLibs, laneMarks, laneHistory),
	"browse.details":         reads(laneLibs, laneMarks, laneHistory),
	"browse.artist":          reads(laneLibs, laneMarks, laneHistory, laneArtists, laneSettings),
	"browse.artistPlaylists": reads(laneLibs, laneMarks, lanePlaylists, laneLocal),
	// Images and id moves carry no marks, so a page's covers never wait.
	"browse.cover": reads(laneLibs), "browse.albumMoves": reads(laneLibs),
	"browse.artistImage": reads(laneLibs, laneArtists, laneSettings),

	// Online catalog pages follow the library's state and options.
	"catalog.search": reads(laneLibs, laneSettings), "catalog.searchPage": reads(laneLibs, laneSettings),
	"catalog.artistReleases": reads(laneLibs), "catalog.artistSongs": reads(laneLibs),
	"catalog.homeShelf": reads(laneLibs), "catalog.album": reads(laneLibs),
	"catalog.artist": reads(laneLibs), "catalog.artistAlbums": reads(laneLibs),
	"catalog.playlist": reads(laneLibs, lanePlaylists), "catalog.recommendations": reads(laneLibs),
	"catalog.explore": reads(laneLibs), "catalog.category": reads(laneLibs),
	"catalog.aiMarks": reads(laneLibs), "catalog.radio": reads(laneLibs),

	// Playlists are read after the edits sent before.
	"playlists.list":   reads(lanePlaylists, laneLibs),
	"playlists.get":    reads(lanePlaylists, laneLibs, laneMarks),
	"playlists.create": writes(lanePlaylists, laneLibs), "playlists.update": writes(lanePlaylists, laneLibs),
	"playlists.move": writes(lanePlaylists, laneLibs), "playlists.delete": writes(lanePlaylists, laneLibs),
	"playlists.sharing":       reads(lanePlaylists, laneLibs),
	"playlists.setVisibility": writes(lanePlaylists, laneLibs), "playlists.createInvite": writes(lanePlaylists, laneLibs),
	"playlists.withdrawInvite": writes(lanePlaylists, laneLibs),
	"localPlaylists.list":      reads(laneLocal, laneLibs),
	"localPlaylists.get":       reads(laneLocal, laneLibs, laneMarks),
	"localPlaylists.create":    writes(laneLocal, laneLibs), "localPlaylists.rename": writes(laneLocal),
	"localPlaylists.delete": writes(laneLocal), "localPlaylists.add": writes(laneLocal, laneLibs),
	"localPlaylists.remove": writes(laneLocal), "localPlaylists.move": writes(laneLocal),
	"localPlaylists.setCover": writes(laneLocal), "localPlaylists.import": writes(laneLocal, laneLibs),
	"localPlaylists.export": writes(laneLocal, laneLibs),
	"playlistFolders.list":  reads(laneLocal), "playlistFolders.create": writes(laneLocal),
	"playlistFolders.rename": writes(laneLocal), "playlistFolders.delete": writes(laneLocal),
	"playlistFolders.move": writes(laneLocal),
	"imports.open":         writes(laneImports, laneLibs), "imports.start": writes(laneImports, laneLibs),
	"imports.status": reads(laneImports), "imports.pick": writes(laneImports), "imports.cancel": writes(laneImports),
	"imports.skipOnline":       writes(laneImports),
	"imports.retryOnline":      writes(laneImports, laneLibs),
	"imports.search":           writes(laneImportSearch, laneImports, laneLibs),
	"imports.finish":           {writes: []string{laneImports, laneLocal}, reads: []string{laneLibs}},
	"localPlaylists.duplicate": writes(laneLocal, lanePlaylists, laneLibs),
	// A later edit of the queue must not change what is being saved.
	"localPlaylists.saveQueue": {writes: []string{laneLocal, lanePlay}},
	"localPlaylists.play":      writes(lanePlay, laneLocal, laneLibs),

	// A change to a library is seen by what reads that library. A retry only
	// checks again and its client reads the outcome after the reply, so the
	// library's pages don't wait for a server that may not answer.
	"tracks.copies": reads(laneLibs), "tracks.pickCopy": writes(lanePlay, laneLibs),
	"libraries.list": reads(laneLibs), "libraries.ping": reads(laneLibs),
	"libraries.add":    writes(laneNewLibrary),
	"libraries.remove": writes(laneLibs), "libraries.scan": writes(laneLibs),
	"libraries.update": writes(laneLibs), "libraries.setEnabled": writes(laneLibs),
	"libraries.setConnection": writes(laneLibs),
	"libraries.setOptions":    writes(laneLibs), "libraries.setAccount": writes(laneLibs, laneSignIn),
	"libraries.retry":        writes(laneRetry),
	"libraries.quickConnect": writes(laneSignIn), "libraries.quickConnectCancel": writes(laneSignIn),
	"libraries.windowSignIn": writes(laneSignIn), "libraries.windowSignInCancel": writes(laneSignIn),
	"libraries.windowSignInState": reads(laneSignIn), "libraries.accounts": reads(laneLibs, laneSignIn),
	"libraries.kinds": {}, "libraries.quickConnectKinds": {}, "libraries.probe": {}, "libraries.test": {},
	"libraries.sessionKinds": {}, "libraries.browserFolders": {}, "libraries.browserSessions": {},
	"libraries.importSession": {}, "libraries.windowSignInBrowser": {},
	"dev.pageShape": reads(laneLibs), "dev.accountShape": reads(laneLibs, laneSignIn),

	// Each of these services is read after its own changes. The slow ones
	// (removing a cache rule syncs, scrobble and lyrics ask servers) are
	// alone on their lane.
	"cache.status": reads(laneCache), "cache.list": reads(laneCache), "cache.tracks": reads(laneCache),
	"cache.state": reads(laneCache), "cache.keepState": reads(laneCache),
	"cache.addRule": writes(laneCache, laneLibs), "cache.updateRule": writes(laneCache, laneLibs),
	"cache.removeRule": writes(laneCache, laneLibs), "cache.setLimit": writes(laneCache),
	"cache.keep": writes(laneCache, laneLibs), "cache.clear": writes(laneCache, laneLibs),
	"cache.delete": writes(laneCache, laneLibs), "cache.include": writes(laneCache, laneLibs),
	"save.status": reads(laneSave), "save.state": reads(laneSave), "save.open": reads(laneSave),
	"save.setFormat": writes(laneSave), "save.setLocation": writes(laneSave),
	"save.addRule": writes(laneSave, laneLibs), "save.removeRule": writes(laneSave),
	"save.item": writes(laneSave, laneLibs), "save.tracks": writes(laneSave, laneLibs),
	"save.cancel":  writes(laneSave),
	"history.list": reads(laneHistory), "history.top": reads(laneHistory), "history.recent": reads(laneHistory),
	"history.albums": reads(laneHistory), "history.stats": reads(laneHistory),
	"history.clear":     writes(laneHistory, laneSuggestions),
	"history.suggested": writes(laneSuggestions, laneSettings), "history.suggestedArtists": reads(laneSuggestions),

	"recs.home": reads(laneRecs, laneMarks, laneLibs),
	"recs.less": writes(laneRecs), "recs.undo": writes(laneRecs),
	// A redraw takes long, so it has a lane nothing else waits for.
	"recs.refresh": writes(laneRedraw, laneRecs, laneMarks, laneLibs),
	// A block is ordered with the hearts and play commands around it.
	"blocked.list":       reads(laneRecs),
	"blocked.addSong":    {writes: []string{laneRecs, laneMarks}, reads: []string{lanePlay, laneLibs}},
	"blocked.removeSong": {writes: []string{laneRecs, laneMarks}, reads: []string{lanePlay, laneLibs}},
	"blocked.addArtist":  writes(laneRecs, lanePlay), "blocked.removeArtist": writes(laneRecs, lanePlay),
	"blocked.import":  writes(laneRecs, lanePlay),
	"scrobble.status": reads(laneScrobble), "scrobble.connect": writes(laneScrobble),
	"scrobble.finishAuth": writes(laneScrobble), "scrobble.disconnect": writes(laneScrobble),
	"scrobble.test": writes(laneScrobble), "scrobble.setEnabled": writes(laneScrobble),
	"scrobble.setHearts": writes(laneScrobble), "scrobble.setLibraryServer": writes(laneScrobble), "scrobble.setLibraryAccounts": writes(laneScrobble),
	// Lyrics without a track named mean the playing one.
	"lyrics.get":       reads(laneLyrics, lanePlay, laneSettings),
	"lyrics.choices":   reads(laneLyrics, lanePlay),
	"lyrics.providers": reads(laneLyrics),
	"lyrics.choose":    writes(laneLyrics), "lyrics.setOffset": writes(laneLyrics, lanePlay),
	"lyrics.setProviders": writes(laneLyrics),

	// Choosing an output may connect to a cast receiver, so playback doesn't
	// wait for it.
	"devices.list": reads(laneDevices, laneSettings), "cast.status": reads(laneDevices),
	"cast.devices":   reads(laneDevices),
	"devices.select": writes(laneDevices), "devices.setDelay": writes(laneDevices),
	"devices.setOnDisconnect": writes(laneDevices), "devices.setPauseOnDisconnect": writes(laneDevices),
	"devices.testTone": writes(laneDevices),

	// File dialogs and listings block nothing.
	"files.list": reads(laneFiles), "files.stat": reads(laneFiles), "files.count": reads(laneFiles),
	"files.thumbnail": reads(laneFiles), "files.userDirs": reads(laneFiles), "files.icon": reads(laneFiles),
	"files.hostPaths":  reads(laneFiles),
	"files.pickFolder": {}, "files.pickFile": {}, "files.saveFile": {},
	"files.watch": writes(laneFiles), "files.unwatch": writes(laneFiles),

	// Writing a backup follows the changes sent before it.
	"backup.create":  writes(laneBackup, laneSettings, laneLibs, laneMarks, laneLocal, laneHistory),
	"backup.inspect": reads(laneBackup), "backup.status": reads(laneBackup),
	"backup.restore": writes(laneBackup, laneSettings), "backup.undo": writes(laneBackup),
	"backup.seen": writes(laneBackup),

	// The rest.
	"artistInfo.status": reads(laneArtists, laneSettings), "artistInfo.setKey": writes(laneArtists),
	"discord.cover": reads(laneLibs, laneSettings), "system.components": reads(laneSettings),
	"appearance.colorScheme": {}, "appearance.windowRadius": {},
	"winrules.status": reads(laneRules), "winrules.set": writes(laneRules),
	"ui.status": reads(laneUI), "ui.show": writes(laneUI), "ui.closing": writes(laneUI), "ui.window": writes(laneUI), "track.reveal": writes(laneUI, laneLibs),
}

// accessOf adds what only the params tell to the method's row.
func accessOf(method string, p map[string]any) (access, bool) {
	// Start at login may wait on a desktop's permission question, which must
	// not hold the settings and playback lanes.
	if _, ok := p["startAtLogin"]; ok && method == "settings.set" && len(p) == 1 {
		return writes(laneLogin), true
	}
	a, ok := lanes[method]
	// Playing a playlist or the favorites must see the changes sent before.
	lists := method == "player.play" || method == "queue.add"
	shuffle := method == "player.shuffleFrom"
	if lists && p["playlist"] != nil || shuffle && Str(p, "from") == "playlist" {
		a.reads = append(slices.Clip(a.reads), lanePlaylists, laneLocal)
	}
	if lists && params.BoolLoose(p, "favorites") || shuffle && Str(p, "from") == "favorites" {
		a.reads = append(slices.Clip(a.reads), laneMarks)
	}
	return a, ok
}

type lane struct{ name, library string }

func (l lane) overlaps(o lane) bool {
	return l.name == o.name && (l.library == o.library || l.library == "" || o.library == "")
}

func laneOf(name string, p map[string]any) lane {
	if name == laneNewLibrary {
		return lane{laneLibs, "\x00new"}
	}
	if !perLibrary[name] {
		return lane{name: name}
	}
	library := Str(p, "library")
	// playlist is "library:id".
	if ref := Str(p, "playlist"); library == "" && name == lanePlaylists && ref != "" {
		library, _, _ = strings.Cut(ref, ":")
	}
	return lane{name, library}
}

// order is the writes of one connection that are still running. Only the
// goroutine reading the connection calls enter.
type order struct{ pending []pendingWrite }

type pendingWrite struct {
	lanes []lane
	// strict: a write without a row, which everything waits for.
	strict bool
	// fetch: one of fetches or a write behind one, which transport commands pass.
	fetch bool
	done  chan struct{}
}

// enter returns what a request must wait for, and for a write the function
// that says it has taken effect. read is the method's Read flag, which
// matters only without a row.
func (o *order) enter(method string, p map[string]any, read bool) (wait []<-chan struct{}, release func()) {
	a, listed := accessOf(method, p)
	var need, own []lane
	for _, n := range a.writes {
		own = append(own, laneOf(n, p))
	}
	need = append(need, own...)
	for _, n := range a.reads {
		need = append(need, laneOf(n, p))
	}
	o.pending = slices.DeleteFunc(o.pending, func(w pendingWrite) bool {
		select {
		case <-w.done:
			return true
		default:
			return false
		}
	})
	fetch := fetches[method]
	for _, w := range o.pending {
		if w.fetch && transport[method] {
			continue
		}
		if w.strict || !listed || slices.ContainsFunc(w.lanes, func(l lane) bool { return slices.ContainsFunc(need, l.overlaps) }) {
			wait = append(wait, w.done)
			fetch = fetch || w.fetch && !loads[method]
		}
	}
	strict := !listed && !read
	if len(own) == 0 && !strict {
		return wait, func() {}
	}
	done := make(chan struct{})
	o.pending = append(o.pending, pendingWrite{lanes: own, strict: strict, fetch: fetch, done: done})
	return wait, sync.OnceFunc(func() { close(done) })
}

// Lanes reports a method's row, and RowNames the methods that have one.
func Lanes(method string) (written, read []string, ok bool) {
	a, ok := lanes[method]
	return a.writes, a.reads, ok
}

func RowNames() []string { return slices.Collect(maps.Keys(lanes)) }
