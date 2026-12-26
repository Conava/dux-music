pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// Backups of the app's data: the daemon writes, checks and restores them.
Singleton {
    id: root

    readonly property var log: Log.scoped("BackupService")

    // backup.status: {canUndo, result: {at, error, parts, undo, seen}, auto: {written, error}}
    property var status: ({
            "canUndo": false,
            "auto": {}
        })
    // how the last "Back up" went, "" before one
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
        }, null, () => {
            root.busy = false;
            root.failed = false;
            root.message = I18n.tr("Backed up to %1", "status after writing a backup, %1 is the file").arg(path);
        }, error => {
            root.busy = false;
            root.failed = true;
            root.message = I18n.tr("Couldn't back up to %1", "status after a backup failed, %1 is the file").arg(path);
            root.log.warn("backup.create", error);
        }, _timeout);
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
        DaemonBridge.request(method, params, I18n.tr("Couldn't restore the backup", "toast when a restore fails"), null, error => {
            root.busy = false;
            root.log.warn(method, error);
        }, _timeout);
    }

    function _refresh() {
        busy = false;
        DaemonBridge.request("backup.status", null, null, s => {
            root.status = s;
            root._report(s.result);
        });
    }

    // a restore restarts the window, so its outcome is told by the next one
    function _report(result) {
        if (!result || result.seen)
            return;
        if (result.error) {
            log.warn("restore", result.error);
            DaemonBridge.notice(I18n.tr("Couldn't restore the backup", "toast when a restore fails"));
        } else {
            DaemonBridge.notice(result.undo ? I18n.tr("Restore undone", "toast after undoing a restore") : I18n.tr("Backup restored", "toast after restoring a backup"));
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
