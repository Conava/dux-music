pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The navigation styles as tiles with a window in miniature each. Automatic shows a wide window with the rail beside a
// narrow one with the bar; Bar shows the chosen position.
PictureCards {
    id: root

    width: parent?.width ?? 0
    columns: Math.max(1, Math.min(choices.length, Math.floor((width + spacing) / (SettingsMetrics.navCardMinWidth + spacing))))
    spacing: Theme.spacingS
    cardWidth: (width - spacing * (columns - 1)) / columns
    current: UiConfig.navStyle
    choices: UiConfig.navStyles.map(style => ({
                "value": style,
                "label": UiConfig.navStyleLabel(style),
                "description": describe(style),
                "picture": pictureOf(style)
            }))
    onPicked: value => SettingsData.navStyle = value

    function describe(style: string): string {
        switch (style) {
        case "rail":
            return I18n.tr("Always a side rail", "navigation style description");
        case "bar":
            return I18n.tr("Always a slim bar", "navigation style description");
        }
        return I18n.tr("Rail when wide, bar when narrow", "navigation style description");
    }

    function pictureOf(style: string): Component {
        switch (style) {
        case "rail":
            return railPicture;
        case "bar":
            return barPicture;
        }
        return autoPicture;
    }

    // a window in miniature: its navigation at `place` ("rail", "top" or "bottom") and the page
    component Window: Rectangle {
        id: win

        property string place: "rail"
        property real markWidth: Theme.spacingM
        readonly property bool rail: place === "rail"
        readonly property real inset: Theme.spacingXS

        color: Theme.hostSurface
        radius: Theme.cornerRadiusS

        Rectangle {
            id: nav
            anchors.left: parent.left
            anchors.leftMargin: win.inset
            y: win.place === "bottom" ? win.height - height - win.inset : win.inset
            width: win.rail ? Math.round(win.width * SettingsMetrics.navPictureRailShare) : win.width - win.inset * 2
            height: win.rail ? win.height - win.inset * 2 : SettingsMetrics.navPictureBarHeight
            radius: Theme.cornerRadiusXS
            color: SettingsMetrics.rowColor

            Grid {
                anchors.horizontalCenter: parent.horizontalCenter
                anchors.top: win.rail ? parent.top : undefined
                anchors.verticalCenter: win.rail ? undefined : parent.verticalCenter
                anchors.topMargin: win.inset
                columns: win.rail ? 1 : 3
                spacing: Theme.spacingXS

                Repeater {
                    model: 3

                    Rectangle {
                        required property int index
                        width: win.rail ? nav.width - win.inset * 2 : win.markWidth
                        height: Theme.spacingXS
                        radius: Theme.fullRadius(width, height)
                        color: index === 0 ? Theme.primary : Theme.outlineVariant
                    }
                }
            }
        }

        Rectangle {
            anchors.left: win.rail ? nav.right : parent.left
            anchors.leftMargin: win.inset
            anchors.right: parent.right
            anchors.rightMargin: win.inset
            y: win.place === "top" ? nav.y + nav.height + win.inset : win.inset
            height: win.rail ? win.height - win.inset * 2 : win.height - nav.height - win.inset * 3
            radius: Theme.cornerRadiusXS
            color: SettingsMetrics.rowColor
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
                width: Math.round(parent.width * SettingsMetrics.navPictureNarrowShare)
                height: parent.height
                place: "bottom"
                markWidth: Theme.spacingXS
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
