pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format
import "../Common/FloatingFit.js" as Fit
import "../Common/Overflow.js" as Overflow
import "../Common/PlayerFill.js" as Fill

// The floating player's content: the player is its own progress bar. Its filled part (FloatingFill) runs from the
// circle around the cover to the full width. The elements come from the player's layout; the lines above and below
// the seekbar, spacers and Move to side have no place here. It only shows the progress: a click outside its buttons
// opens the full view, where the seekbar is. Nothing in here moves on its own; a track change slides the texts.
Item {
    id: root

    // the arrangement to show; Settings passes a draft for its live preview
    property var zones: UiConfig.surface("bar").zones
    readonly property var track: PlayerService.current
    readonly property bool shown: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property bool rtl: I18n.isRtl
    readonly property real inset: (height - PlayerMetrics.floatingCoverSize) / 2

    // read from every zone the player's elements sit in, by what they are (Layouts.floatingParts)
    readonly property var parts: UiConfig.floatingParts(zones)
    readonly property bool hasCover: parts.cover !== null
    // the pill's cover, where the full view's morph picks it up
    readonly property Item art: coverArt
    readonly property var titleInstance: parts.title
    readonly property bool filling: parts.seekbar
    readonly property real ratio: Fill.ratioOf(PlayerService.position, PlayerService.duration)
    readonly property bool hasLength: PlayerService.duration > 0
    // The buttons the surface places, the transport last. While casting the device button stays, so it shows that
    // the music plays elsewhere.
    readonly property var buttonInstances: {
        const list = parts.buttons.filter(i => i.type !== "sidePanel" || sideViews.length > 0);
        if (PlayerService.casting && !list.some(i => i.type === "device"))
            list.unshift({
                "id": "cast-device",
                "type": "device",
                "hidden": false,
                "placement": "auto",
                "options": {}
            });
        return list;
    }
    // the lyrics and queue the side panel button opens: what the surface holds, the lyrics only while they are on
    readonly property var sideViews: parts.sideViews.filter(v => v !== "lyrics" || UiConfig.lyricsOn)
    readonly property var transportTypes: ["shuffle", "previous", "playPause", "next", "repeat"]
    // what stays in the row at this width and what goes to the ⋮ menu (FloatingFit.js)
    readonly property var fitted: Fit.fit({
        "width": width,
        "cover": hasCover,
        "title": titleInstance !== null,
        "heart": titleInstance?.options?.favorite === true,
        "casting": PlayerService.casting,
        "items": buttonInstances.map(i => ({
                    "id": i.id,
                    "type": i.type
                })),
        "dropOrder": Overflow.floatingDropOrder,
        "m": {
            "titleMin": PlayerMetrics.floatingTitleMinWidth,
            "pad": inset,
            "gap": Theme.spacingM,
            "cover": PlayerMetrics.floatingCoverSize,
            "title": PlayerMetrics.floatingTitleWidth,
            "titleNarrow": PlayerMetrics.floatingTitleWidthNarrow,
            "heart": Theme.buttonHeightS,
            "freePart": PlayerMetrics.floatingFreePart,
            "button": Theme.buttonHeightS,
            "play": PlayerMetrics.floatingPlayWidth,
            "step": Theme.spacingXS,
            "groupGap": PlayerMetrics.floatingGroupGap,
            "narrowAt": PlayerMetrics.floatingNarrowWidth,
            "nextAt": PlayerMetrics.floatingNextWidth,
            "previousAt": PlayerMetrics.floatingPreviousWidth,
            "shuffleAt": PlayerMetrics.floatingShuffleWidth,
            "sideAt": PlayerMetrics.floatingSideWidth
        }
    })
    readonly property bool hasHeart: fitted.heart
    readonly property bool narrow: fitted.narrow
    // the buttons the width has no room for go to the menu, with the "keep" of the surface no longer holding
    readonly property var placedButtons: buttonInstances.map(i => Object.assign({}, i, {
            "placement": fitted.menu.indexOf(i.id) >= 0 ? "overflow" : "auto"
        }))
    // what the ⋮ menu holds; the ⋮ stands behind the title. The row has the extras, then the transport that stays,
    // then the side panel button alone at the end.
    readonly property var menuButtons: placedButtons.filter(i => i.placement === "overflow")
    readonly property var extraButtons: placedButtons.filter(i => i.placement !== "overflow" && transportTypes.indexOf(i.type) < 0 && i.type !== "sidePanel")
    readonly property var sideButtons: placedButtons.filter(i => i.placement !== "overflow" && i.type === "sidePanel")
    readonly property var transportButtons: placedButtons.filter(i => transportTypes.indexOf(i.type) >= 0 && i.placement !== "overflow")
    readonly property real corner: Theme.fullRadius(width, height)
    readonly property string progressText: hasLength ? I18n.tr("%1 of %2", "playback position: elapsed time of the track's length").arg(Format.duration(PlayerService.position)).arg(Format.duration(PlayerService.duration)) : Format.duration(PlayerService.position)
    // what the platform's accessibility reads from a progress bar
    readonly property real value: PlayerService.position
    readonly property real from: 0
    readonly property real to: Math.max(PlayerService.duration, 0)

    implicitHeight: PlayerMetrics.floatingHeight
    Accessible.role: Accessible.ProgressBar
    Accessible.name: I18n.tr("Position", "seekbar accessible name")
    Accessible.description: progressText

    PositionHold {
        active: root.shown
    }

    FloatingFill {
        visible: root.filling && root.track !== null
        ratio: root.ratio
        rtl: root.rtl
    }

    // the buttons on top take the button's hover and the gaps between them give it back, so the tint follows this
    HoverHandler {
        id: pillHover
    }

    // the one place that opens the full view: the whole pill beneath its buttons, in its shape
    StyledButton {
        id: open
        objectName: "floatingOpen"
        anchors.fill: parent
        enabled: root.track !== null
        radius: root.corner
        containmentMask: QtObject {
            id: openMask
            function contains(point: point): bool {
                const r = Math.min(root.corner, open.height / 2);
                const x = Math.min(point.x, open.width - point.x);
                return x >= r || Math.hypot(x - r, point.y - open.height / 2) <= r;
            }
        }
        Accessible.name: I18n.tr("Open now playing", "now playing bar button")
        onClicked: Router.openNowPlaying("")

        StateLayer {
            control: open
            containmentMask: openMask
            hovered: open.enabled && pillHover.hovered
            stateColor: ArtColors.text
            tooltipText: root.track !== null && info.implicitWidth > info.width + 1 ? root.track.title : null
            tooltipSide: "top"
        }
    }

    FocusRing {
        visible: open.visualFocus
        radius: root.corner + Theme.focusRingOffset
    }

    RowLayout {
        anchors.left: parent.left
        anchors.right: buttonsHost.left
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.leftMargin: root.inset
        anchors.rightMargin: Theme.spacingM
        spacing: Theme.spacingM

        AlbumArt {
            id: coverArt
            visible: root.hasCover
            Layout.preferredWidth: PlayerMetrics.floatingCoverSize
            Layout.preferredHeight: PlayerMetrics.floatingCoverSize
            Layout.alignment: Qt.AlignVCenter
            radius: Theme.fullRadius(width, height)
            item: root.track
            handoff: true
        }

        Item {
            id: info
            Layout.fillWidth: true
            Layout.preferredWidth: (root.narrow ? PlayerMetrics.floatingTitleWidthNarrow : PlayerMetrics.floatingTitleWidth + (root.hasHeart ? Theme.buttonHeightS : 0)) + (menu.populated ? Theme.spacingXS + menu.width : 0)
            // text gives way to the buttons and never runs under them
            Layout.minimumWidth: 0
            Layout.maximumWidth: PlayerMetrics.floatingTitleMaxWidth + (menu.populated ? Theme.spacingXS + menu.width : 0)
            Layout.alignment: Qt.AlignVCenter
            // the heart and the ⋮ follow the text's end
            readonly property real tailSpace: tail.width > 0 ? tail.width + Theme.spacingS : 0
            implicitWidth: Math.max(title.implicitWidth, artist.implicitWidth) + tailSpace
            implicitHeight: lines.implicitHeight

            Column {
                id: lines
                anchors.left: parent.left
                width: Math.max(0, Math.min(parent.width - info.tailSpace, Math.max(title.implicitWidth, artist.implicitWidth)))
                anchors.verticalCenter: parent.verticalCenter
                spacing: Theme.spacingXXS

                StyledText {
                    id: title
                    width: parent.width
                    visible: root.titleInstance !== null
                    text: root.track?.title ?? ""
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: ArtColors.text
                    wrapMode: Text.NoWrap
                    elide: Text.ElideRight
                    opacity: titleSlide.fade
                    transform: Translate {
                        x: titleSlide.shift
                    }

                    TextSlide {
                        id: titleSlide
                        owner: title
                        text: title.text
                        font: title.font
                        color: title.color
                        horizontalAlignment: title.horizontalAlignment
                    }
                }

                StyledText {
                    id: artist
                    width: parent.width
                    visible: text !== ""
                    text: [root.parts.artists ? (root.track?.artists ?? []).map(a => a.name).join(", ") : "", root.parts.album ? root.track?.album ?? "" : ""].filter(t => t !== "").join(", ")
                    font.pixelSize: Theme.fontSizeSmall
                    color: ArtColors.text
                    wrapMode: Text.NoWrap
                    elide: Text.ElideRight
                    opacity: artistSlide.fade
                    transform: Translate {
                        x: artistSlide.shift
                    }

                    TextSlide {
                        id: artistSlide
                        owner: artist
                        text: artist.text
                        font: artist.font
                        color: artist.color
                        horizontalAlignment: artist.horizontalAlignment
                    }
                }
            }

            Row {
                id: tail
                anchors.left: lines.right
                anchors.leftMargin: Theme.spacingS
                anchors.verticalCenter: parent.verticalCenter
                spacing: Theme.spacingXS

                FavoriteButton {
                    id: heart
                    visible: root.hasHeart
                    kind: "track"
                    item: root.track
                    buttonSize: Theme.buttonHeightS
                    activeColor: ArtColors.text
                    inactiveColor: ArtColors.text
                }

                // a disabled button must not let the click through to the open target beneath it
                Item {
                    visible: menu.populated
                    width: menu.width
                    height: menu.height

                    MouseArea {
                        anchors.fill: parent
                        acceptedButtons: Qt.LeftButton
                    }

                    NowPlayingZone {
                        id: menu
                        anchors.verticalCenter: parent.verticalCenter
                        instances: root.menuButtons
                        size: "s"
                        look: UiConfig.m3eStyle ? "m3e" : "transport"
                        transportOnly: true
                        room: Number.POSITIVE_INFINITY
                        dropOrder: Overflow.floatingDropOrder
                    }
                }
            }
        }
    }

    // a zone doesn't mirror its own anchors, so the host takes the end place
    Item {
        id: buttonsHost
        anchors.right: parent.right
        anchors.rightMargin: root.inset
        anchors.verticalCenter: parent.verticalCenter
        width: buttonRow.implicitWidth
        height: buttonRow.implicitHeight

        // a disabled button must not let the click through to the open target beneath it
        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.LeftButton
        }

        RowLayout {
            id: buttonRow
            anchors.fill: parent
            spacing: Theme.spacingXS

            // the fit decided what moves; the elements it leaves in the row all stay
            NowPlayingZone {
                id: extras
                Layout.alignment: Qt.AlignVCenter
                instances: root.extraButtons
                size: "s"
                spacing: Theme.spacingXS
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                room: Number.POSITIVE_INFINITY
                dropOrder: Overflow.floatingDropOrder
            }

            NowPlayingZone {
                id: shuffle
                Layout.alignment: Qt.AlignVCenter
                instances: root.transportButtons.filter(i => i.type === "shuffle")
                size: "s"
                spacing: Theme.spacingXS
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                plainToggles: true
                room: Number.POSITIVE_INFINITY
                dropOrder: Overflow.floatingDropOrder
            }

            NowPlayingZone {
                id: controls
                Layout.alignment: Qt.AlignVCenter
                Layout.leftMargin: shuffle.visible ? PlayerMetrics.floatingGroupGap - buttonRow.spacing : 0
                instances: root.transportButtons.filter(i => i.type !== "shuffle")
                size: "s"
                spacing: Theme.spacingXS
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                plainToggles: true
                playWidth: PlayerMetrics.floatingPlayWidth
                playHeight: PlayerMetrics.floatingPlayHeight
                room: Number.POSITIVE_INFINITY
                dropOrder: Overflow.floatingDropOrder
            }

            NowPlayingZone {
                id: side
                Layout.alignment: Qt.AlignVCenter
                Layout.leftMargin: extras.visible || shuffle.visible || controls.visible ? PlayerMetrics.floatingGroupGap - buttonRow.spacing : 0
                instances: root.sideButtons
                size: "s"
                spacing: Theme.spacingXS
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                room: Number.POSITIVE_INFINITY
                dropOrder: Overflow.floatingDropOrder
            }
        }
    }
}
