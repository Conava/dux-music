pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets

// The full view as Settings pictures it: the picked layout over its background, with its panels open and filled with
// sample lyrics and a sample queue. Every option comes from UiConfig, the panes from here, so Router's stay as they are.
Rectangle {
    id: root

    readonly property var panes: UiConfig.lyricsOn && UiConfig.sideLayout ? ["lyrics", "queue"] : ["queue"]
    readonly property var samples: ({
            "lyrics": sampleLyrics,
            "queue": sampleQueue
        })

    color: Theme.hostSurface
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    Loader {
        anchors.fill: parent
        active: UiConfig.ambientMode
        sourceComponent: FullViewBackground {}
    }

    Loader {
        anchors.fill: parent
        anchors.topMargin: Theme.spacingXL
        sourceComponent: UiConfig.sideLayout ? sideLayout : barLayout
    }

    Component {
        id: sideLayout
        FullViewSide {
            shown: visible
            viewPanes: root.panes
            samplePanes: root.samples
        }
    }

    Component {
        id: barLayout
        FullViewBar {
            shown: visible
            viewPanes: root.panes
            samplePanes: root.samples
            // the picture is shown at about a quarter of its size
            cardOutline: Theme.outlineWidth * 4
        }
    }

    component Heading: StyledText {
        width: parent?.width ?? 0
        font.pixelSize: Theme.fontSizeXXLarge
        font.weight: Theme.fontWeightMedium
        color: ArtColors.text
        horizontalAlignment: Text.AlignLeft
    }

    Component {
        id: sampleLyrics

        Column {
            padding: Theme.spacingL
            spacing: Theme.spacingL

            Heading {
                text: I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab")
            }

            Repeater {
                model: [I18n.tr("Morning light across the floor", "sample lyrics line in the full view preview"), I18n.tr("Coffee by an open window", "sample lyrics line in the full view preview"), I18n.tr("Somewhere a radio is playing", "sample lyrics line in the full view preview"), I18n.tr("The day can wait a while", "sample lyrics line in the full view preview")]

                StyledText {
                    required property string modelData
                    required property int index
                    width: parent.width - Theme.spacingL * 2
                    text: modelData
                    font.pixelSize: Theme.fontSizeXXLarge
                    color: index === 1 ? ArtColors.highlight : ArtColors.textVariant
                    horizontalAlignment: Text.AlignLeft
                }
            }
        }
    }

    Component {
        id: sampleQueue

        Column {
            padding: Theme.spacingL
            spacing: Theme.spacingM

            Heading {
                text: I18n.tr("Queue", "the play queue: panel, toggle")
            }

            Repeater {
                model: [I18n.tr("Northern lights", "sample song title in the full view preview"), I18n.tr("Paper boats", "sample song title in the full view preview"), I18n.tr("Late train", "sample song title in the full view preview"), I18n.tr("Blue hour", "sample song title in the full view preview")]

                Row {
                    id: row
                    required property string modelData
                    width: parent.width - Theme.spacingL * 2
                    spacing: Theme.spacingM

                    Rectangle {
                        width: Theme.listItemHeight
                        height: width
                        radius: Theme.cornerRadiusS
                        color: ArtColors.chipColor
                    }

                    Column {
                        width: row.width - Theme.listItemHeight - row.spacing
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: Theme.spacingXXS

                        StyledText {
                            width: parent.width
                            text: row.modelData
                            font.pixelSize: Theme.fontSizeLarge
                            color: ArtColors.text
                            elide: Text.ElideRight
                            horizontalAlignment: Text.AlignLeft
                        }

                        StyledText {
                            width: parent.width
                            text: I18n.tr("Sample artist", "artist name in the full view preview")
                            font.pixelSize: Theme.fontSizeMedium
                            color: ArtColors.textVariant
                            elide: Text.ElideRight
                            horizontalAlignment: Text.AlignLeft
                        }
                    }
                }
            }
        }
    }
}
