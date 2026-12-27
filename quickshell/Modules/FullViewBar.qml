pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services

// The full view's bottom bar layout: the cover with the track beside it and an area for the lyrics or the queue, every
// control in a bar at the bottom. Narrow, the track goes under the cover.
FullViewLayout {
    id: root

    readonly property string openPane: openPanes[0] ?? ""
    readonly property bool areaOpen: openPane !== ""
    readonly property real gap: PlayerMetrics.fullStageGap

    // 1 with the area open; the title block moves by it, so only opening and closing the area animate its place
    readonly property real openness: area.value

    FullViewOpenness {
        id: area
        open: root.wide && root.areaOpen
        form: root.wide ? 1 : 0
        animated: root.animated
    }

    // wide, the cover is as tall as the stage while the title column keeps its least width
    readonly property real wideCover: Math.round(Math.max(0, Math.min(stage.height, stage.width - gap - PlayerMetrics.fullInfoMinWidth)))
    readonly property real infoWidth: wide ? stage.width - wideCover - gap : stage.width
    // narrow, the cover fills what the title under it leaves, and the two sit centred together
    readonly property real narrowCover: Math.round(Math.max(0, Math.min(stage.width, stage.height - compactTitle.implicitHeight - Theme.spacingM)))
    readonly property real narrowTop: Math.round(Math.max(0, (stage.height - narrowCover - Theme.spacingM - compactTitle.implicitHeight) / 2))
    // where the title block rests with the area closed: centred beside the cover, or under it
    readonly property real restY: wide ? Math.round(Math.max(0, (stage.height - largeTitle.implicitHeight) / 2)) : narrowTop + narrowCover + Theme.spacingM

    artItem: art
    controlsHeight: controls.height

    // the cover, the track and the area, between the header and the controls
    Item {
        id: stage
        x: root.margin
        width: root.width - root.margin * 2
        height: Math.max(0, controls.y - y - Theme.spacingS)

        PlayerArt {
            id: art
            x: root.wide ? (I18n.isRtl ? parent.width - width : 0) : Math.round((parent.width - width) / 2)
            y: root.wide ? Math.round((parent.height - height) / 2) : root.narrowTop
            width: root.wide ? root.wideCover : root.narrowCover
            height: width
            item: PlayerService.current
            held: root.artHeld
        }

        // the title column beside the cover, or the whole width under it
        Item {
            id: info
            x: root.wide && !I18n.isRtl ? root.wideCover + root.gap : 0
            width: root.infoWidth
            height: parent.height

            // the track at the top while the area is open, else at rest: centred in larger type, or under the cover
            Item {
                id: titleHost
                width: parent.width
                y: Math.round(root.restY * (1 - root.openness))
                height: Math.max(compactTitle.implicitHeight, largeTitle.visible ? largeTitle.implicitHeight : 0)

                FullViewTitle {
                    id: compactTitle
                    width: parent.width
                    titleSize: root.wide ? Theme.fontSizeXXLarge : Theme.fontSizeXLarge
                    artistSize: Theme.fontSizeLarge
                    opacity: !root.wide || root.areaOpen ? 1 : 0
                    visible: opacity > 0
                    home: root.home
                    active: root.shown && PlayerService.playing && opacity === 1
                    titleName: opacity === 1 ? "fullTitle" : ""

                    Behavior on opacity {
                        enabled: root.animated
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                        }
                    }
                }

                FullViewTitle {
                    id: largeTitle
                    width: parent.width
                    titleSize: Theme.fontSizeDisplay
                    artistSize: Theme.fontSizeXLarge
                    opacity: root.wide && !root.areaOpen ? 1 : 0
                    visible: opacity > 0
                    home: root.home
                    active: root.shown && PlayerService.playing && opacity === 1
                    titleName: opacity === 1 ? "fullTitle" : ""

                    Behavior on opacity {
                        enabled: root.animated
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                        }
                    }
                }
            }

            // the lyrics or the queue under the track. Its start reaches out by the panes' own padding, so the
            // queue's rows line up with the title.
            Item {
                anchors.fill: parent
                visible: root.wide

                FullViewPanes {
                    objectName: "fullArea"
                    x: I18n.isRtl ? 0 : -Theme.spacingL
                    y: compactTitle.implicitHeight + Theme.spacingL
                    width: parent.width + Theme.spacingL
                    height: Math.max(0, parent.height - y)
                    animated: root.animated
                    open: root.areaOpen
                    current: root.openPane
                    samples: root.samplePanes
                }
            }
        }
    }

    FullViewControls {
        id: controls
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: implicitHeight
        card: UiConfig.cardControls
        cardOutline: root.cardOutline
        narrow: !root.wide
        shown: root.shown
        viewPanes: root.openPanes
    }
}
