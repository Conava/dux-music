pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog
import "PlaylistEdits.js" as PlaylistEdits
import "Replies.js" as Replies

// Server and local playlists. Ids are "library:playlistId", local ones ":playlistId"; their tracks load on
// first open.
Singleton {
    id: root

    readonly property var log: Log.scoped("PlaylistService")

    property var playlists: []
    // library id ("" for local playlists) -> true once its playlists are in `playlists`
    property var listedLibraries: ({})
    // library id -> {error, code} while its playlists couldn't be listed
    property var listFailures: ({})
    // id -> true while a delete waits for its undo time; such a playlist is gone everywhere but here
    property var hiddenIds: ({})
    // {name, title, doubled, count} of the add waiting on answerDuplicates, else null
    property var duplicateQuestion: null
    property var _questions: []
    // [{id, name, items: [playlist id]}], by name
    property var folders: []
    property bool foldersLoaded: false
    // playlist id -> the id of its folder
    readonly property var folderOfPlaylist: {
        const out = {};
        for (const f of folders) {
            for (const id of f.items)
                out[id] = f.id;
        }
        return out;
    }
    readonly property var _adds: PlaylistEdits.addQueues()
    // {name, library, rawId} of the playlist whose sharing is open, else null
    property var sharing: null
    // "private" | "unlisted" | "public", "" until read
    property string sharingVisibility: ""
    property bool sharingUnread: false
    property bool sharingBusy: false
    // a secret: only here while the sharing is open, never logged or stored
    property string inviteLink: ""

    function playlist(id) {
        return hiddenIds[id] ? null : _find(id);
    }

    // true once the id's playlists are listed and none matches
    function missing(id) {
        if (_find(id) || hiddenIds[id])
            return false;
        const lib = id.split(":")[0];
        const listed = lib === "" ? listedLibraries[""] === true : !CatalogService.hasCapability(lib, "playlists") || listedLibraries[lib] === true;
        return CatalogService.librariesLoaded && listed;
    }

    function _find(id) {
        return playlists.find(p => p.id === id) ?? null;
    }

    // where these tracks sit in a playlist, as far as its tracks are loaded
    function trackPositions(id, tracks) {
        return Catalog.trackPositions(playlist(id)?.items ?? [], tracks);
    }

    function playlistTracks(id) {
        return (playlist(id)?.items ?? []).map(ref => CatalogService.track(ref)).filter(t => t !== null);
    }

    function folder(id) {
        return folders.find(f => f.id === id) ?? null;
    }

    function _refreshFolders() {
        DaemonBridge.request("playlistFolders.list", null, null, list => {
            root.folders = list.map(f => ({
                        "id": f.id,
                        "name": f.name,
                        "items": f.items.map(i => i.library + ":" + i.id)
                    }));
            root.foldersLoaded = true;
        });
    }

    // {library, playlist} as the daemon takes a playlist of this id
    function _folderRef(id) {
        const at = id.indexOf(":");
        return {
            "library": id.slice(0, at),
            "playlist": id.slice(at + 1)
        };
    }

    function _folderFailure(result) {
        return result.code === "folderNameTaken" ? I18n.tr("Name already in use", "toast when a folder is renamed to another folder's name") : I18n.tr("Couldn't change the folder", "toast when making, renaming, deleting or filling a playlist folder fails");
    }

    // folderId "" takes the playlist out of its folder; done() once it is moved
    function moveToFolder(id, folderId, done) {
        DaemonBridge.request("playlistFolders.move", Object.assign(_folderRef(id), {
            "folder": folderId
        }), _folderFailure, done);
    }

    // done(folder) with the new folder, or the one that had the name
    function createFolder(name, id, done) {
        DaemonBridge.request("playlistFolders.create", Object.assign(_folderRef(id), {
            "name": name
        }), _folderFailure, done);
    }

    function renameFolder(id, name) {
        DaemonBridge.request("playlistFolders.rename", {
            "folder": id,
            "name": name
        }, _folderFailure);
    }

    function deleteFolder(id) {
        DaemonBridge.request("playlistFolders.delete", {
            "folder": id
        }, _folderFailure);
    }

    // The tracks as a view shows them: view is plain data ({filter, sortKey, descending, lines, lineOptions}) so a start
    // that waits for the whole list needs nothing of the page that asked. Rows without a position get their index.
    function arrangeView(list, view, now) {
        const rows = list.map((t, i) => t.position !== undefined ? t : Object.assign({}, t, {
                "position": i
            }));
        const found = Catalog.filterText(rows, view.filter);
        if (view.sortKey === "position")
            return view.descending ? found.slice().reverse() : found;
        return CatalogService.refine(found, "tracks", {
            "sort": view.sortKey,
            "descending": view.descending,
            "lines": view.lines,
            "lineOptions": view.lineOptions,
            "listId": view.listId,
            "now": now === true
        });
    }

    // {tracks, at}: the whole list as the view shows it, and the row to start from (view.position and view.id name the
    // clicked row; the first row without them)
    function viewPlan(list, view) {
        // a live playlist's tracks come without places; these are the rows its page shows
        const rows = list.every(t => t.position !== undefined) ? list : Catalog.playlistRows(list, t => t);
        const shown = arrangeView(rows, view, true);
        return {
            "tracks": shown,
            "at": Catalog.viewStart(shown, view)
        };
    }

    // playlistTracks as the playlist's page shows them, see Catalog.playlistRows
    function positionedTracks(id) {
        return Catalog.playlistRows(playlist(id)?.items ?? [], ref => CatalogService.track(ref));
    }

    // the index in playlistTracks(id) of the item at position, which skips items that don't resolve
    function resolvedIndex(id, position) {
        return (playlist(id)?.items ?? []).slice(0, position).filter(ref => CatalogService.track(ref) !== null).length;
    }

    // the playlists to browse, with counts and libraries from their loaded tracks; filter and sort with
    // CatalogService.refine
    function listed(libraryId) {
        let list = playlists.filter(p => !hiddenIds[p.id] && (p.kind === "local" || CatalogService.enabledLibrary(p.library))).map(p => {
            const items = playlistTracks(p.id);
            return Object.assign({}, p, {
                "trackCount": p.loaded === false ? p.trackCount : items.length,
                "duration": p.loaded === false ? p.duration : items.reduce((sum, t) => sum + t.duration, 0),
                "libraries": p.kind === "server" ? [p.library] : items.map(t => t.library).filter((id, i, all) => all.indexOf(id) === i)
            });
        });
        if (libraryId)
            list = list.filter(p => p.library === libraryId || (p.kind === "local" && p.libraries.indexOf(libraryId) >= 0));
        return list;
    }

    // done(id) runs once the playlist exists; libraryId "" makes a local playlist. tracks: refs to start with
    // (a server playlist takes its own server's)
    function createPlaylist(name, libraryId, done, tracks, reason) {
        const created = p => {
            // the playlists event may have listed it already
            root.playlists = root.playlists.filter(o => o.id !== p.id).concat([p]);
            done?.(p.id);
        };
        if (!libraryId) {
            DaemonBridge.request("localPlaylists.create", {
                "name": name,
                "tracks": Catalog.refsOf(tracks ?? []),
                "reason": reason ?? ""
            }, I18n.tr("Couldn't create the playlist", "toast when making a new playlist fails"), result => created(Catalog.localPlaylist(result, null)));
            return;
        }
        DaemonBridge.request("playlists.create", {
            "library": libraryId,
            "name": name,
            "tracks": (tracks ?? []).filter(t => t.library === libraryId).map(t => t.id),
            "reason": reason ?? ""
        }, I18n.tr("Couldn't create the playlist", "toast when making a new playlist fails"), result => created(Catalog.playlist(result, null)));
    }

    // Adds what fits (a server playlist takes only its server's tracks) and returns how many were skipped.
    function addToPlaylist(id, refs, failed, reason) {
        const target = playlist(id);
        if (!target)
            return 0;
        const parts = CatalogService.partition("playlistAdd", refs.map(r => CatalogService.track(r) ?? r), target);
        if (parts.ok.length > 0)
            _addAsking(id, parts.ok, failed, reason);
        return parts.skipped;
    }

    // One asks first about tracks the playlist has already, so a playlist that isn't loaded is read before anything
    // is sent.
    function _addAsking(id, tracks, failed, reason) {
        _adds.push(id, next => root._runAdd(id, tracks, failed, reason, next));
    }

    function _runAdd(id, tracks, failed, reason, next) {
        const drop = () => {
            failed?.();
            next();
        };
        const send = chosen => {
            const p = root.playlist(id);
            if (p && chosen.length > 0)
                root._add(p, chosen, failed, reason, next);
            else
                drop();
        };
        const check = () => {
            root._adds.read(id);
            const p = root.playlist(id);
            const rest = Catalog.notHeld(p?.items ?? [], tracks);
            if (!p || rest.length === tracks.length) {
                send(tracks);
                return;
            }
            root._ask({
                "name": p.name,
                // the playlist's own row: a dropped reference may not name the track
                "title": tracks.length === 1 ? p.items[Catalog.trackPositions(p.items, tracks)[0]].title : "",
                "doubled": tracks.length - rest.length,
                "count": tracks.length,
                "answer": choice => send(choice === "add" ? tracks : choice === "skip" ? rest : [])
            });
        };
        const target = playlist(id);
        if (!target || Catalog.holdsWhole(target) && !_adds.mustRead(id)) {
            check();
            return;
        }
        DaemonBridge.notice(I18n.tr("Adding to “%1”", "toast while a playlist is read before tracks are added to it, %1 is the playlist").arg(target.name));
        loadPlaylist(id, check, drop);
    }

    // Playlists are added to side by side, but there is one dialog: their questions wait for each other.
    function _ask(question) {
        _questions.push(question);
        if (!duplicateQuestion && !nextQuestion.running)
            duplicateQuestion = _questions.shift();
    }

    // choice: "add" (all of them), "skip" (only the new ones) or "" (nothing)
    function answerDuplicates(choice) {
        const question = duplicateQuestion;
        if (!question)
            return;
        duplicateQuestion = null;
        // the dialog closes in between, so a double click can't answer the next question too
        if (_questions.length > 0)
            nextQuestion.restart();
        question.answer(choice);
    }

    Timer {
        id: nextQuestion
        interval: Theme.expressiveDurations.normal
        onTriggered: root.duplicateQuestion = root._questions.shift() ?? null
    }

    // Opens the sharing of an own playlist of a server that has it.
    function share(id) {
        const p = playlist(id);
        if (!p)
            return;
        stopSharing();
        sharing = {
            "name": p.name,
            "library": p.library,
            "rawId": p.rawId
        };
        _readSharing();
    }

    function stopSharing() {
        sharing = null;
        sharingVisibility = "";
        sharingUnread = false;
        sharingBusy = false;
        inviteLink = "";
    }

    function _stopSharingOf(libraryId) {
        if (sharing?.library === libraryId)
            stopSharing();
    }

    function setVisibility(visibility) {
        if (visibility === sharingVisibility)
            return;
        _changeSharing("playlists.setVisibility", {
            "visibility": visibility
        }, I18n.tr("Couldn't change who can see it", "toast when changing a playlist between private, unlisted and public fails"));
    }

    function createInvite() {
        // the dialog says that the link makes a private playlist unlisted
        _changeSharing("playlists.createInvite", {
            "unlist": sharingVisibility === "private"
        }, reply => reply.code === "playlistExposed" ? I18n.tr("Couldn't create the link. The playlist may be unlisted now.", "toast when making a playlist's invite link fails and the playlist can't be made private again") : I18n.tr("Couldn't create the link", "toast when making a playlist's invite link fails"), result => {
            root.inviteLink = result.link;
        });
    }

    function withdrawInvite() {
        _changeSharing("playlists.withdrawInvite", {}, I18n.tr("Couldn't withdraw the link", "toast when stopping a playlist's invite link fails"), () => {
            root.inviteLink = "";
            DaemonBridge.notice(I18n.tr("Link withdrawn", "toast after a playlist's invite link was stopped"));
        });
    }

    function copyInvite() {
        Quickshell.clipboardText = inviteLink;
        DaemonBridge.notice(I18n.tr("Link copied", "toast after a link was copied to the clipboard"));
    }

    // A reply for a sharing that is closed by now changes nothing. What came of a change is read back, failed or not.
    function _changeSharing(method, params, failText, then) {
        const at = sharing;
        if (!at || sharingBusy)
            return;
        sharingBusy = true;
        DaemonBridge.request(method, Object.assign({
            "library": at.library,
            "id": at.rawId
        }, params), failText, result => {
            if (root.sharing !== at)
                return;
            then?.(result);
            root._readSharing();
        }, () => {
            if (root.sharing === at)
                root._readSharing();
        }, 60000);
    }

    function _readSharing() {
        const at = sharing;
        sharingBusy = true;
        DaemonBridge.request("playlists.sharing", {
            "library": at.library,
            "id": at.rawId
        }, null, result => {
            if (root.sharing !== at)
                return;
            root.sharingVisibility = result.visibility;
            // a private playlist's link is dead
            if (result.visibility === "private")
                root.inviteLink = "";
            root.sharingUnread = false;
            root.sharingBusy = false;
        }, () => {
            if (root.sharing !== at)
                return;
            root.sharingVisibility = "";
            root.sharingUnread = true;
            root.sharingBusy = false;
        });
    }

    // The daemon would refuse tracks the playlist has; by now the question is settled, hence duplicates: "add".
    function _add(p, tracks, failed, reason, done) {
        const now = Math.floor(Date.now() / 1000);
        const undo = _show(p.id, (p.items ?? []).concat(tracks.map(t => Catalog.putIn(t, now))));
        const revert = () => {
            root._adds.failed(p.id);
            undo();
            failed?.();
            done();
        };
        if (p.kind === "local")
            _editLocal(p, "localPlaylists.add", {
                "tracks": Catalog.refsOf(tracks),
                "reason": reason ?? "",
                "duplicates": "add"
            }, revert, done);
        else
            _updatePlaylist(p, {
                "add": tracks.map(t => t.id),
                "reason": reason ?? "",
                "duplicates": "add"
            }, revert, done);
    }

    function renamePlaylist(id, name) {
        const p = playlist(id);
        if (!p)
            return;
        _patchPlaylist(id, {
            "name": name
        });
        const revert = () => root._patchPlaylist(id, {
                "name": p.name
            });
        if (p.kind === "local")
            _editLocal(p, "localPlaylists.rename", {
                "name": name
            }, revert);
        else
            _updatePlaylist(p, {
                "name": name
            }, revert);
    }

    // Shows a playlist's tracks at once (only when they are loaded); returns the function that puts the old ones back
    // and loads what the server has.
    function _show(id, items) {
        const p = playlist(id);
        if (!p?.loaded)
            return () => {};
        const patch = PlaylistEdits.shown(p, items);
        _patchPlaylist(id, patch);
        return () => {
            root._patchPlaylist(id, PlaylistEdits.rollback(root._find(id), patch, p));
            root.loadPlaylist(id);
        };
    }

    // cover: {type: "auto"} (mosaic of the first albums) | {type: "art", library, id} | {type: "shape", accent, shape}
    function setPlaylistCover(id, cover) {
        const p = playlist(id);
        if (!CatalogService.allows("playlistCover", p))
            return;
        _patchPlaylist(id, {
            "cover": cover
        });
        _editLocal(p, "localPlaylists.setCover", {
            "cover": cover
        }, () => root._patchPlaylist(id, {
                "cover": p.cover
            }));
    }

    // order: the new order as old indexes, from a drag that moved one track
    function reorderPlaylist(id, order) {
        const p = playlist(id);
        const move = Catalog.singleMove(order);
        if (!CatalogService.allows("playlistReorder", p) || !move)
            return;
        // the list view puts its rows back once this returns, so the order changes first
        const undo = _show(id, PlaylistEdits.moved(p.items ?? [], move.from, move.to));
        if (p.kind === "local") {
            _editLocal(p, "localPlaylists.move", move, undo);
            return;
        }
        DaemonBridge.request("playlists.move", {
            "library": p.library,
            "id": p.rawId,
            "from": move.from,
            "to": move.to,
            "expect": PlaylistEdits.expectMove(p.items, move.from, move.to)
        }, I18n.tr("Couldn't change the playlist", "toast when renaming, adding to, removing from or reordering a playlist fails"), null, undo);
    }

    // A copy is always local, so it can take tracks from any library. done(id) runs with the copy's id.
    function duplicatePlaylist(id, done) {
        const p = playlist(id);
        if (!p)
            return;
        const params = {
            "id": p.rawId,
            "name": I18n.tr("%1 (copy)", "name of a duplicated playlist").arg(p.name)
        };
        if (p.kind === "server")
            params.library = p.library;
        DaemonBridge.request("localPlaylists.duplicate", params, I18n.tr("Couldn't duplicate the playlist", "toast when copying a playlist fails"), result => {
            const copy = Catalog.localPlaylist(result, null);
            root.playlists = root.playlists.filter(o => o.id !== copy.id).concat([copy]);
            done?.(copy.id);
        });
    }

    function removeFromPlaylist(id, indexes, failed) {
        removeEntries(id, entriesAt(id, indexes), failed);
    }

    // entries: from entriesAt. Returns the removal, for restoreRemoval.
    function removeEntries(id, entries, failed) {
        const p = playlist(id);
        if (!p || entries.length === 0) {
            failed?.();
            return null;
        }
        const removal = PlaylistEdits.removal(id, p.items, entries);
        const undo = _show(id, removal.left);
        const positions = entries.map(e => e.position);
        const revert = () => {
            PlaylistEdits.settle(removal, false);
            undo();
            failed?.();
        };
        const done = () => {
            if (PlaylistEdits.settle(removal, true))
                root._restore(removal);
        };
        if (p.kind === "local")
            _editLocal(p, "localPlaylists.remove", {
                "positions": positions
            }, revert, done);
        else
            _updatePlaylist(p, {
                "remove": positions,
                "expect": PlaylistEdits.expectRemoval(p.items, entries)
            }, revert, done);
        return removal;
    }

    // finished() runs once the daemon answered, either way
    function deletePlaylist(id, finished) {
        const p = _find(id);
        if (!p || !CatalogService.allows("playlistDelete", p)) {
            setHidden(id, false);
            finished?.();
            return;
        }
        const done = () => {
            root.playlists = root.playlists.filter(o => o.id !== id);
            root.setHidden(id, false);
            finished?.();
        };
        const failed = () => {
            root.setHidden(id, false);
            finished?.();
        };
        if (p.kind === "local")
            DaemonBridge.request("localPlaylists.delete", {
                "id": p.rawId
            }, I18n.tr("Couldn't delete the playlist", "toast when deleting a playlist fails"), done, failed);
        else
            DaemonBridge.request("playlists.delete", {
                "library": p.library,
                "id": p.rawId
            }, I18n.tr("Couldn't delete the playlist", "toast when deleting a playlist fails"), done, failed);
    }

    // hides a playlist while its delete can still be undone
    function setHidden(id, hidden) {
        if ((hiddenIds[id] === true) === hidden)
            return;
        const next = Object.assign({}, hiddenIds);
        if (hidden)
            next[id] = true;
        else
            delete next[id];
        hiddenIds = next;
    }

    // [{position, track}] for the entries at these positions. tracks: the ones the user saw there, so that a list that
    // changed since then is noticed.
    function entriesAt(id, positions, tracks) {
        return PlaylistEdits.entriesAt(playlist(id)?.items ?? [], positions, tracks);
    }

    // Puts removed entries back, once the daemon has removed them: where they were if that place can still be told.
    function restoreRemoval(removal) {
        if (removal && PlaylistEdits.requestUndo(removal))
            _restore(removal);
    }

    // lowest position first, each request after the last; a server appends the tracks, then moves them into place
    function _restore(removal) {
        const id = removal.id;
        const entries = removal.entries;
        const p = playlist(id);
        if (!p)
            return;
        const failText = I18n.tr("Couldn't change the playlist", "toast when renaming, adding to, removing from or reordering a playlist fails");
        if (p.kind === "local") {
            const next = i => {
                if (i < entries.length)
                    DaemonBridge.request("localPlaylists.add", {
                        "id": p.rawId,
                        "tracks": Catalog.refsOf([entries[i].track]),
                        "at": entries[i].position,
                        "reason": "undo"
                    }, failText, () => next(i + 1));
            };
            next(0);
            return;
        }
        const plan = PlaylistEdits.undoPlan(removal, p.items ?? [], CatalogService.allows("playlistReorder", p));
        const reload = () => root.loadPlaylist(id);
        // no message for a refused move: the tracks are back by then, at the end
        const move = i => {
            if (i < plan.moves.length)
                DaemonBridge.request("playlists.move", Object.assign({
                    "library": p.library,
                    "id": p.rawId
                }, plan.moves[i]), null, () => move(i + 1), reload);
        };
        _updatePlaylist(p, {
            "add": plan.add,
            "reason": "undo"
        }, reload, () => move(0));
    }

    // every track of a playlist into the queue, at the end or next
    function enqueuePlaylist(id, next, from) {
        const p = playlist(id);
        if (!p)
            return;
        const failText = I18n.tr("Couldn't add to the queue", "toast when adding tracks to the play queue fails");
        if (p.kind === "server") {
            DaemonBridge.request("queue.add", PlayerService.shelfParams({
                "playlist": p.id,
                "next": next === true
            }, from), failText);
            return;
        }
        loadPlaylist(id, () => {
            const refs = Catalog.refsOf(root.playlist(id)?.items ?? []);
            if (refs.length > 0)
                DaemonBridge.request("queue.add", PlayerService.shelfParams({
                    "tracks": refs,
                    "next": next === true
                }, from), failText);
        });
    }

    // path: an absolute playlist file or Metrolist backup, told apart by the daemon; done(id) with the new playlist
    // of a file
    function importPlaylist(path, done) {
        // reading a large backup takes a while
        root._importing++;
        DaemonBridge.request("localPlaylists.import", {
            "path": path
        }, reply => _importFailure(reply.code), result => {
            root._importing--;
            if (result.backup) {
                DaemonBridge.notice(_backupNotice(result.backup));
                summaryShown.restart();
                return;
            }
            _flushImportNotices();
            const created = Catalog.localPlaylist(result.playlist, null);
            root.playlists = root.playlists.filter(o => o.id !== created.id).concat([created]);
            if (result.missed > 0)
                DaemonBridge.notice(I18n.tr("Imported. %1 not found.", "snackbar after a playlist import, %1 is a count such as 20 tracks").arg(Phrases.tracks(result.missed)));
            done?.(created.id);
        }, () => {
            root._importing--;
            _flushImportNotices();
        }, 120000);
    }

    property int _importing: 0
    property var _heldNotices: []

    // There is one snackbar: what the background work reports waits for the summary of the reply.
    function _importNotice(text) {
        _heldNotices = _heldNotices.concat([text]);
        _flushImportNotices();
    }

    function _flushImportNotices() {
        if (_importing > 0 || summaryShown.running || _heldNotices.length === 0)
            return;
        DaemonBridge.notice(_heldNotices.join(" "));
        _heldNotices = [];
    }

    Timer {
        id: summaryShown
        interval: PlayerMetrics.snackbarDuration
        onTriggered: root._flushImportNotices()
    }

    function _importFailure(code) {
        switch (code) {
        case "needsYouTubeMusic":
            return I18n.tr("Add a YouTube Music source first.", "why a playlist or backup with YouTube songs can't be imported");
        case "notABackup":
            return I18n.tr("This isn't a Metrolist backup", "toast when an imported zip file is something else");
        case "importRunning":
            return I18n.tr("An import is still running", "toast when a second backup import is started");
        case "backupUnreadable":
            return I18n.tr("The backup is damaged or too large", "toast when a Metrolist backup can't be read");
        }
        return I18n.tr("Couldn't import the file", "toast when reading a playlist file or backup fails");
    }

    // what the reply already has; account playlists, likes and follows follow
    function _backupNotice(sum) {
        const parts = [sum.playsFailed ? I18n.tr("Backup imported without listening history. Playlists: %1.", "snackbar after a backup import, %1 is a count").arg(sum.playlists) : I18n.tr("Backup imported. Playlists: %1, plays: %2.", "snackbar after a backup import, both are counts").arg(sum.playlists).arg(sum.plays)];
        if (sum.pending > 0)
            parts.push(I18n.tr("Checking account playlists: %1.", "snackbar after a backup import, %1 is a count").arg(sum.pending));
        if (sum.likes + sum.follows > 0)
            parts.push(I18n.tr("Adding likes and follows: %1.", "snackbar after a backup import, %1 is a count").arg(sum.likes + sum.follows));
        if (sum.unavailable.length > 0)
            parts.push(_emptyPlaylists(sum.unavailable.length));
        return parts.join(" ");
    }

    function _emptyPlaylists(count) {
        return I18n.tr("Playlists without tracks: %1.", "snackbar after a backup import, %1 is a count").arg(count);
    }

    function _onLocalEvent(e) {
        switch (e.type) {
        case "likesNotSent":
            _importNotice(I18n.tr("Likes and follows not sent: %1. Import again later.", "snackbar after a backup import, %1 is a count").arg(e.count));
            break;
        case "importedPlaylists":
            {
                const parts = [];
                if (e.unavailable > 0)
                    parts.push(_emptyPlaylists(e.unavailable));
                if (e.incomplete > 0)
                    parts.push(I18n.tr("Playlists only partly imported: %1. Import again later.", "snackbar after a backup import, %1 is a count").arg(e.incomplete));
                if (parts.length > 0)
                    _importNotice(parts.join(" "));
                break;
            }
        case "folders":
            _refreshFolders();
            break;
        default:
            _refreshLocal(e.id);
        }
    }

    // path: an absolute .m3u8 or .pls file to write
    function exportPlaylist(id, path) {
        const p = playlist(id);
        if (p?.kind !== "local")
            return;
        DaemonBridge.request("localPlaylists.export", {
            "id": p.rawId,
            "path": path
        }, I18n.tr("Couldn't export the playlist", "toast when writing a playlist file fails"), result => {
            if (result.skipped > 0)
                DaemonBridge.notice(I18n.tr("Exported %1. Skipped %2 without a local file.", "snackbar after a playlist export, %1 is a count such as 20 tracks, %2 a number").arg(Phrases.tracks(result.written)).arg(result.skipped));
            else
                DaemonBridge.notice(I18n.tr("Exported %1", "snackbar after a playlist export, %1 is a count such as 20 tracks").arg(Phrases.tracks(result.written)));
        });
    }

    // then() runs once the playlist's tracks are in, failed({error, code}) if they can't be read; quiet leaves
    // telling the user to failed(). first: a long server playlist may answer with its first page only (partial),
    // for a page that shows it at once; everything else gets the whole list.
    function loadPlaylist(id, then, failed, quiet, first) {
        const p = playlist(id);
        if (!p) {
            then?.();
            return;
        }
        const local = p.kind === "local";
        const params = local ? {
            "id": p.rawId
        } : {
            "library": p.library,
            "id": p.rawId
        };
        if (first === true && !local)
            params.first = true;
        if (first === true && !local)
            forgetEnd(p.library, p.rawId);
        const ticket = Replies.issue(_loadTickets, id);
        DaemonBridge.call(local ? "localPlaylists.get" : "playlists.get", params, result => {
            if (result.error) {
                // a newer request has brought the whole list meanwhile
                if (!Replies.isLatest(root._loadTickets, id, ticket) && Catalog.holdsWhole(root.playlist(id))) {
                    then?.();
                    return;
                }
                root.log.warn("playlist", id, result.error);
                if (!quiet)
                    DaemonBridge.notice(I18n.tr("Couldn't load the playlist", "toast when a playlist's tracks can't be loaded"));
                failed?.(result);
                return;
            }
            const old = root.playlist(id);
            // a reply in part to a request for the whole list means the service cut it short; and a copy that
            // holds everything is never replaced by the first page of it
            const cut = result.partial === true && first !== true;
            const partial = result.partial === true && first === true;
            const stale = !Replies.apply(root._loadTickets, id, ticket, !partial && !cut, Catalog.holdsWhole(old));
            if (stale || partial && Catalog.holdsWhole(old)) {
                then?.();
                return;
            }
            root._patchPlaylist(id, Object.assign(local ? Catalog.localPlaylist(result, old) : Catalog.playlist(result, old), {
                "loaded": true,
                "partial": partial,
                "cut": cut,
                "items": (result.tracks ?? []).map(t => Catalog.track(t))
            }));
            if (cut)
                DaemonBridge.notice(I18n.tr("Some tracks couldn't be loaded", "toast when a playlist of an online library loaded only in part"));
            if (partial) {
                const ended = endOf(p.library, p.rawId);
                if (ended)
                    _finishPartial(id, ended.ok);
            }
            then?.();
        });
    }

    // asks again for the playlists of a library that couldn't list them
    function retryList(libraryId) {
        _setListFailure(libraryId, undefined);
        _listServer(libraryId);
    }

    function _setListFailure(libraryId, failure) {
        if (!failure && !listFailures[libraryId])
            return;
        const next = Object.assign({}, listFailures);
        if (failure)
            next[libraryId] = failure;
        else
            delete next[libraryId];
        listFailures = next;
    }

    property var _loadTickets: Replies.tickets()
    property var _listTickets: Replies.tickets()

    function _listServer(libraryId, then) {
        if (!CatalogService.hasCapability(libraryId, "playlists"))
            return;
        const ticket = Replies.issue(_listTickets, libraryId);
        DaemonBridge.call("playlists.list", {
            "library": libraryId
        }, list => {
            if (list.error) {
                if (Replies.isLatest(root._listTickets, libraryId, ticket))
                    root._setListFailure(libraryId, list);
                return;
            }
            // a list older than the one shown changes nothing, but its caller still waits for then
            if (Replies.apply(root._listTickets, libraryId, ticket, false, false)) {
                root._setListFailure(libraryId, undefined);
                root.playlists = root.playlists.filter(p => p.library !== libraryId).concat(list.map(p => Catalog.playlist(p, root.playlist(p.library + ":" + p.id))));
                root.listedLibraries = Object.assign({}, root.listedLibraries, {
                    [libraryId]: true
                });
            }
            then?.();
        });
    }

    // the rest of a playlist that came in part is loaded (ok) or couldn't be
    signal playlistEnded(string library, string id, bool ok)

    // a server playlist changed, here or on another device; or the daemon has the rest of one it first answered in part
    function _onPlaylistsEvent(e) {
        _listServer(e.library, () => {
            if (root.playlist(e.library + ":" + e.id)?.loaded)
                root.loadPlaylist(e.library + ":" + e.id);
        });
    }

    // The end of a playlist's load can come before the reply it ends, so it is remembered for a while
    property var _ends: []
    property var _reloading: ({})
    readonly property int endsMaxAge: 30000
    readonly property int endsMax: 16

    // {ok} when the daemon recently said the load of this playlist ended, else undefined
    function endOf(library, rawId) {
        return Catalog.endsFind(_ends, library + ":" + rawId, Date.now(), endsMaxAge);
    }

    // a new request starts without the end of an earlier load
    function forgetEnd(library, rawId) {
        _ends = _ends.filter(e => e.key !== library + ":" + rawId);
    }

    function _onLoadEvent(e) {
        if (e.type !== "playlistComplete" && e.type !== "playlistFailed")
            return;
        const ok = e.type === "playlistComplete";
        _ends = Catalog.endsRemember(_ends, e.library + ":" + e.id, ok, Date.now(), endsMaxAge, endsMax);
        _finishPartial(e.library + ":" + e.id, ok);
        playlistEnded(e.library, e.id, ok);
    }

    // a copy that came in part takes the rest (reloaded whole) or is marked whole with a toast when it couldn't
    function _finishPartial(id, ok) {
        if (playlist(id)?.partial !== true)
            return;
        if (ok) {
            // several readers each get an end event
            if (_reloading[id])
                return;
            _reloading[id] = true;
            loadPlaylist(id, () => delete root._reloading[id], () => {
                delete root._reloading[id];
                root._finishPartial(id, false);
            }, true);
            return;
        }
        // cut: what loaded stays, and the next open reads the playlist again
        _patchPlaylist(id, {
            "partial": false,
            "cut": true
        });
        DaemonBridge.notice(I18n.tr("Some tracks couldn't be loaded", "toast when a playlist of an online library loaded only in part"));
    }

    // what to tell once when the daemon runs without local playlists
    property string unavailable: ""

    // why the daemon runs without local playlists, from its reply
    function _unavailableText(error) {
        if (/is damaged/.test(error))
            return I18n.tr("Playlists are damaged. Restore a backup to get them back.", "toast when the playlists file can't be read");
        if (/newer version/.test(error))
            return I18n.tr("Playlists need a newer version of the app.", "toast when the playlists file is from a newer version");
        if (/locked/.test(error))
            return I18n.tr("Another program has locked the playlists file.", "toast when the playlists can't be opened");
        if (/permission/.test(error))
            return I18n.tr("No permission to read the playlists file.", "toast when the playlists can't be opened");
        if (/reached/.test(error))
            return I18n.tr("The playlists file can't be reached.", "toast when the drive or folder of the playlists is missing");
        return I18n.tr("Couldn't open the playlists file.", "toast when the playlists can't be opened");
    }

    function _listedLocal() {
        listedLibraries = Object.assign({}, listedLibraries, {
            "": true
        });
    }

    // changedId: the local playlist an edit touched, reloaded when it is open
    function _refreshLocal(changedId) {
        DaemonBridge.request("localPlaylists.list", null, null, list => {
            const local = list.map(p => Catalog.localPlaylist(p, root.playlist(":" + p.id)));
            root.playlists = root.playlists.filter(p => p.kind !== "local").concat(local);
            root._listedLocal();
            root.unavailable = "";
            for (const p of local) {
                if (p.loaded && (changedId === undefined || p.id === ":" + changedId))
                    root.loadPlaylist(p.id);
            }
        }, error => {
            // nothing more is coming, so no page waits for it
            root._listedLocal();
            root.unavailable = root._unavailableText(error);
        });
    }

    function _patchPlaylist(id, patch) {
        playlists = playlists.map(p => p.id === id ? Object.assign({}, p, patch) : p);
    }

    // the playlists and localPlaylists events reload the playlist afterwards
    function _updatePlaylist(p, params, failed, done) {
        if (!p)
            return;
        DaemonBridge.request("playlists.update", Object.assign({
            "library": p.library,
            "id": p.rawId
        }, params), I18n.tr("Couldn't change the playlist", "toast when renaming, adding to, removing from or reordering a playlist fails"), done, failed);
    }

    function _editLocal(p, method, params, failed, done) {
        if (!p)
            return;
        DaemonBridge.request(method, Object.assign({
            "id": p.rawId
        }, params), I18n.tr("Couldn't change the playlist", "toast when renaming, adding to, removing from or reordering a playlist fails"), done, failed);
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("localPlaylists", e => root._onLocalEvent(e));
        DaemonBridge.subscribeTopic("playlists", e => root._onPlaylistsEvent(e));
        DaemonBridge.subscribeTopic("playlistLoad", e => root._onLoadEvent(e));
        if (DaemonBridge.subscribed) {
            _refreshLocal();
            _refreshFolders();
        }
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refreshLocal();
            root._refreshFolders();
        }
    }

    Connections {
        target: CatalogService

        function onLibraryLoaded(id) {
            root._listServer(id);
        }

        // only a list that couldn't be read is asked again
        function onLibraryUnchanged(id) {
            if (root.listFailures[id] || !root.listedLibraries[id])
                root._listServer(id);
        }

        // the list is read again with the catalog; open ones need their tracks too
        function onLibraryRefilled(id) {
            root.playlists.filter(p => p.library === id && p.loaded).forEach(p => root.loadPlaylist(p.id, null, null, true));
        }

        function onLibraryDropped(id) {
            root.playlists = root.playlists.filter(p => p.library !== id);
            root._stopSharingOf(id);
        }

        function onAccountChanged(id) {
            root._stopSharingOf(id);
        }
    }
}
