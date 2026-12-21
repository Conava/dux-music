pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Widgets

// The full view's side panel layout: the player in the middle, lyrics and queue in one tabbed panel or in a panel each,
// centred between the player and the window's edge.
FullViewLayout {
    id: root

    readonly property bool buttons: UiConfig.sideButtons
    readonly property var tabs: UiConfig.lyricsOn ? ["lyrics", "queue"] : ["queue"]
    // from its own room: Router's say arrives after the first frame, and a panel would slide in with the view
    readonly property var openPanes: singlePane ? Router.viewPanes.slice(-1) : Router.viewPanes
    readonly property bool tabsOpen: !buttons && openPanes.length > 0
    readonly property bool lyricsOpen: buttons && openPanes.indexOf("lyrics") >= 0
    readonly property bool queueOpen: buttons && openPanes.indexOf("queue") >= 0

    readonly property real gap: Theme.spacingXL
    readonly property real stageHeight: Math.max(0, height - margin)
    // the height left for the cover
    readonly property real artRoom: Math.max(0, stageHeight - details.implicitHeight - Theme.spacingL)
    // the height bounds the column too, so the cover stays as wide as what is under it
    readonly property real playerWidth: wide ? centredIn(width, Math.max(PlayerMetrics.sidePlayerMinWidth, Math.min(PlayerMetrics.sidePlayerMaxWidth, artRoom, width * PlayerMetrics.sidePlayerShare))) : Math.min(PlayerMetrics.sidePlayerMaxWidth, width - margin * 2)
    readonly property real artSize: Math.round(Math.min(playerWidth, artRoom))

    // the room at each side of the centred player, and a panel in the middle of it
    readonly property real sideRoom: (width - playerWidth) / 2
    readonly property real centredPane: centredIn(sideRoom, Math.min(PlayerMetrics.sidePaneMaxWidth, sideRoom - gap * 2))
    readonly property bool roomForTwo: wide && centredPane >= PlayerMetrics.sidePaneMinWidth
    // too narrow for that: one open panel and the player share the width instead
    readonly property bool cramped: wide && centredPane < PlayerMetrics.sidePaneLoneMinWidth
    readonly property real lonePane: cramped ? Math.min(PlayerMetrics.sidePaneMaxWidth, width - playerWidth - gap * 3) : centredPane
    readonly property real loneEdge: cramped ? Math.round((width - playerWidth - lonePane) / 3) : (sideRoom - centredPane) / 2
    // 1 with both panels open, when they take the width that leaves the player centred
    readonly property real paired: singlePane ? 0 : Math.min(startOpenness, endOpenness)
    readonly property real paneWidth: Math.round(lonePane + (centredPane - lonePane) * paired)
    // from the panel to the window's edge
    readonly property real paneEdge: Math.round(loneEdge + ((sideRoom - centredPane) / 2 - loneEdge) * paired)

    // 1 with a panel open at that side of the player
    readonly property real startOpenness: startSide.value
    readonly property real endOpenness: endSide.value

    // a width near `size` that leaves the same whole margin on both sides of `room`
    function centredIn(room: real, size: real): real {
        return room - Math.round((room - size) / 2) * 2;
    }

    // an x counted from the reading start
    function startX(offset, itemWidth) {
        return Math.round(I18n.isRtl ? width - offset - itemWidth : offset);
    }

    // where a panel sits: its own place when open, past the view's edge when closed
    function paneX(atStart, openness) {
        const offset = paneEdge - (1 - openness) * (paneWidth + paneEdge);
        return startX(atStart ? offset : width - offset - paneWidth, paneWidth);
    }

    artItem: art
    singlePane: !buttons || !roomForTwo
    controlsHeight: height - details.y - controls.y

    FullViewOpenness {
        id: startSide
        open: root.lyricsOpen
        wide: root.wide
        animated: root.animated
    }

    FullViewOpenness {
        id: endSide
        open: root.tabsOpen || root.queueOpen
        wide: root.wide
        animated: root.animated
    }

    Item {
        id: player
        objectName: "fullPlayer"
        x: root.startX(root.sideRoom + (root.cramped ? root.sideRoom - root.loneEdge : 0) * (root.startOpenness - root.endOpenness), width)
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
                reserveAlbum: true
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
                        types: root.buttons || !root.wide ? ["addToPlaylist", "lyrics", "queue"] : ["addToPlaylist"]
                    }
                }
            }
        }
    }

    // a panel behind a button
    component ButtonPane: FullViewPanes {
        required property bool atStart

        x: root.paneX(atStart, atStart ? root.startOpenness : root.endOpenness)
        width: root.paneWidth
        height: root.stageHeight
        animated: root.animated
        surfaceColor: ArtColors.cardColor
    }

    Item {
        anchors.fill: parent
        visible: root.wide

        ButtonPane {
            objectName: "fullLyrics"
            atStart: true
            open: root.lyricsOpen
            current: "lyrics"
        }

        ButtonPane {
            objectName: "fullQueue"
            atStart: false
            open: root.queueOpen
            current: "queue"
        }

        // the one panel with its selector above it
        Item {
            objectName: "fullPanel"
            x: root.paneX(false, root.endOpenness)
            width: root.paneWidth
            height: root.stageHeight
            visible: !root.buttons && root.endOpenness > 0
            opacity: root.endOpenness

            DPillTabs {
                id: selector
                objectName: "fullTabs"
                width: parent.width
                visible: root.tabs.length > 1
                enabled: root.tabsOpen
                trackColor: ArtColors.cardColor
                selectedColor: ArtColors.accentContainer
                selectedContentColor: ArtColors.onAccentContainer
                contentColor: ArtColors.textVariant
                model: root.tabs.map(type => ({
                            "text": UiConfig.elementLabel(type),
                            "icon": UiConfig.elementIcon(type)
                        }))
                currentIndex: Math.max(0, root.tabs.indexOf(panes.current))
                onActivated: index => Router.setViewPanes([root.tabs[index]])
            }

            FullViewPanes {
                id: panes
                objectName: "fullArea"
                anchors.fill: parent
                anchors.topMargin: selector.visible ? selector.height + Theme.spacingM : 0
                animated: root.animated
                surfaceColor: ArtColors.cardColor
                open: root.tabsOpen
                // the closed one stays selected while the panel leaves
                current: Router.lastViewPane
            }
        }
    }
}
