import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// What became of one track for one action: kept on this device or saved to a folder, queued, waiting, under way or
// left out. mark: {kind: "keep" | "save", state, code, folder} from Transfer.marks. The tooltip says the same.
Item {
    id: root

    property var mark: null
    // the tooltip and accessible name; a left-out track says why
    readonly property string text: {
        const kept = mark?.kind === "keep";
        switch (mark?.state) {
        case "done":
            if (kept)
                return I18n.tr("Kept on this device", "track row mark: the track has a copy in the app");
            const saved = I18n.tr("Saved to %1", "track row mark: the track is a file in a folder, %1 is the folder").arg(mark.folder);
            return mark.code !== "" ? Phrases.join(saved, Phrases.reason(mark.code, "")) : saved;
        case "active":
            return kept ? I18n.tr("Keeping", "track row mark: the track is being kept on this device") : I18n.tr("Saving", "track row mark: the track is being saved to a folder");
        case "queued":
            return kept ? I18n.tr("Next to keep", "track row mark: the track waits for its turn to be kept") : I18n.tr("Next to save", "track row mark: the track waits for its turn to be saved");
        case "waiting":
            return Phrases.join(I18n.tr("Waiting", "track row mark: keeping or saving is held up"), Phrases.waiting(mark.code));
        case "skipped":
            return Phrases.reason(mark.code, "");
        }
        return "";
    }
    readonly property string iconName: {
        switch (mark?.state) {
        case "done":
            return mark.kind === "keep" ? "offline_pin" : "folder";
        case "queued":
        case "waiting":
            return "schedule";
        case "skipped":
            return "block";
        }
        return "";
    }

    implicitWidth: Theme.iconSizeSmall
    implicitHeight: Theme.iconSizeSmall
    Accessible.role: Accessible.StaticText
    Accessible.name: text

    DIcon {
        anchors.centerIn: parent
        visible: root.iconName !== ""
        name: root.iconName
        size: Theme.iconSizeSmall
        filled: root.mark?.state === "done"
        color: root.mark?.state === "done" ? Theme.primary : Theme.surfaceVariantText
    }

    DRingGauge {
        anchors.fill: parent
        visible: root.mark?.state === "active"
        value: 0.5
        animated: false
        strokeWidth: Theme.spacingXXS
    }

    MouseArea {
        id: area
        anchors.fill: parent
        hoverEnabled: true
        acceptedButtons: Qt.NoButton
    }

    DTooltipHost {
        text: root.text
        target: root
        hoverArea: area
    }
}
