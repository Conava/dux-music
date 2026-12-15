pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// Saving tracks as tagged files in folders: the rules, the file format and the running job. Asks the daemon,
// and listens to its `save` topic, only while a library can save files.
Singleton {
    id: root

    readonly property var log: Log.scoped("SaveService")

    // "opus" | "aac"
    property string format: "opus"
    // [{id, library, kind, itemId, name, folder}]
    property var rules: []
    // {done, total, waiting} while a job runs, null otherwise; waiting is the code of why it is paused, "" when it isn't
    property var running: null

    // libraries that can write files
    readonly property bool available: CatalogService.libraries.some(l => l.enabled && (l.capabilities ?? []).indexOf("saveFiles") >= 0)

    onAvailableChanged: _follow()

    function refresh() {
        DaemonBridge.call("save.status", null, r => {
            if (r.error)
                return;
            root.format = r.format ?? "opus";
            root.rules = r.rules ?? [];
            root.running = r.running ?? null;
        });
    }

    function setFormat(format) {
        const old = root.format;
        root.format = format;
        DaemonBridge.request("save.setFormat", {
            "format": format
        }, I18n.tr("Couldn't change the file format", "toast when the format of saved files can't be changed"), null, () => root.format = old);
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
                DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't add the rule", "toast when a save rule can't be added"));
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
        }, I18n.tr("Couldn't remove the rule", "toast when a save rule can't be removed"), null, () => root.rules = old);
    }

    // refs: [{library, id}]; done gets {queued} or {error, code}
    function saveTracks(refs, folder, done) {
        DaemonBridge.call("save.tracks", {
            "tracks": refs,
            "folder": folder
        }, r => {
            if (r.error)
                DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't save the tracks", "toast when saving tracks to a folder fails"));
            done?.(r);
        });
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
                DaemonBridge.notice(Phrases.join(I18n.tr("Saving paused", "state of saving tracks to a folder"), Phrases.waiting(running.waiting)));
            }
            return;
        case "done":
            running = null;
            _toldWaiting = false;
            refresh();
            return;
        case "failed":
            DaemonBridge.notice(Phrases.reason(e.code ?? "saveFailed", e.error));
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
