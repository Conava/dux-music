pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Transfer.js" as Transfer

// How far the albums, playlists, artists and tracks in view are kept on this device (the daemon's cache) and
// saved as files. Views register what they show with a TransferWatch; this asks the daemon for it, follows the
// cacheState and saveState topics while anything is watched, and answers lookups. What events and answers do to
// the state, and when a toast is due, is decided in Transfer.js. Actions are SettingsService's (keeping) and
// SaveService's (saving).
Singleton {
    id: root

    readonly property var log: Log.scoped("TransferService")

    property var model: Transfer.emptyModel()
    readonly property var keepMaps: model.keep
    readonly property var saveMaps: model.save
    // rows keep room for two marks from the moment anything is kept, saved or running (or a mark was seen), so the row
    // ends don't shift as the first mark shows up while scrolling
    readonly property int markSlots: Transfer.reserveMarks({
        "rules": SettingsService.cacheRules().length,
        "copies": SettingsService.cache.count ?? 0,
        "saveRules": SaveService.rules.length,
        "running": SaveService.running !== null,
        "seen": _seenMarks
    }) ? 2 : 0
    property bool _seenMarks: false

    onModelChanged: {
        if (!_seenMarks && Transfer.markSlots(model) > 0)
            _seenMarks = true;
    }

    // the live TransferWatch objects
    property var _watches: []
    property bool _following: false
    readonly property int askDelay: 60

    function keepItem(ref) {
        return ref ? keepMaps.items[Transfer.itemKey(ref)] : undefined;
    }

    function saveItem(ref) {
        return ref ? saveMaps.items[Transfer.itemKey(ref)] : undefined;
    }

    function keepTrack(ref) {
        return ref ? keepMaps.tracks[Transfer.trackKey(ref)] : undefined;
    }

    function saveTrack(ref) {
        return ref ? saveMaps.tracks[Transfer.trackKey(ref)] : undefined;
    }

    // Called by TransferWatch when it is created or what it shows changes; the same key set asks nothing new.
    function watch(w) {
        const sig = JSON.stringify(Transfer.wanted([w]).items.map(Transfer.itemKey).concat(Transfer.wanted([w]).tracks));
        const known = _watches.indexOf(w) >= 0;
        if (known && w.signature === sig)
            return;
        w.signature = sig;
        if (!known) {
            _watches = _watches.concat([w]);
            if (_watches.length === 1)
                _follow(true);
        }
        askTimer.restart();
    }

    function unwatch(w) {
        const rest = _watches.filter(x => x !== w);
        if (rest.length === _watches.length)
            return;
        _watches = rest;
        if (rest.length === 0) {
            _follow(false);
            model = Transfer.pruneModel(model, Transfer.wanted([]));
        } else {
            askTimer.restart();
        }
    }

    function _ask() {
        const want = Transfer.wanted(_watches);
        model = Transfer.pruneModel(model, want);
        ask(want.items, want.tracks, null);
    }

    // Asks for items (refs) and tracks ("library:id"); what isn't watched is dropped on arrival. then() runs once the
    // answers are in or have failed, for a menu that wants to open with them.
    function ask(items, tracks, then) {
        if (!DaemonBridge.connected) {
            then?.();
            return;
        }
        // a pending pick has no id, and one empty ref makes the daemon refuse the whole batch
        items = items.filter(i => (i.id ?? "") !== "");
        tracks = tracks.filter(k => /^[^:]+:.+/.test(k));
        const seen = model.events;
        const requests = [];
        // the save location may have been changed from the command line
        if (then && SaveService.available)
            SaveService.refresh();
        for (const a of Transfer.asks(items, tracks)) {
            requests.push(["keep", "cache.state", a]);
            if (SaveService.available)
                requests.push(["save", "save.state",
                    {
                        "items": a.items.filter(i => i.library !== ""),
                        "tracks": a.tracks
                    }
                ]);
        }
        let waiting = requests.length;
        if (waiting === 0) {
            then?.();
            return;
        }
        for (const r of requests) {
            DaemonBridge.call(r[1], r[2], reply => {
                if (!reply.error)
                    root._answered(r[0], reply, seen);
                if (--waiting === 0)
                    then?.();
            });
        }
    }

    function _answered(which, reply, seen) {
        const out = Transfer.reply(model, which, reply, seen, Transfer.wanted(_watches));
        model = out.model;
        if (out.reask)
            askTimer.restart();
    }

    function _onEvent(which, e) {
        const out = Transfer.applyEvent(model, which, e, Transfer.wanted(_watches), _watches.some(w => (w.tracks ?? []).length > 0));
        model = out.model;
        for (const t of out.toasts)
            root._toast(t);
        if (out.reask)
            askTimer.restart();
    }

    function _toast(t) {
        if (t.type === "waiting")
            DaemonBridge.notice(Phrases.join(I18n.tr("Keeping paused", "state of keeping tracks on this device"), Phrases.waiting(t.code)));
        else
            DaemonBridge.notice(t.count === 1 ? I18n.tr("Kept 1 track", "toast when one track was kept on this device") : I18n.tr("Kept %1 tracks", "toast when tracks were kept on this device").arg(t.count));
    }

    function _follow(on) {
        if (_following === on)
            return;
        _following = on;
        DaemonBridge.watchTopic("cacheState", on);
        DaemonBridge.watchTopic("saveState", on);
    }

    Timer {
        id: askTimer
        interval: root.askDelay
        onTriggered: root._ask()
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("cacheState", e => root._onEvent("keep", e), true);
        DaemonBridge.subscribeTopic("saveState", e => root._onEvent("save", e), true);
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            if (root._watches.length > 0)
                askTimer.restart();
        }
    }

    // a library that saves files turned up while views were showing items: their save state wasn't asked for
    Connections {
        target: SaveService

        function onAvailableChanged() {
            if (root._watches.length > 0)
                askTimer.restart();
        }
    }
}
