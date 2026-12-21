pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// DCommon's file browser backend (DC.Host.files) over the daemon's files.* group. Browsing only: the daemon
// offers no mkdir, rename or trash, so the picker hides them. Inside Flatpak the desktop portal's dialogs
// pick instead, and folders shared through the document portal are shown by their host path.
Singleton {
    id: root

    readonly property bool connected: DaemonBridge.connected && DaemonBridge.subscribed
    readonly property var capabilities: ({})
    property var userDirs: []
    // watchId -> topic
    property var _topics: ({})

    readonly property string flatpakId: Quickshell.env("FLATPAK_ID") ?? ""
    readonly property bool sandboxed: flatpakId !== ""
    // The portal dialog stays open until the user answers, up to the daemon's own limit.
    readonly property int pickTimeout: 30 * 60 * 1000
    readonly property int maxLabelRequest: 256
    readonly property string _documentRoot: (Quickshell.env("XDG_RUNTIME_DIR") ?? "") + "/doc/"
    // path -> host path; replaced, never changed in place, so bindings that call label() update
    property var _labels: ({})
    property var _asked: ({})
    property var _queued: []

    signal watchEvent(var data)

    onConnectedChanged: {
        _topics = {};
        if (connected)
            _send("files.userDirs", null, result => root.userDirs = result.dirs ?? []);
    }

    function watch(path, options, callback) {
        _send("files.watch", Object.assign({
            "path": path
        }, _options(options)), result => {
            if (result.topic) {
                root._topics[result.watchId] = result.topic;
                DaemonBridge.subscribeTopic(result.topic, data => root.watchEvent(data));
            }
            callback?.(result);
        });
    }

    function unwatch(watchId) {
        const topic = _topics[watchId];
        if (!topic)
            return;
        delete _topics[watchId];
        DaemonBridge.unsubscribeTopic(topic);
        _send("files.unwatch", {
            "watchId": watchId
        }, null);
    }

    function page(watchId, options, callback) {
        _send("files.list", Object.assign({
            "watchId": watchId
        }, _options(options)), callback);
    }

    function list(path, options, callback) {
        _send("files.list", Object.assign({
            "path": path
        }, _options(options)), callback);
    }

    // The XDG music folder, else ~/Music, handed to callback as a path, "" when neither is a directory or it is
    // the home folder. Read fresh: the folder can appear while the app runs.
    function musicFolder(callback) {
        _send("files.userDirs", null, result => {
            const dirs = result.dirs ?? [];
            const home = dirs.find(dir => dir.key === "home")?.path ?? "";
            const music = dirs.find(dir => dir.key === "music")?.path ?? "";
            if (music !== "" || home === "") {
                callback(music);
                return;
            }
            // a missing ~/Music is an expected answer, not a failure to log
            DaemonBridge.call("files.stat", {
                "path": home + "/Music"
            }, reply => callback(reply.entry?.isDir ? reply.entry.path : ""), 0, true);
        });
    }

    function stat(path, callback) {
        _send("files.stat", {
            "path": path
        }, callback);
    }

    function count(paths, includeHidden, callback) {
        _send("files.count", {
            "paths": paths,
            "includeHidden": includeHidden === true
        }, callback);
    }

    function thumbnails(paths, size, watchId, callback) {
        const params = {
            "paths": paths,
            "size": size || "normal"
        };
        if (watchId)
            params.watchId = watchId;
        _send("files.thumbnail", params, callback);
    }

    // callback(path) runs only for a picked path; a cancelled dialog does nothing.
    function pickFolder(title, callback) {
        _pick("files.pickFolder", {
            "title": title
        }, callback);
    }

    // filters: glob patterns such as "*.json"; empty shows all files.
    function pickFile(title, filters, callback) {
        const params = {
            "title": title
        };
        if ((filters ?? []).length > 0)
            params.filters = filters;
        _pick("files.pickFile", params, callback);
    }

    function saveFile(title, name, callback) {
        const params = {
            "title": title
        };
        if (name)
            params.name = name;
        _pick("files.saveFile", params, callback);
    }

    // The path as the user knows it: a document portal path becomes its host path once the daemon has looked
    // it up. Only for display; stored values and comparisons keep the path itself.
    function label(path: string): string {
        if (!sandboxed || !path.startsWith(_documentRoot))
            return path;
        const known = _labels[path];
        if (known !== undefined)
            return known;
        if (!_asked[path]) {
            _asked[path] = true;
            _queued.push(path);
            Qt.callLater(_requestLabels);
        }
        return path;
    }

    // False while label(path) still waits for the daemon's answer.
    function labelKnown(path: string): bool {
        label(path);
        return !sandboxed || !path.startsWith(_documentRoot) || _labels[path] !== undefined;
    }

    function _requestLabels() {
        if (_queued.length === 0)
            return;
        const paths = _queued.splice(0, maxLabelRequest);
        DaemonBridge.call("files.hostPaths", {
            "paths": paths
        }, result => {
            if (result.labels)
                root._addLabels(result.labels);
            // Asked again by the next label() call that needs one.
            for (const path of paths) {
                if (typeof result.labels?.[path] !== "string")
                    delete root._asked[path];
            }
        });
        if (_queued.length > 0)
            Qt.callLater(_requestLabels);
    }

    function _addLabels(labels) {
        const next = Object.assign({}, _labels);
        for (const path in labels) {
            if (typeof labels[path] === "string")
                next[path] = labels[path];
        }
        _labels = next;
    }

    function _pick(method, params, callback) {
        DaemonBridge.call(method, params, result => {
            if (result.error) {
                DaemonBridge.notice(I18n.tr("Couldn't open the file chooser", "toast when the system file dialog fails to open"));
                return;
            }
            if (!result.path)
                return;
            if (result.label) {
                const labels = {};
                labels[result.path] = result.label;
                root._addLabels(labels);
            }
            callback(result.path);
        }, pickTimeout, true);
    }

    function _options(options) {
        const o = options ?? {};
        const params = {};
        if (o.includeHidden !== undefined)
            params.includeHidden = o.includeHidden;
        if (o.filters !== undefined)
            params.filters = o.filters;
        if (o.sortKey)
            params.sort = o.sortKey;
        if (o.sortDesc !== undefined)
            params.desc = o.sortDesc;
        if (o.dirsFirst !== undefined)
            params.dirsFirst = o.dirsFirst;
        if (o.limit)
            params.limit = o.limit;
        if (o.cursor)
            params.cursor = o.cursor;
        return params;
    }

    function _send(method, params, callback) {
        DaemonBridge.call(method, params, result => callback?.(result));
    }
}
