pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// A library page's row of its saved lists: one tonal button per list with its icon, name and count, at most as wide
// as a large tile and lined up from the start; two to a line where four don't fit.
Column {
    id: root

    required property string title
    // [{kind, caption, icon, count, route: {page, itemId}}]; a count below 0 is unknown and not shown
    required property var tiles

    readonly property bool hasContent: tiles.length > 0
    readonly property real minButtonWidth: PlayerMetrics.speedDialMinTileWidth
    readonly property int columns: Math.max(1, Math.min(tiles.length, width >= minButtonWidth * 4 + Theme.spacingS * 3 ? 4 : 2))
    readonly property real maxButtonWidth: PlayerMetrics.tileSizeL
    readonly property real buttonWidth: Math.min(maxButtonWidth, (width - Theme.spacingS * (columns - 1)) / columns)

    width: parent?.width ?? 0
    spacing: Theme.spacingS

    ShelfHeader {
        title: root.title
    }

    Grid {
        anchors.left: parent.left
        columns: root.columns
        spacing: Theme.spacingS

        Repeater {
            model: root.tiles

            DButton {
                id: button
                required property var modelData
                readonly property bool counted: (modelData.count ?? -1) >= 0

                objectName: "libraryRowButton"
                width: root.buttonWidth
                variant: "tonal"
                shape: "square"
                buttonHeight: Theme.buttonHeightM
                minimumWidth: 0
                Accessible.name: Phrases.named(modelData.caption, counted ? Phrases.count(modelData.kind === "favorites" ? "tracks" : modelData.kind, modelData.count) : "")
                // Router.go keeps the history that openEntry would clear
                onClicked: Router.go(modelData.route.page, modelData.route.itemId)

                DIcon {
                    id: icon
                    anchors.left: parent.left
                    anchors.leftMargin: Theme.spacingM
                    anchors.verticalCenter: parent.verticalCenter
                    name: button.modelData.icon
                    size: Theme.iconSize
                    color: button.textColor
                }

                StyledText {
                    anchors.left: icon.right
                    anchors.leftMargin: Theme.spacingS
                    anchors.right: button.counted ? count.left : parent.right
                    anchors.rightMargin: button.counted ? Theme.spacingS : Theme.spacingM
                    anchors.verticalCenter: parent.verticalCenter
                    text: button.modelData.caption
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignLeft
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: button.textColor
                }

                StyledText {
                    id: count
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingM
                    anchors.verticalCenter: parent.verticalCenter
                    visible: button.counted
                    text: button.counted ? String(button.modelData.count) : ""
                    font.pixelSize: Theme.fontSizeSmall
                    color: button.textColor
                }
            }
        }
    }
}
