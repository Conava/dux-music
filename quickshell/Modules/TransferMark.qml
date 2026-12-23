import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Whether a track is kept on this device: kept, queued, waiting, under way or left out. mark: Transfer.trackMark. The
// tooltip says the same.
Item {
    id: root

    property var mark: null
    // the tooltip and accessible name; a left-out track says why
    readonly property string text: {
        switch (mark?.state) {
        case "done":
            return I18n.tr("Cached", "track row mark: the track has a copy in the app");
        case "active":
            return I18n.tr("Caching", "track row mark: the track is being cached");
        case "queued":
            return I18n.tr("Next to cache", "track row mark: the track waits for its turn to be cached");
        case "waiting":
            return Phrases.join(I18n.tr("Waiting", "track row mark: caching is held up"), Phrases.waiting(mark.code));
        case "skipped":
            return Phrases.reason(mark.code, "");
        }
        return "";
    }
    readonly property string iconName: {
        switch (mark?.state) {
        case "done":
            return "offline_pin";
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
