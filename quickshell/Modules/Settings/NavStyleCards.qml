pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The navigation styles as cards with a small window each; Automatic shows a wide and a narrow one, Bar the chosen
// position.
PictureCards {
    id: root

    width: parent?.width ?? 0
    columns: width >= SettingsMetrics.navCardMinWidth * choices.length + spacing * (choices.length - 1) ? choices.length : 2
    spacing: Theme.spacingM
    cardWidth: (width - spacing * (columns - 1)) / columns
    cardRadius: Theme.cornerRadiusL
    cardColor: SettingsMetrics.rowColor
    labelSize: Theme.fontSizeMedium
    pictureHeight: SettingsMetrics.navPictureHeight
    current: UiConfig.navStyle
    choices: UiConfig.navStyles.map(style => ({
                "value": style,
                "label": UiConfig.navStyleLabel(style),
                "picture": pictureOf(style)
            }))
    onPicked: value => SettingsData.navStyle = value

    function pictureOf(style: string): Component {
        switch (style) {
        case "rail":
            return railPicture;
        case "bar":
            return barPicture;
        }
        return autoPicture;
    }

    // a window in miniature: its navigation at `place` ("rail", "top" or "bottom"), the first entry lit, and the page
    component Window: Rectangle {
        id: win

        property string place: "rail"
        property real barEntryWidth: Theme.spacingM
        readonly property bool rail: place === "rail"
        readonly property int entries: 3

        color: Theme.surface
        radius: Theme.cornerRadiusS

        Item {
            id: area
            anchors.fill: parent
            anchors.margins: Theme.spacingXS + Theme.spacingXXS

            Rectangle {
                id: pageArea
                x: win.rail && !I18n.isRtl ? nav.width + Theme.spacingXS : 0
                y: win.place === "top" ? nav.height + Theme.spacingXS : 0
                width: area.width - (win.rail ? nav.width + Theme.spacingXS : 0)
                height: area.height - (win.rail ? 0 : nav.height + Theme.spacingXS)
                radius: Theme.cornerRadiusXS
                color: Theme.surfaceContainerHighest
            }

            Grid {
                id: nav
                x: win.rail ? (I18n.isRtl ? area.width - width : 0) : (area.width - width) / 2
                y: win.place === "bottom" ? area.height - height : 0
                columns: win.rail ? 1 : win.entries
                spacing: Theme.spacingXS

                Repeater {
                    model: win.entries

                    Rectangle {
                        required property int index
                        width: win.rail ? Theme.spacingS : win.barEntryWidth
                        height: Theme.spacingXS
                        radius: Theme.fullRadius(width, height)
                        color: index === 0 ? Theme.primary : Theme.outline
                    }
                }
            }
        }
    }

    Component {
        id: autoPicture

        Item {
            Window {
                anchors.left: parent.left
                anchors.right: narrow.left
                anchors.rightMargin: Theme.spacingXS
                height: parent.height
            }

            Window {
                id: narrow
                anchors.right: parent.right
                width: parent.width / 3
                height: parent.height
                place: "bottom"
                barEntryWidth: Theme.spacingXS
            }
        }
    }

    Component {
        id: railPicture
        Window {}
    }

    Component {
        id: barPicture
        Window {
            place: UiConfig.navBarPosition
        }
    }
}
