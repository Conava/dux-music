pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services

// The full view's side panel layout: the player with the lyrics or the queue in a panel after it, or with both, the lyrics
// before it and the queue after it. The player and the open panels are centred together, one at a time without room for two.
FullViewLayout {
    id: root

    readonly property bool lyricsOpen: openPanes.indexOf("lyrics") >= 0
    readonly property bool queueOpen: openPanes.indexOf("queue") >= 0

    readonly property real gap: PlayerMetrics.sidePaneGap
    readonly property real stageHeight: Math.max(0, height - margin)
    // the height left for the cover
    readonly property real artRoom: Math.max(0, stageHeight - details.implicitHeight - Theme.spacingL)
    // the height bounds the column too, so the cover stays as wide as what is under it
    readonly property real playerWidth: wide ? centredIn(width, Math.max(PlayerMetrics.sidePlayerMinWidth, Math.min(PlayerMetrics.sidePlayerMaxWidth, artRoom, width * PlayerMetrics.sidePlayerShare))) : Math.min(PlayerMetrics.sidePlayerMaxWidth, width - margin * 2)
    readonly property real artSize: Math.round(Math.min(playerWidth, artRoom))

    // what each of two panels, or one alone, can take beside the player
    readonly property real pairRoom: Math.floor((width - margin * 2 - playerWidth) / 2 - gap)
    readonly property real loneRoom: width - margin * 2 - playerWidth - gap
    readonly property bool roomForTwo: wide && pairRoom >= PlayerMetrics.sidePaneMinWidth
    readonly property int form: !wide ? 0 : roomForTwo ? 2 : 1
    readonly property real pairWidth: centredIn(width - playerWidth - gap, Math.min(PlayerMetrics.sidePaneMaxWidth, pairRoom))
    // one alone isn't narrower than a wide player, so it never looks like the lesser of the two
    readonly property real loneWidth: centredIn(width - playerWidth - gap, Math.min(Math.max(PlayerMetrics.sidePaneMaxWidth, playerWidth), loneRoom))

    // 1 with a panel at that side of the player: one at the end whatever is open, one at the start only with both
    readonly property real startOpenness: startSide.value
    readonly property real endOpenness: endSide.value
    // the panels move and resize all the way, what is in them takes its new width and side once, unseen, halfway
    readonly property bool paired: startOpenness >= 0.5
    // 0 around halfway, wide enough that a slow frame can't step over it with the content in sight
    readonly property real clarity: Math.max(0, 1 - (1 - Math.abs(startOpenness * 2 - 1)) / (1 - PlayerMetrics.sidePaneSwapShare))
    readonly property real endWidth: Math.round(loneWidth + (pairWidth - loneWidth) * startOpenness)
    readonly property real startShift: startOpenness * (pairWidth + gap)
    readonly property real playerOffset: (width - playerWidth + startShift - endOpenness * (endWidth + gap)) / 2
    readonly property real startPaneX: startX(playerOffset - gap - pairWidth, pairWidth)
    readonly property real endPaneX: startX(playerOffset + playerWidth + gap, endWidth)

    // the one open alone, or the last that was
    property bool queueAlone: false
    onOpenPanesChanged: {
        if (openPanes.length === 1)
            queueAlone = openPanes[0] === "queue";
    }

    // the largest width up to `size` that leaves the same whole margin on both sides of `room`
    function centredIn(room: real, size: real): real {
        return room - Math.ceil((room - size) / 2) * 2;
    }

    // an x counted from the reading start
    function startX(offset, itemWidth) {
        return Math.round(I18n.isRtl ? width - offset - itemWidth : offset);
    }

    artItem: art
    singlePane: !roomForTwo
    controlsHeight: height - details.y - controls.y

    FullViewOpenness {
        id: startSide
        open: root.wide && root.lyricsOpen && root.queueOpen
        form: root.form
        animated: root.animated
    }

    FullViewOpenness {
        id: endSide
        open: root.wide && root.openPanes.length > 0
        form: root.form
        animated: root.animated
    }

    // 1 with the queue as the one alone; unseen it changes at once
    FullViewOpenness {
        id: queueShare
        open: root.queueAlone
        form: root.form
        animated: root.animated && !root.paired && root.endOpenness > 0
        duration: Theme.expressiveDurations.expressiveEffects
        curve: Theme.expressiveCurves.expressiveEffects
    }

    Item {
        id: player
        objectName: "fullPlayer"
        x: root.startX(root.playerOffset, width)
        width: root.playerWidth
        height: root.stageHeight

        PlayerArt {
            id: art
            x: Math.round((parent.width - width) / 2)
            y: Math.round((root.artRoom - height) / 2)
            width: root.artSize
            height: width
            item: PlayerService.current
            held: root.artHeld
        }

        Column {
            id: details
            y: art.y + art.height + Theme.spacingL
            width: parent.width
            spacing: Theme.spacingM

            FullViewTitle {
                width: parent.width
                home: root.home
                active: root.shown && PlayerService.playing
                titleName: "fullTitle"
            }

            Column {
                id: controls
                objectName: "fullControls"
                width: parent.width
                spacing: Theme.spacingM

                // media progress and the transport run left to right in either direction
                Item {
                    width: parent.width
                    height: seekbar.height + Math.max(elapsed.implicitHeight, duration.implicitHeight)
                    LayoutMirroring.enabled: false

                    MediaSeekbar {
                        id: seekbar
                        width: parent.width
                        // it redraws every frame while playing, unseen under the bottom sheet
                        visible: root.shown
                        styled: true
                    }

                    NowPlayingZone {
                        id: elapsed
                        anchors.left: parent.left
                        anchors.top: seekbar.bottom
                        context: "view"
                        types: ["elapsed"]
                    }

                    NowPlayingZone {
                        id: duration
                        anchors.right: parent.right
                        anchors.top: seekbar.bottom
                        context: "view"
                        types: ["duration"]
                    }
                }

                Item {
                    width: parent.width
                    height: transport.implicitHeight
                    LayoutMirroring.enabled: false

                    NowPlayingZone {
                        anchors.left: parent.left
                        anchors.verticalCenter: parent.verticalCenter
                        context: "view"
                        types: ["shuffle"]
                    }

                    NowPlayingZone {
                        id: transport
                        anchors.centerIn: parent
                        context: "view"
                        size: "m"
                        types: ["previous", "playPause", "next"]
                    }

                    NowPlayingZone {
                        anchors.right: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        context: "view"
                        types: ["repeat"]
                    }
                }

                // a zone keeps its anchors unmirrored, so the groups are placed at the reading start and end here
                Item {
                    width: parent.width
                    height: Math.max(sound.implicitHeight, lists.implicitHeight)

                    NowPlayingZone {
                        id: sound
                        x: I18n.isRtl ? parent.width - width : 0
                        context: "view"
                        types: ["volume", "sleep", "addToPlaylist"]
                    }

                    NowPlayingZone {
                        id: lists
                        x: I18n.isRtl ? 0 : parent.width - width
                        context: "view"
                        viewPanes: root.openPanes
                        types: ["lyrics", "queue"]
                    }
                }
            }
        }
    }

    component PaneCard: Rectangle {
        height: root.stageHeight
        visible: opacity > 0
        radius: Theme.cornerRadiusXL
        color: ArtColors.cardColor
    }

    // the lyrics or the queue in the panel they belong to. They fade out to halfway of a change between one and two
    // panels and in again from there
    component SidePane: Item {
        id: pane

        required property string type
        // how much of the one alone this is
        required property real share
        property bool open: false

        readonly property bool atStart: root.paired && type === "lyrics"
        readonly property real shownOpacity: root.endOpenness * root.clarity * (root.paired ? 1 : share)

        x: atStart ? root.startPaneX : root.endPaneX
        width: atStart ? root.pairWidth : root.endWidth
        height: root.stageHeight
        visible: open || shownOpacity > 0
        clip: content.width > width

        FullViewPanes {
            id: content
            x: I18n.isRtl ? parent.width - width : 0
            width: root.paired ? root.pairWidth : root.loneWidth
            height: parent.height
            open: pane.open
            onCard: true
            samples: root.samplePanes
            // until it is the one that shows, it would take the clicks of the other under it
            enabled: pane.open && (root.paired || pane.share > 0)
            opacity: pane.shownOpacity
            current: pane.type
            moving: root.startOpenness > 0 && root.startOpenness < 1
        }
    }

    Item {
        anchors.fill: parent
        visible: root.wide

        PaneCard {
            x: root.startPaneX
            width: root.pairWidth
            opacity: root.startOpenness
        }

        PaneCard {
            x: root.endPaneX
            width: root.endWidth
            opacity: root.endOpenness
        }

        SidePane {
            objectName: "fullLyrics"
            type: "lyrics"
            share: 1 - queueShare.value
            open: root.lyricsOpen
        }

        SidePane {
            objectName: "fullQueue"
            type: "queue"
            share: queueShare.value
            open: root.queueOpen
        }
    }
}
