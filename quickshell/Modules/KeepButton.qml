pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Transfer.js" as Transfer

// Add to cache, on a playlist, album or artist page: an icon button like the heart. Its name and state are
// the tooltip and the accessible name; a ring around the icon counts the tracks and the icon shows the finished
// state. Adds the item's offline rule, and asks before removing it. Sits in PlayButtons; anchors inside its Flow
// stop it from laying out, so this centres itself.
Item {
    id: root

    // "playlist" | "album" | "artist"
    property string kind: "playlist"
    property var item: null
    readonly property var rules: CacheService.keepState(kind, item)
    readonly property var ref: Transfer.itemRef(kind, item?.id)
    readonly property var progress: TransferService.keepItem(ref)
    // why the button is locked; the page shows it under the buttons
    readonly property string blocker: rules.blocker
    // "off" | "run" | "waiting" | "done" | "failed"; the rule shows at once, before the daemon's state does
    readonly property string phase: {
        if (blocker !== "")
            return "done";
        if (!rules.kept)
            return "off";
        const p = Transfer.phase(progress);
        return p === "off" ? "run" : p;
    }
    readonly property real fraction: phase === "run" ? Math.max(0, Transfer.fraction(progress)) : phase === "waiting" ? 1 : -1
    readonly property string label: Transfer.limited(progress) && phase !== "off" ? Phrases.join(stateLabel, I18n.tr("Only some songs listed", "button state: the service lists part of an artist's songs")) : stateLabel
    readonly property string stateLabel: {
        const left = Transfer.skipped(progress);
        switch (phase) {
        case "run":
            return (progress?.total ?? 0) > 0 ? I18n.tr("Caching %1 of %2", "button state: tracks of an item are being cached, %1 done of %2").arg(progress.done).arg(progress.total) : I18n.tr("Caching", "button state: the tracks of an item are being listed for caching");
        case "waiting":
            return Phrases.join(I18n.tr("Waiting", "button state: caching tracks is held up"), Phrases.waiting(progress?.code ?? ""));
        case "done":
            if (blocker !== "")
                return Phrases.join(I18n.tr("Cached", "button state: the item's tracks are cached"), blocker);
            return left > 0 ? Phrases.join(I18n.tr("Cached", "button state: the item's tracks are cached"), I18n.tr("%1 of %2", "storage usage: used of limit").arg(progress.done).arg(Phrases.tracks(progress.total))) : I18n.tr("Cached", "button state: the item's tracks are cached");
        case "failed":
            return Phrases.join(I18n.tr("Couldn't cache", "button state: an item can't be cached"), Phrases.reason(progress?.code ?? "", ""));
        }
        return I18n.tr("Add to cache", "button that caches an item's tracks for offline play");
    }

    visible: rules.shown
    implicitWidth: button.width
    implicitHeight: Theme.buttonHeightM
    width: implicitWidth
    height: implicitHeight

    CacheWatch {
        active: root.visible
    }

    TransferWatch {
        items: root.rules.shown && root.ref ? [root.ref] : []
    }

    DActionButton {
        id: button
        anchors.verticalCenter: parent.verticalCenter
        // as tall as the Play buttons beside it
        buttonSize: Theme.buttonHeightM
        iconSize: Theme.iconSize
        backgroundColor: Theme.secondaryContainer
        enabled: root.blocker === ""
        objectName: "keepButton"
        iconName: root.phase === "done" ? "offline_pin" : root.phase === "failed" ? "error" : "download_for_offline"
        iconFilled: root.phase === "done"
        iconColor: root.phase === "done" ? Theme.primary : root.phase === "failed" ? Theme.error : Theme.onSecondaryContainer
        tooltipText: root.label
        Accessible.role: Accessible.CheckBox
        Accessible.name: root.label
        Accessible.checked: root.phase !== "off"
        onClicked: {
            if (root.phase === "off")
                CacheService.setKept(root.kind, root.item, true);
            else
                (removeDialog.get() as ConfirmDialog).ask();
        }

        DRingGauge {
            anchors.centerIn: parent
            width: button.width
            height: button.height
            value: root.fraction
            strokeWidth: Theme.spacingXXS
            ringColor: root.phase === "waiting" ? Theme.surfaceVariantText : Theme.primary
            visible: root.fraction >= 0
        }
    }

    OnDemand {
        id: removeDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Remove from cache", "remove offline rule confirmation title")
            Accessible.description: note.text
            confirmText: I18n.tr("Remove", "button that removes an item")
            onConfirmed: CacheService.setKept(root.kind, root.item, false)

            Row {
                width: parent.width
                spacing: Theme.spacingL

                DIcon {
                    id: noteIcon
                    anchors.verticalCenter: parent.verticalCenter
                    name: "info"
                    size: Theme.iconSize
                    color: Theme.primary
                }

                StyledText {
                    id: note
                    anchors.verticalCenter: parent.verticalCenter
                    width: parent.width - noteIcon.width - parent.spacing
                    text: I18n.tr("Tracks included in another caching rule will remain cached.", "remove offline rule confirmation")
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                    wrapMode: Text.WordWrap
                    horizontalAlignment: Text.AlignLeft
                }
            }
        }
    }
}
