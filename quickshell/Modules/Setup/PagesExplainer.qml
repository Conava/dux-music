pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets

// A picture with one word under it: "page" shows a rail entry with its own screen, "shelf" a row of picks on Home.
Flow {
    id: root

    property string kind: "page"

    objectName: "explainer-" + kind

    spacing: Theme.spacingM
    Accessible.ignored: true

    component Picture: Column {
        id: picture

        property string word: ""
        default property alias art: frame.data

        width: PlayerMetrics.explainerWidth
        height: PlayerMetrics.explainerHeight
        spacing: Theme.spacingS
        Accessible.ignored: true

        Rectangle {
            id: frame
            width: picture.width
            height: picture.height - wordText.implicitHeight - picture.spacing
            color: Theme.surface
            border.width: Theme.outlineWidth
            border.color: Theme.outlineVariant
            radius: Theme.cornerRadiusS
            clip: true
            Accessible.ignored: true
        }

        StyledText {
            id: wordText
            width: picture.width
            text: picture.word
            horizontalAlignment: Text.AlignHCenter
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
        }
    }

    component Cells: Row {
        id: cells

        property color fill: Theme.outlineVariant
        property bool fitHeight: false
        spacing: Theme.spacingXS

        Repeater {
            model: 4

            Rectangle {
                required property int index
                width: (cells.width - 3 * cells.spacing) / 4
                height: cells.fitHeight ? cells.height : width
                radius: Theme.cornerRadiusXS
                color: cells.fill
            }
        }
    }

    Picture {
        visible: root.kind === "page"
        word: I18n.tr("Page", "navigation entry kind")

        Row {
            anchors.fill: parent
            anchors.margins: Theme.spacingS
            spacing: Theme.spacingS
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            Column {
                id: rail
                width: Theme.spacingXL
                spacing: Theme.spacingXS
                topPadding: Theme.spacingXS

                Repeater {
                    model: 5

                    Rectangle {
                        required property int index
                        anchors.horizontalCenter: parent.horizontalCenter
                        width: index === 2 ? rail.width : Theme.spacingL
                        height: Theme.spacingS
                        radius: height / 2
                        color: index === 2 ? Theme.primary : Theme.outlineVariant
                    }
                }
            }

            Rectangle {
                width: parent.width - rail.width - parent.spacing
                height: parent.height
                radius: Theme.cornerRadiusXS
                color: Theme.surfaceContainer

                Column {
                    anchors.fill: parent
                    anchors.margins: Theme.spacingS
                    spacing: Theme.spacingS

                    Cells {
                        width: parent.width
                    }

                    Cells {
                        width: parent.width
                    }
                }
            }
        }
    }

    Picture {
        visible: root.kind === "shelf"
        word: I18n.tr("Shelf", "setup: the word under the picture of a row of picks on Home")

        Rectangle {
            anchors.fill: parent
            anchors.margins: Theme.spacingS
            radius: Theme.cornerRadiusXS
            color: Theme.surfaceContainer

            Column {
                id: shelves
                anchors.fill: parent
                anchors.margins: Theme.spacingS
                spacing: Theme.spacingS

                Rectangle {
                    width: parent.width / 3
                    height: Theme.spacingS
                    radius: height / 2
                    color: Theme.outlineVariant
                }

                Repeater {
                    model: 3

                    Rectangle {
                        id: shelf
                        required property int index
                        readonly property bool picked: index === 1
                        width: shelves.width
                        height: (shelves.height - Theme.spacingS - 3 * shelves.spacing) / 3
                        radius: Theme.cornerRadiusXS
                        color: picked ? Theme.primaryContainer : "transparent"
                        border.width: picked ? Theme.outlineWidth : 0
                        border.color: Theme.primary

                        Cells {
                            x: Theme.spacingXS
                            y: Theme.spacingXS
                            width: parent.width - 2 * Theme.spacingXS
                            height: parent.height - 2 * Theme.spacingXS
                            fitHeight: true
                            fill: shelf.picked ? Theme.primary : Theme.outlineVariant
                        }
                    }
                }
            }
        }
    }
}
