pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// A grid or carousel tile for an album, artist, playlist, genre or track. The overlay is fixed (play, ⋮, heart);
// the ⋮ and right-click menus are the type's.
StyledButton {
    id: root

    property string kind: "album"
    required property var item
    property var lines: []
    // the shelf or page it is shown on, which a play or the page opened from it is recorded under
    property string shelfId: ""
    // the page's tile size, "s", "m" or "l": the buttons and caption follow it
    property string tileSize: "m"
    // names the item's library on the art, for lists that mix libraries
    property bool showLibrary: false
    // keeps room for the line that says why the app suggests the item
    property bool explained: false
    readonly property string reason: explained ? Phrases.suggestionReason(item?.suggestion) : ""
    readonly property bool large: tileSize === "l"
    readonly property string info: UiConfig.infoText(item, lines)
    readonly property bool menuOpened: menu.opened || trackMenu.opened
    // the queue came from this album or playlist and a track is loaded
    readonly property bool playing: (kind === "album" || kind === "playlist") && PlayerService.current !== null && PlayerService.playContext.type === kind && PlayerService.playContext.id === item?.id
    readonly property bool hasPlay: kind !== "artist" && kind !== "genre"
    readonly property bool blocked: kind === "track" && BlockService.songBlocked(item)
    readonly property bool active: hovered || visualFocus || (playLoader.item as DIconButton)?.visualFocus === true || (moreLoader.item as DIconButton)?.visualFocus === true || menuOpened
    // the hover buttons exist from the first hover or focus on
    property bool built: false

    // false at creation and while a carousel holds the tile in its pool, so a value set then lands at once
    property bool placed: false
    readonly property bool animates: Theme.animationsEnabled && placed
    readonly property bool showsPlayButton: active && hasPlay
    // overlays grow in from this scale
    readonly property real overlayScale: 0.8
    readonly property bool showsBadge: playing && !active
    readonly property real artSize: width - PlayerMetrics.tileInset * 2
    // the cover sits below the room for a stack; the surface starts one inset above the stack's own top
    readonly property real stackGap: PlayerMetrics.tileStackRoom - art.stackHeight

    // an overlay fades and grows in on the quick effects row and leaves on the exit row
    component OverlayFade: NumberAnimation {
        property bool show: true
        duration: show ? Theme.expressiveDurations.expressiveFastEffects : Theme.expressiveDurations.expressiveEffects
        easing.type: Easing.BezierSpline
        easing.bezierCurve: show ? Theme.expressiveCurves.expressiveFastEffects : Theme.expressiveCurves.emphasizedAccel
    }

    function openMenu(anchor, x, y) {
        if (kind === "track")
            trackMenu.open(anchor, x, y);
        else
            menu.open(anchor, x, y);
    }

    signal activated

    implicitWidth: PlayerMetrics.gridCellWidth
    implicitHeight: width + (large ? PlayerMetrics.gridCaptionHeightL : PlayerMetrics.gridCaptionHeight) + (explained ? PlayerMetrics.tileReasonHeight : 0)
    radius: Theme.cornerRadiusL
    topInset: stackGap
    color: playing ? Theme.primaryContainer : "transparent"
    Accessible.description: blocked ? I18n.tr("Blocked", "state of a blocked song") : ""
    Accessible.name: playing ? Phrases.named(label, I18n.tr("Playing", "tile state: the queue plays from this album or playlist")) : label
    readonly property string label: Phrases.named(Phrases.named(item?.title ?? item?.name ?? "", Phrases.coverKind(art.coverKind)), Phrases.joinAll([info, reason]))

    onActiveChanged: if (active)
        built = true
    Component.onCompleted: placed = true
    ListView.onPooled: placed = false
    ListView.onReused: Qt.callLater(() => placed = true)

    Behavior on color {
        enabled: root.animates
        ColorAnimation {
            duration: Theme.expressiveDurations.expressiveEffects
        }
    }

    // tracks without an album tag sit under the placeholder "Unknown Album", which isn't a page to open
    onClicked: {
        if (kind !== "track")
            Router.openItem(kind, item, shelfId);
        else
            activated();
    }

    // the pointer resting here fetches the page behind it ahead
    Timer {
        interval: PlayerMetrics.prefetchDwell
        running: root.hovered && root.kind !== "track" && root.kind !== "genre"
        onTriggered: OnlineCatalogService.prefetchPage(root.kind, root.item)
    }

    StateLayer {
        anchors.margins: feedback.inset
        anchors.topMargin: root.stackGap + feedback.inset
        control: root
        stateColor: root.playing ? Theme.onPrimaryContainer : Theme.onSurface
        // stays highlighted while its menu is open
        hovered: root.hovered || root.menuOpened
    }

    DPressFeedback {
        id: feedback
        control: root
    }

    TapHandler {
        acceptedButtons: Qt.RightButton
        onTapped: eventPoint => root.openMenu(root, eventPoint.position.x, eventPoint.position.y)
    }

    Keys.onPressed: event => {
        if (event.key !== Qt.Key_Menu)
            return;
        built = true;
        openMenu(moreLoader.item ?? root);
        event.accepted = true;
    }

    MediaMenu {
        id: menu
        kind: root.kind
        item: root.kind === "track" ? null : root.item
        shelfId: root.shelfId
    }

    TrackMenu {
        id: trackMenu
        shelfId: root.shelfId
        tracks: root.kind === "track" && root.item ? [root.item] : []
    }

    // the overlays sit on the art's resting box, so they stay put while a press draws the art in
    Item {
        x: PlayerMetrics.tileInset
        y: PlayerMetrics.tileInset + PlayerMetrics.tileStackRoom
        width: root.artSize
        height: width

        MediaArt {
            id: art
            anchors.fill: parent
            anchors.margins: feedback.inset
            stack: "top"
            kind: root.kind
            item: root.item
            radius: Theme.cornerRadiusL
            opacity: root.blocked ? Theme.disabledOpacity : 1
        }

        AIBadge {
            anchors.left: parent.left
            anchors.top: parent.top
            anchors.margins: PlayerMetrics.tileInset
            kind: root.kind === "artist" ? "artist" : "track"
            libraryId: root.item?.library ?? ""
            itemId: root.kind === "track" || root.kind === "artist" ? root.item?.id ?? "" : ""
            artistId: root.item?.artistId ?? ""
            albumId: root.item?.albumId ?? ""
        }

        Loader {
            anchors.left: root.kind === "artist" ? undefined : parent.left
            anchors.horizontalCenter: root.kind === "artist" ? parent.horizontalCenter : undefined
            anchors.bottom: parent.bottom
            anchors.margins: PlayerMetrics.tileInset
            active: root.showLibrary && CatalogService.manyLibraries && (root.item?.library ?? "") !== ""

            sourceComponent: LibraryBadge {
                plate: true
                libraryId: root.item?.library ?? ""
                maximumWidth: root.artSize - PlayerMetrics.tileInset * 2
            }
        }

        // the buttons are built on first need; until then a stand-in per button keeps its Tab stop
        Repeater {
            model: root.built ? 0 : root.kind !== "artist" && root.kind !== "genre" ? 2 : 1

            Item {
                required property int index
                activeFocusOnTab: true
                onActiveFocusChanged: {
                    if (!activeFocus)
                        return;
                    root.built = true;
                    // the play stand-in is first; a tile without one leads straight to ⋮
                    ((index === 0 && root.hasPlay ? playLoader : moreLoader).item as Item)?.forceActiveFocus(Qt.TabFocusReason);
                }
            }
        }

        Loader {
            id: playLoader
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: PlayerMetrics.tileInset
            active: root.built && root.hasPlay
            opacity: root.showsPlayButton ? 1 : 0
            scale: root.showsPlayButton ? 1 : root.overlayScale
            Behavior on opacity {
                enabled: root.animates
                OverlayFade {
                    show: root.showsPlayButton
                }
            }
            Behavior on scale {
                enabled: root.animates
                OverlayFade {
                    show: root.showsPlayButton
                }
            }

            sourceComponent: DIconButton {
                buttonSize: root.tileSize === "s" ? Theme.buttonHeightS : PlayerMetrics.tilePlayButtonSize
                width: buttonSize
                variant: "filled"
                iconName: "play_arrow"
                iconFilled: true
                Accessible.name: I18n.tr("Play %1", "play button, %1 is the album or playlist").arg(root.item?.title ?? root.item?.name ?? "")
                onClicked: {
                    // a track's play is counted by its shelf
                    if (root.kind !== "track")
                        SuggestionService.act("played", root.shelfId, root.kind, root.item);
                    if (root.item.live && (root.kind === "album" || root.kind === "playlist"))
                        PlayerService.playLive(root.kind, root.item, false, undefined, undefined, undefined, root.shelfId);
                    else if (root.kind === "album")
                        PlayerService.playAlbum(root.item.id, false, undefined, null, root.shelfId);
                    else if (root.kind === "playlist")
                        PlayerService.playPlaylist(root.item.id, false, undefined, undefined, undefined, root.shelfId);
                    else
                        root.activated();
                }
            }
        }

        Loader {
            id: moreLoader
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: PlayerMetrics.tileInset
            active: root.built
            opacity: root.active ? 1 : 0
            scale: root.active ? 1 : root.overlayScale
            Behavior on opacity {
                enabled: root.animates
                OverlayFade {
                    show: root.active
                }
            }
            Behavior on scale {
                enabled: root.animates
                OverlayFade {
                    show: root.active
                }
            }

            sourceComponent: DIconButton {
                buttonSize: root.tileSize === "s" ? Theme.buttonHeightXS : Theme.buttonHeightS
                iconSize: root.tileSize === "s" ? Theme.iconSizeSmall : Theme.iconSize
                variant: "tonal"
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: root.openMenu(this)
            }
        }

        Rectangle {
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: PlayerMetrics.tileInset
            width: Theme.buttonHeightXS
            height: width
            radius: width / 2
            color: Theme.primary
            visible: root.showsBadge || opacity > 0
            opacity: root.showsBadge ? 1 : 0
            scale: root.showsBadge ? 1 : root.overlayScale
            Behavior on opacity {
                enabled: root.animates
                OverlayFade {
                    show: root.showsBadge
                }
            }
            Behavior on scale {
                enabled: root.animates
                OverlayFade {
                    show: root.showsBadge
                }
            }

            Loader {
                anchors.centerIn: parent
                active: root.playing || parent.opacity > 0

                sourceComponent: DPlayingBars {
                    size: Theme.iconSizeSmall
                    color: Theme.onPrimary
                    playing: PlayerService.playing && !PlayerService.loading
                }
            }
        }

        Loader {
            anchors.left: parent.left
            anchors.top: parent.top
            // on a round picture, inside the circle
            anchors.margins: root.kind === "artist" ? Math.round(root.artSize * PlayerMetrics.circleCornerShare) : PlayerMetrics.tileInset
            active: root.item?.favorite === true

            // a plate, as under the source's badge: a cover alone can have any color
            sourceComponent: Rectangle {
                implicitWidth: Theme.iconSizeSmall + Theme.spacingXS * 2
                implicitHeight: implicitWidth
                radius: width / 2
                color: Theme.surfaceContainerHighest

                DIcon {
                    anchors.centerIn: parent
                    name: "favorite"
                    filled: true
                    size: Theme.iconSizeSmall
                    color: Theme.primary
                }
            }
        }
    }

    Column {
        x: PlayerMetrics.tileInset
        y: PlayerMetrics.tileInset * 2 + PlayerMetrics.tileStackRoom + root.artSize
        width: root.artSize
        spacing: Theme.spacingXXS

        StyledText {
            width: parent.width - blockMark.room
            text: root.item?.title ?? root.item?.name ?? ""
            font.pixelSize: root.large ? Theme.fontSizeLarge : Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: root.playing ? Theme.onPrimaryContainer : Theme.surfaceText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: root.kind === "artist" ? Text.AlignHCenter : Text.AlignLeft

            BlockMark {
                id: blockMark
                anchors.left: parent.right
                anchors.verticalCenter: parent.verticalCenter
                shown: root.blocked
                color: Theme.surfaceVariantText
            }
        }

        StyledText {
            width: parent.width
            visible: root.info !== ""
            text: root.info
            font.pixelSize: root.large ? Theme.fontSizeMedium : Theme.fontSizeSmall
            color: root.playing ? Theme.onPrimaryContainer : Theme.surfaceVariantText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: root.kind === "artist" ? Text.AlignHCenter : Text.AlignLeft
        }

        StyledText {
            width: parent.width
            visible: root.reason !== ""
            text: root.reason
            font.pixelSize: Theme.fontSizeSmall
            color: root.playing ? Theme.onPrimaryContainer : Theme.primary
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: root.kind === "artist" ? Text.AlignHCenter : Text.AlignLeft
        }
    }

    Loader {
        anchors.fill: parent
        active: root.kind === "playlist" && PlaylistService.folders.length > 0 && root.item?.live !== true

        sourceComponent: PlaylistDrag {
            playlist: root.item
        }
    }

    // tracks dragged onto a playlist are added to it
    TrackDropArea {
        enabled: root.kind === "playlist"
        onDropped: PlayerService.reportSkipped(PlayerService.addToPlaylist(root.item.id, Router.dragTracks))
    }
}
