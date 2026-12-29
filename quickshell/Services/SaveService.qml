pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Transfer.js" as Transfer

// Saving tracks as files in folders: the save location, the rules, the file format, what is being saved and its
// toasts. Asks the daemon, and listens to its `save` topic, only while a library can save files. What each album,
// playlist, artist or track has come to is TransferService's.
Singleton {
    id: root

    readonly property var log: Log.scoped("SaveService")

    // "opus" | "aac"
    property string format: "opus"
    // where saves by hand go: {mode: "ask" | "folder", folder, default (the folder is the downloads folder because
    // none was chosen)}
    property var location: ({
            "mode": "ask",
            "folder": "",
            "default": true
        })
    // [{id, library, kind, itemId, name, folder}]
    property var rules: []
    // {done, total, waiting} while a job runs, null otherwise; waiting is the code of why it is paused, "" when it isn't
    property var running: null

    // libraries that can write files
    readonly property bool available: _anyWith("saveFiles")
    // libraries that save in a format of the user's choice
    readonly property bool formatAvailable: _anyWith("saveFormat")

    function _anyWith(capability) {
        return CatalogService.libraries.some(l => l.enabled && (l.capabilities ?? []).indexOf(capability) >= 0);
    }

    onAvailableChanged: _follow()

    function refresh() {
        DaemonBridge.call("save.status", null, r => {
            if (r.error)
                return;
            root.format = r.format ?? "opus";
            root.location = r.location ?? root.location;
            root.rules = r.rules ?? [];
            root.running = r.running ?? null;
        });
    }

    function setFormat(format) {
        const old = root.format;
        root.format = format;
        DaemonBridge.request("save.setFormat", {
            "format": format
        }, I18n.tr("Couldn't change the file format", "toast when the format of downloaded files can't be changed"), null, () => root.format = old);
    }

    // kind: favorites | playlist | album | artist | everything; id: the item's raw id for the last three
    function addRule(library, kind, id, folder, done) {
        const params = {
            "library": library,
            "kind": kind,
            "folder": folder
        };
        if (id)
            params.id = id;
        DaemonBridge.call("save.addRule", params, r => {
            if (r.error)
                DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't add the rule", "toast when a download rule can't be added"));
            else
                root.refresh();
            done?.(r);
        });
    }

    function removeRule(id) {
        const old = rules;
        rules = rules.filter(r => r.id !== id);
        DaemonBridge.request("save.removeRule", {
            "id": id
        }, I18n.tr("Couldn't remove the rule", "toast when a download rule can't be removed"), null, () => root.rules = old);
    }

    // mode: "ask" | "folder"; folder: an absolute path, "" for the downloads folder; either may be left out
    function setLocation(params) {
        const old = root.location;
        DaemonBridge.request("save.setLocation", params, I18n.tr("Couldn't change the download location", "toast when the folder tracks are downloaded to can't be changed"), r => root.location = r, () => root.location = old);
    }

    // Saves an album, playlist, artist or track once: ref {library, kind, id}; folder "" for the fixed one. done
    // gets the item's state, or {error, code}; needsFolder is {needsFolder: true} when the location asks.
    function saveItem(ref, folder, done) {
        const params = Object.assign({}, ref);
        if (folder !== "")
            params.folder = folder;
        DaemonBridge.call("save.item", params, r => {
            if (r.error) {
                if (r.code !== "saveNeedsFolder")
                    DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't download the tracks", "toast when downloading tracks to a folder fails"));
                done?.(r);
                return;
            }
            if (r.state === "done") {
                root._noticeOpen(I18n.tr("Already downloaded to %1", "toast when downloading an item that is already in the folder, %1 is the folder").arg(Transfer.baseName(r.folder)), ref);
            } else {
                root._began(ref);
                DaemonBridge.notice(root._startText(r.folder ?? ""));
            }
            done?.(r);
        });
    }

    // target: {ref, tracks}, what a menu entry was clicked on: an item, or tracks that belong to none
    function saveTarget(target, folder, done) {
        if (target.ref)
            saveItem(target.ref, folder, done);
        else if (target.tracks.length > 0)
            saveTracks(target.tracks, folder, done);
    }

    // refs: [{library, id}], for tracks that belong to no item (a selection, a playlist of this device); done gets
    // {queued} or {error, code}
    function saveTracks(all, folder, done) {
        // a pending pick has no id, and one empty ref makes the daemon refuse the whole list
        const refs = all.filter(Transfer.hasId);
        if (refs.length === 0) {
            done?.({
                "error": "no tracks",
                "code": ""
            });
            return;
        }
        DaemonBridge.call("save.tracks", {
            "tracks": refs,
            "folder": folder
        }, r => {
            if (r.error) {
                if (r.code !== "saveNeedsFolder")
                    DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't download the tracks", "toast when downloading tracks to a folder fails"));
                done?.(r);
                return;
            }
            // only the fixed folder can be opened afterwards: the daemon opens an item's folder or that one
            const where = folder === "" ? location.folder : folder;
            if (r.queued > 0) {
                root._began(null, folder === "");
                DaemonBridge.notice(root._startText(where));
            } else {
                root._saidNothingQueued(refs, where, folder === "" ? {} : null);
            }
            done?.(r);
        });
    }

    // Nothing was queued: the tracks are files already, or are waiting or being saved, or can't be. Say which.
    function _saidNothingQueued(refs, where, open) {
        DaemonBridge.call("save.state", {
            "tracks": refs.slice(0, 2000).map(Transfer.trackKey)
        }, r => {
            const folder = Transfer.baseName(where);
            switch (Transfer.alreadyKind(r.error ? [] : r.tracks ?? [])) {
            case "saved":
                root._noticeOpen(I18n.tr("Already downloaded to %1", "toast when downloading an item that is already in the folder, %1 is the folder").arg(folder), open);
                break;
            case "saving":
                DaemonBridge.notice(I18n.tr("Already downloading", "toast when downloading tracks that are already waiting or on their way"));
                break;
            default:
                DaemonBridge.notice(I18n.tr("Nothing new to download", "toast when downloading tracks that can't or need not be"));
            }
        });
    }

    function stopItem(ref) {
        DaemonBridge.request("save.cancel", ref, I18n.tr("Couldn't stop downloading", "toast when downloading tracks to a folder can't be stopped"), () => DaemonBridge.notice(I18n.tr("Stopped downloading", "toast after downloading tracks to a folder was stopped")));
    }

    // Shows a saved item's folder, or without a ref the save location, in the file manager.
    function openFolder(ref) {
        DaemonBridge.request("save.open", ref ?? {}, I18n.tr("Couldn't open the folder", "toast when the file manager can't be started"));
    }

    function _startText(folder) {
        return I18n.tr("Downloading to %1", "toast when downloading tracks to a folder starts, %1 is the folder's name").arg(Transfer.baseName(folder));
    }

    // What Open folder in the finish toast could open: each save since the last finish adds its own (an item's folder,
    // or the save location). With more than one the toast offers none, as it can't tell which it belongs to.
    property var _openTargets: []

    function _began(ref, canOpen) {
        const params = ref ?? (canOpen ? {} : null);
        const key = JSON.stringify(params);
        if (!_openTargets.some(t => t.key === key))
            _openTargets = _openTargets.concat([
                {
                    "key": key,
                    "params": params
                }
            ]);
        _toldWaiting = false;
    }

    // params: what Open folder opens; undefined for the saves of the run, null for none
    function _noticeOpen(text, params) {
        const open = params !== undefined ? params : _openTargets.length === 1 ? _openTargets[0].params : null;
        if (open === null)
            DaemonBridge.notice(text);
        else
            DaemonBridge.noticeAction(text, I18n.tr("Open folder", "button that shows a folder in the file manager"), () => root.openFolder(open));
    }

    // what the done event of a run says: saved, failed and skipped tracks
    function _finishText(e) {
        const saved = e.saved ?? 0;
        const left = (e.failed ?? 0) + (e.skipped ?? 0);
        if (saved === 0)
            return left > 0 ? I18n.tr("Couldn't download the tracks", "toast when downloading tracks to a folder fails") : "";
        if (left > 0)
            return I18n.tr("Downloaded %1 of %2 tracks", "toast when downloading finished and some tracks were left out, %1 is how many are there, %2 all").arg(saved).arg(saved + left);
        return saved === 1 ? I18n.tr("Downloaded 1 track", "toast when downloading one track to a folder finished") : I18n.tr("Downloaded %1 tracks", "toast when downloading tracks to a folder finished").arg(saved);
    }

    function _onEvent(e) {
        switch (e.type) {
        case "progress":
            running = {
                "done": e.done ?? 0,
                "total": e.total ?? 0,
                "waiting": e.waiting ?? ""
            };
            if (running.waiting !== "" && !_toldWaiting) {
                _toldWaiting = true;
                DaemonBridge.notice(Phrases.join(I18n.tr("Downloading paused", "state of downloading tracks to a folder"), Phrases.waiting(running.waiting)));
            }
            return;
        case "done":
            {
                running = null;
                _toldWaiting = false;
                refresh();
                const text = _finishText(e);
                if (text !== "")
                    _noticeOpen(text);
                _openTargets = [];
                return;
            }
        case "failed":
            // tracks that were left out show on their rows and in the finish toast
            if (!Transfer.isSkipCode(e.code ?? ""))
                DaemonBridge.notice(Phrases.reason(e.code ?? "saveFailed", e.error, e.track?.library ? CatalogService.libraryName(e.track.library) : ""));
            return;
        }
    }

    // the pause of this job was announced
    property bool _toldWaiting: false
    property bool _watching: false

    function _follow() {
        if (available === _watching)
            return;
        _watching = available;
        DaemonBridge.watchTopic("save", available);
        if (available && DaemonBridge.connected)
            refresh();
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("save", e => root._onEvent(e), true);
        _follow();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            if (root.available)
                root.refresh();
        }
    }
}
