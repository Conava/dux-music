pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format
import "../Common/FloatingFit.js" as Fit
import "../Common/PlayerFill.js" as Fill

// The floating player's content: the player is its own progress bar. Its filled part (FloatingFill) runs from the
// circle around the cover to the full width. The row is fixed: the cover, title and heart the player's layout holds,
// then ⋮, shuffle, previous, play and next. It only shows the progress: a click outside its buttons opens the full
// view, where the seekbar is. Nothing in here moves on its own; a track change slides the texts.
Item {
    id: root
    objectName: "floatingPlayer"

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
    readonly property bool shuffleOffered: parts.buttons.some(i => i.type === "shuffle")
    readonly property bool heartOffered: titleInstance !== null && titleInstance.options?.favorite === true
    // whether shuffle and the heart keep their place at this width (FloatingFit.js)
    readonly property var fitted: Fit.fit({
        "width": width,
        "cover": hasCover,
        "title": titleInstance !== null,
        "heart": heartOffered,
        "shuffle": shuffleOffered,
        "m": {
            "titleMin": PlayerMetrics.floatingTitleMinWidth,
            "pad": inset,
            "gap": Theme.spacingM,
            "cover": PlayerMetrics.floatingCoverSize,
            "heart": Theme.buttonHeightS + Theme.spacingS,
            "button": Theme.buttonHeightS,
            "play": PlayerMetrics.floatingPlayWidth,
            "step": Theme.spacingXS,
            "groupGap": PlayerMetrics.floatingGroupGap
        }
    })
    readonly property bool hasHeart: fitted.heart
    readonly property var transportButtons: parts.buttons.filter(i => i.type !== "shuffle")
    readonly property var shuffleButtons: fitted.shuffle ? parts.buttons.filter(i => i.type === "shuffle") : []
    // the ⋮ menu: a fixed list, with the heart and shuffle while the row has no room for them, and the lyrics and
    // queue while the window has no header to hold their toggle
    readonly property var menuTypes: [heartOffered && !fitted.heart ? "favorite" : "", shuffleOffered && !fitted.shuffle ? "shuffle" : "", "repeat", "goToArtist", "goToAlbum", "addToPlaylist", "sleep", "speed", "device", "details", !StyleSource.windowTitleBars && UiConfig.sideViews.length > 0 ? "sidePanel" : ""].filter(t => t !== "")
    readonly property var menuInstances: menuTypes.map(type => ({
                "id": "menu-" + type,
                "type": type,
                "hidden": false,
                "placement": "overflow",
                "options": {}
            }))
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
            // text gives way to the buttons and never runs under them
            Layout.minimumWidth: 0
            Layout.maximumWidth: PlayerMetrics.floatingTitleMaxWidth + tailSpace
            Layout.alignment: Qt.AlignVCenter
            // the heart follows the text's end
            readonly property real tailSpace: root.hasHeart ? heart.width + Theme.spacingS : 0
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

            FavoriteButton {
                id: heart
                anchors.left: lines.right
                anchors.leftMargin: Theme.spacingS
                anchors.verticalCenter: parent.verticalCenter
                visible: root.hasHeart
                kind: "track"
                item: root.track
                buttonSize: Theme.buttonHeightS
                activeColor: ArtColors.text
                inactiveColor: ArtColors.text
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

            NowPlayingZone {
                id: menu
                objectName: "floatingMenu"
                Layout.alignment: Qt.AlignVCenter
                instances: root.menuInstances
                size: "s"
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                room: Number.POSITIVE_INFINITY
                dropOrder: root.menuTypes
            }

            NowPlayingZone {
                id: shuffle
                Layout.alignment: Qt.AlignVCenter
                instances: root.shuffleButtons
                size: "s"
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                plainToggles: true
            }

            NowPlayingZone {
                id: controls
                Layout.alignment: Qt.AlignVCenter
                Layout.leftMargin: shuffle.visible ? PlayerMetrics.floatingGroupGap - buttonRow.spacing : 0
                instances: root.transportButtons
                size: "s"
                spacing: Theme.spacingXS
                look: UiConfig.m3eStyle ? "m3e" : "transport"
                transportOnly: true
                plainToggles: true
                playWidth: PlayerMetrics.floatingPlayWidth
                playHeight: PlayerMetrics.floatingPlayHeight
            }
        }
    }
}
