import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// The end of a carousel, where the user is looking: opens the full list.
StyledButton {
    id: root

    // [page, id] or [page, id, Library tab to show first]
    property var target: null
    // the caption under the tiles beside it, so the arrow sits level with their art
    property real captionHeight: 0

    radius: Theme.cornerRadiusL
    color: "transparent"
    Accessible.role: Accessible.Link
    Accessible.name: I18n.tr("See all", "home shelf action")
    onClicked: link.open(target)

    SeeAllTarget {
        id: link
    }

    StateLayer {
        control: root
        stateColor: Theme.onSurface
    }

    Column {
        anchors.centerIn: parent
        anchors.verticalCenterOffset: -root.captionHeight / 2 + PlayerMetrics.tileStackRoom
        spacing: Theme.spacingS

        Rectangle {
            anchors.horizontalCenter: parent.horizontalCenter
            width: Theme.buttonHeightM
            height: width
            radius: Theme.fullRadius(width, height)
            color: Theme.secondaryContainer

            DIcon {
                anchors.centerIn: parent
                name: "arrow_forward"
                rotation: I18n.isRtl ? 180 : 0
                size: Theme.iconSize
                color: Theme.onSecondaryContainer
            }
        }

        StyledText {
            anchors.horizontalCenter: parent.horizontalCenter
            text: I18n.tr("See all", "home shelf action")
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
        }
    }
}
