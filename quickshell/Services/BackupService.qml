pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Backup.js" as Backup

// Backups of the app's data: the daemon writes, checks and restores them.
Singleton {
    id: root

    readonly property var log: Log.scoped("BackupService")

    // backup.status: {canUndo, undoFrom, dropsFrom, result: {at, error, reason, tick, parts, undo, aside, kept, seen}, auto: {written, error, leftOut}}
    property var status: ({
            "canUndo": false,
            "auto": {}
        })
    // how the last backup or restore went, "" before one
    property string message: ""
    property bool failed: false
    property bool busy: false

    // a big history takes a while to copy and check
    readonly property int _timeout: 300000

    function create(path) {
        busy = true;
        message = "";
        DaemonBridge.request("backup.create", {
            "path": path
        }, null, made => {
            root.busy = false;
            root.failed = (made.leftOut ?? []).length > 0;
            const done = I18n.tr("Backed up to %1", "status after writing a backup, %1 is the file").arg(path);
            root.message = root.failed ? Phrases.join(done, root.leftOutText(made.leftOut)) : done;
        }, error => {
            root.busy = false;
            root.failed = true;
            root.message = root.failedText(error, I18n.tr("Couldn't back up to %1", "status after a backup failed, %1 is the file").arg(path));
            root.log.warn("backup.create", error);
        }, _timeout);
    }

    // why a backup was not written; fallback is for a failure to write it
    function failedText(error, fallback) {
        const part = Backup.unreadablePart(error);
        if (part !== "")
            return I18n.tr("Couldn't back up. %1 can't be read.", "why a backup failed, %1 is a part of the backup").arg(partName(part));
        const away = Backup.awayPart(error);
        if (away !== "")
            return I18n.tr("Couldn't back up. %1 can't be reached.", "why a backup failed, %1 is a part of the backup on a drive that is away").arg(partName(away));
        if (/disk is full/.test(error))
            return I18n.tr("Couldn't back up. The disk is full.", "status after a backup failed");
        return fallback;
    }

    function partName(id) {
        switch (id) {
        case "settings":
            return I18n.tr("Settings and layout", "part of a backup");
        case "libraries":
            return I18n.tr("Sources", "part of a backup");
        case "favorites":
            return I18n.tr("Favorites and ratings", "part of a backup");
        case "playlists":
            return I18n.tr("Playlists", "part of a backup");
        case "history":
            return I18n.tr("Listening history", "part of a backup");
        case "rules":
            return I18n.tr("Download rules", "part of a backup");
        case "scrobbles":
            return I18n.tr("Unsent scrobbles", "part of a backup");
        case "hidden":
            return I18n.tr("Blocked songs and artists", "part of a backup");
        case "lyrics":
            return I18n.tr("Chosen lyrics and timing", "part of a backup");
        }
        return id;
    }

    // why a restore was not done, from its reason and the parts to tick
    function refusedText(reason, tick) {
        switch (reason) {
        case "damaged":
            if ((tick ?? []).length === 0)
                return I18n.tr("Data on this device is damaged. Restore a full backup first.", "why undoing a restore was refused");
            return I18n.tr("Data on this device is damaged. Select %1 as well and use Replace.", "why a restore was refused, %1 is a list of parts").arg((tick ?? []).map(partName).join(", "));
        case "unreadable":
            return I18n.tr("Couldn't restore. %1 can't be read.", "why a restore was refused, %1 is a part of the data on this device").arg((tick ?? []).map(partName).join(", "));
        case "keyring":
            return I18n.tr("Couldn't restore. Unlock or start the keyring first.", "why a restore was refused");
        case "logins":
            return I18n.tr("Couldn't restore. Some logins were removed.", "why a restore failed");
        case "space":
            return I18n.tr("Couldn't restore. Not enough disk space.", "why a restore was refused");
        }
        return I18n.tr("Couldn't restore the backup", "toast when a restore fails");
    }

    function leftOutText(leftOut) {
        return I18n.tr("Couldn't read %1", "what a backup had to leave out, %1 is a list of file names").arg(Backup.fileNames(leftOut));
    }

    // then(info) gets {version, created, parts: [{id, count, current, addable}]}
    function inspect(path, then) {
        busy = true;
        message = "";
        DaemonBridge.request("backup.inspect", {
            "path": path
        }, null, info => {
            root.busy = false;
            then(info);
        }, error => {
            root.busy = false;
            root.failed = true;
            root.message = /newer version/.test(error) ? I18n.tr("Made by a newer version. Update the app first.", "why a backup file can't be restored") : I18n.tr("Couldn't read the backup", "status after a backup file failed its checks");
            root.log.warn("backup.inspect", error);
        }, _timeout);
    }

    // modes: {part: "replace" | "add"}; the player restarts, and this window with it
    function restore(path, modes) {
        _restart("backup.restore", {
            "path": path,
            "modes": modes
        });
    }

    function undo() {
        _restart("backup.undo", null);
    }

    function _restart(method, params) {
        busy = true;
        message = "";
        DaemonBridge.request(method, params, null, null, error => {
            root.busy = false;
            root.log.warn(method, error);
            root._tell(true, root.refusedText(/disk is full|free space/.test(error) ? "space" : "", []));
        }, _timeout);
    }

    function _refresh() {
        busy = false;
        DaemonBridge.request("backup.status", null, null, s => {
            root.status = s;
            root._report(s.result);
        });
    }

    // on screen as a toast, and kept on the Backup card
    function _tell(bad, text) {
        failed = bad;
        message = text;
        DaemonBridge.notice(text);
    }

    // a restore restarts the window, so its outcome is told by the next one
    // a result that came before the texts were loaded
    property var _unreported: null

    Connections {
        target: I18n
        enabled: root._unreported !== null

        function onReadyChanged() {
            const result = root._unreported;
            root._unreported = null;
            root._report(result);
        }
    }

    function _report(result) {
        if (!result || result.seen)
            return;
        if (!I18n.ready) {
            _unreported = result;
            return;
        }
        if (result.error) {
            log.warn("restore", result.error);
            _tell(true, refusedText(result.reason, result.tick));
        } else {
            let text = result.undo ? I18n.tr("Restore undone", "toast after undoing a restore") : I18n.tr("Backup restored", "toast after restoring a backup");
            if ((result.aside ?? []).length > 0)
                text = Phrases.join(text, I18n.tr("Damaged files kept as %1", "after a restore replaced files it couldn't read, %1 is a list of files").arg(result.aside.join(", ")));
            if (result.kept)
                text = Phrases.join(text, I18n.tr("Replaced data is in %1", "after undoing a restore, %1 is a backup file").arg(result.kept));
            _tell(false, text);
        }
        DaemonBridge.request("backup.seen", null, null, null);
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("backup", s => root.status = s);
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
