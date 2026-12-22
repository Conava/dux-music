pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Widgets

// The full view's side panel layout: the player with the lyrics before it and the queue after it, each in a panel its
// toggle opens. The player and the open panels are centred together, one panel at a time without room for two.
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

    // what two panels, or one alone, can take beside the player
    readonly property real pairRoom: Math.floor((width - margin * 2 - playerWidth) / 2 - gap)
    readonly property real loneRoom: width - margin * 2 - playerWidth - gap
    readonly property bool roomForTwo: wide && pairRoom >= PlayerMetrics.sidePaneMinWidth
    readonly property int form: !wide ? 0 : roomForTwo ? 2 : 1
    // with room for two, one is as wide as each of them, so opening the second resizes nothing
    readonly property real paneWidth: centredIn(width - playerWidth - gap, Math.min(PlayerMetrics.sidePaneMaxWidth, roomForTwo ? pairRoom : loneRoom))

    // 1 with the panel open at that side of the player; the open ones push the player half their way aside
    readonly property real startOpenness: startSide.value
    readonly property real endOpenness: endSide.value
    readonly property real playerOffset: (width - playerWidth + (startOpenness - endOpenness) * (paneWidth + gap)) / 2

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
        open: root.wide && root.lyricsOpen
        form: root.form
        animated: root.animated
    }

    FullViewOpenness {
        id: endSide
        open: root.wide && root.queueOpen
        form: root.form
        animated: root.animated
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
                        types: ["volume", "sleep"]
                    }

                    NowPlayingZone {
                        id: lists
                        x: I18n.isRtl ? 0 : parent.width - width
                        context: "view"
                        viewPanes: root.openPanes
                        types: ["addToPlaylist", "lyrics", "queue"]
                    }
                }
            }
        }
    }

    // a panel keeps its place beside the player and fades with its openness, which its base would animate on its own
    component SidePane: FullViewPanes {
        required property real openness

        width: root.paneWidth
        height: root.stageHeight
        opacity: openness
        surfaceColor: ArtColors.cardColor
    }

    Item {
        anchors.fill: parent
        visible: root.wide

        SidePane {
            objectName: "fullLyrics"
            x: root.startX(root.playerOffset - root.gap - width, width)
            openness: root.startOpenness
            open: root.lyricsOpen
            current: "lyrics"
        }

        SidePane {
            objectName: "fullQueue"
            x: root.startX(root.playerOffset + root.playerWidth + root.gap, width)
            openness: root.endOpenness
            open: root.queueOpen
            current: "queue"
        }
    }
}
