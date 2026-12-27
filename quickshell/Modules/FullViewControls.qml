pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets

// The bottom bar layout's controls, every one in one bar: the seek row, then volume, device and add to playlist at the
// start, the transport in the centre, the lyrics and queue toggles at the end. Card is a raised rounded container inset
// from the window's edges, Integrated a flush bar. Narrow, the transport takes its own row above the two groups.
Item {
    id: root

    property bool card: true
    // the card's edge where the settings' preview shows it too small to tell by its colour, 0 for none
    property real cardOutline: 0
    property bool narrow: false
    // the seekbar redraws every frame while playing, so it rests while nothing of this shows
    property bool shown: true

    // the panes that show, for the lyrics and queue toggles
    property var viewPanes: Router.shownViewPanes

    readonly property var artScheme: ArtColors.nowPlaying
    // the card's distance from the window's sides and bottom, then the padding inside the container; the integrated bar
    // pads from the edge only, to line up with the stage above
    readonly property real outerTarget: card ? (narrow ? Theme.spacingS : Theme.spacingXL) : 0
    readonly property real innerTarget: card ? Theme.spacingL : (narrow ? Theme.spacingL : Theme.spacingXL)
    // only the drawn margins animate; the height follows the targets so the stage relayouts once, not every frame
    property real outerInset: outerTarget
    property real innerPadding: innerTarget
    readonly property var transportItems: ["shuffle", "previous", "playPause", "next", "repeat"]
    readonly property var endItems: ["lyrics", "queue"]
    readonly property bool animated: Theme.animationsEnabled && visible

    // A zone keeps its own anchors unmirrored (the transport reads left to right in either direction), so the groups
    // are placed at the reading start and end here.
    function startX(total, width) {
        return I18n.isRtl ? total - width : 0;
    }

    function endX(total, width) {
        return I18n.isRtl ? 0 : total - width;
    }

    objectName: "fullControls"
    implicitHeight: body.implicitHeight + (innerTarget + outerTarget) * 2
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    Behavior on outerInset {
        enabled: root.animated
        NumberAnimation {
            duration: Theme.expressiveDurations.expressiveDefaultSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
        }
    }

    Behavior on innerPadding {
        enabled: root.animated
        NumberAnimation {
            duration: Theme.expressiveDurations.expressiveDefaultSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
        }
    }

    Item {
        id: container
        anchors.fill: parent
        anchors.margins: root.outerInset
        opacity: root.card ? 1 : 0
        visible: opacity > 0

        Behavior on opacity {
            enabled: root.animated
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }

        DC.ElevationShadow {
            anchors.fill: surface
            level: Theme.elevationLevel2
            fallbackOffset: Theme.spacingXS
            targetRadius: surface.radius
            targetColor: surface.color
            shadowEnabled: Theme.elevationEnabled
        }

        Rectangle {
            id: surface
            anchors.fill: parent
            radius: Theme.cornerRadiusXL
            color: ArtColors.cardColor
            border.width: root.cardOutline
            border.color: Theme.outline
        }
    }

    ColumnLayout {
        id: body
        anchors.fill: parent
        anchors.margins: root.outerInset + root.innerPadding
        spacing: Theme.spacingS

        // media progress runs left to right in either direction, like the seekbar itself, so the times keep their sides
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spacingM
            LayoutMirroring.enabled: false

            NowPlayingZone {
                context: "view"
                types: ["elapsed"]
            }

            Item {
                Layout.fillWidth: true
                Layout.alignment: Qt.AlignVCenter
                implicitHeight: seekbar.height

                MediaSeekbar {
                    id: seekbar
                    width: parent.width
                    visible: root.shown
                    styled: true
                }
            }

            NowPlayingZone {
                context: "view"
                types: ["duration"]
            }
        }

        // one of the two button layouts, so the volume popover and the menus exist once
        Loader {
            Layout.fillWidth: true
            sourceComponent: root.narrow ? narrowButtons : wideButtons
        }
    }

    // the groups at the ends, the transport centred whatever their widths
    Component {
        id: wideButtons

        Item {
            implicitHeight: Math.max(transport.implicitHeight, startGroup.implicitHeight, endGroup.implicitHeight)

            NowPlayingZone {
                id: startGroup
                x: root.startX(parent.width, width)
                anchors.verticalCenter: parent.verticalCenter
                context: "view"
                types: ["volume", "device", "addToPlaylist"]
            }

            NowPlayingZone {
                id: transport
                anchors.centerIn: parent
                context: "view"
                size: "m"
                types: root.transportItems
            }

            NowPlayingZone {
                id: endGroup
                x: root.endX(parent.width, width)
                anchors.verticalCenter: parent.verticalCenter
                context: "view"
                viewPanes: root.viewPanes
                types: root.endItems
            }
        }
    }

    // the transport on its own row, then the groups; the start group gives up what doesn't fit to its menu
    Component {
        id: narrowButtons

        ColumnLayout {
            spacing: Theme.spacingS

            NowPlayingZone {
                Layout.alignment: Qt.AlignHCenter
                context: "view"
                size: "m"
                types: root.transportItems
            }

            // not a RowLayout: the start group's width follows the room it is given, which a layout would rearrange again
            Item {
                Layout.fillWidth: true
                implicitHeight: Math.max(narrowStart.implicitHeight, narrowEnd.implicitHeight)

                NowPlayingZone {
                    id: narrowStart
                    x: root.startX(parent.width, width)
                    anchors.verticalCenter: parent.verticalCenter
                    width: fitWidth
                    context: "view"
                    room: Math.max(0, parent.width - narrowEnd.implicitWidth - Theme.spacingS)
                    keepMoves: false
                    types: ["volume", "device", "addToPlaylist"]
                    placements: ({
                            "volume": "keep",
                            "addToPlaylist": "keep"
                        })
                }

                NowPlayingZone {
                    id: narrowEnd
                    x: root.endX(parent.width, width)
                    anchors.verticalCenter: parent.verticalCenter
                    context: "view"
                    viewPanes: root.viewPanes
                    types: root.endItems
                }
            }
        }
    }
}
