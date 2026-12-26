pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// The daemon's import job for another service's export or a CSV list: what it is doing, the songs to check and what
// finishing it makes.
Singleton {
    id: root

    // the daemon's job: state is "" without one, else "choose", "matching", "paused" or "check"; in "check" it holds up
    // to `limit` songs of each section (check, missing, sure)
    property var job: ({
            "state": ""
        })
    readonly property string state: job.state ?? ""
    readonly property bool active: state !== ""
    readonly property int pageSize: 200
    property int limit: pageSize
    // row -> true while a search for it runs
    property var searching: ({})

    // Opens a file: a song list becomes the job (asked() once it is there), any other file is imported the present
    // way with imported(playlistId).
    function refusal(code) {
        switch (code) {
        case "importRunning":
            return I18n.tr("An import is still running", "toast when a second backup import is started");
        case "importDamaged":
            return I18n.tr("The file is damaged", "toast when a song list can't be imported");
        case "importTooLarge":
            return I18n.tr("The file is too large to import", "toast when a song list can't be imported");
        case "importNoColumns":
            return I18n.tr("No title and artist columns in the file", "toast when a song list can't be imported");
        case "importEmpty":
            return I18n.tr("No songs in the file", "toast when a song list can't be imported");
        }
        return I18n.tr("Couldn't import the file", "toast when reading a playlist file or backup fails");
    }

    function open(path, asked, imported) {
        DaemonBridge.request("imports.open", {
            "path": path
        }, result => root.refusal(result.code), result => {
            if (!result.handled) {
                PlaylistService.importPlaylist(path, imported);
                return;
            }
            root.limit = root.pageSize;
            root.job = result;
            // one list leaves nothing to choose
            const single = result.lists.length === 1;
            if (single)
                root.start([0]);
            asked(single);
        }, null, 120000);
    }

    function _request(method, params, then, failed, timeoutMs) {
        DaemonBridge.request(method, Object.assign({
            "job": job.job
        }, params), I18n.tr("Couldn't change the import", "toast when choosing, searching or finishing in an import fails"), then, failed, timeoutMs);
    }

    function start(lists) {
        _request("imports.start", {
            "lists": lists
        });
    }

    function skipOnline() {
        _request("imports.skipOnline", {});
    }

    function retryOnline() {
        _request("imports.retryOnline", {});
    }

    function pick(row, candidate) {
        _request("imports.pick", {
            "row": row,
            "candidate": candidate
        });
    }

    // done() once the matches are there
    function search(row, query, done) {
        if (searching[row])
            return;
        const set = on => root.searching = Object.assign({}, root.searching, {
                [row]: on
            });
        set(true);
        _request("imports.search", {
            "row": row,
            "query": query
        }, () => {
            set(false);
            done?.();
        }, () => set(false), 60000);
    }

    function showMore() {
        limit += pageSize;
        _refresh();
    }

    // done(playlists) with [{id, name, songs}]
    function finish(done) {
        DaemonBridge.request("imports.finish", {
            "job": job.job
        }, result => result.code === "importLibraryOff" ? I18n.tr("The matched library is turned off", "toast and reason when an import can't be finished") : I18n.tr("Couldn't change the import", "toast when choosing, searching or finishing in an import fails"), result => done(result.playlists), null, 120000);
    }

    function cancel() {
        if (active)
            _request("imports.cancel", {});
    }

    // for the page, whose count follows libraries turned on and off
    function refresh() {
        _refresh();
    }

    function _refresh() {
        DaemonBridge.request("imports.status", {
            "limit": limit
        }, null, status => root.job = status);
    }

    // events carry everything but the songs
    function _onEvent(e) {
        if (e.state === "check")
            _refresh();
        else
            job = e;
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("imports", e => root._onEvent(e));
        if (DaemonBridge.subscribed)
            _refresh();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refresh();
        }
    }
}
