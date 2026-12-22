pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// The full view's track: the title, a link to the album, with its heart right after it, then the artists. Each line runs
// round while it doesn't fit and `active` is set.
Column {
    id: root

    property real titleSize: Theme.fontSizeXXLarge
    property real artistSize: Theme.fontSizeLarge
    // shown, playing and not minimized: the owner's say on whether the lines may move
    property bool active: false
    // takes the focus back when the title stops being a link
    property Item home: null
    // the title text's objectName, for the scenarios to find the one that shows
    property string titleName: ""

    readonly property var track: PlayerService.current
    readonly property bool hasAlbum: (track?.albumId ?? "") !== ""

    // a focused plain title would keep the player's keys off. Without a track the window closes the view and moves the focus
    onHasAlbumChanged: {
        if (!hasAlbum && track !== null && title.activeFocus)
            home?.forceActiveFocus();
    }

    function openAlbum(): void {
        Router.runElement("goToAlbum", "view");
    }

    spacing: Theme.spacingXS

    Item {
        width: parent.width
        height: Math.max(title.implicitHeight, heart.height)

        DScrollingText {
            id: title
            objectName: root.titleName
            x: LayoutMirroring.enabled ? parent.width - width : 0
            anchors.verticalCenter: parent.verticalCenter
            width: Math.min(implicitTextWidth, parent.width - heart.width - Theme.spacingXS)
            text: root.track?.title ?? ""
            font.pixelSize: root.titleSize
            font.weight: Theme.fontWeightMedium
            font.underline: root.hasAlbum && (titleMouse.containsMouse || activeFocus)
            color: ArtColors.text
            active: root.active
            fadeEdges: true
            loop: true
            holdStartMs: PlayerMetrics.mediaTextScrollHold
            loopGap: PlayerMetrics.mediaTextScrollGap
            pxPerMs: PlayerMetrics.mediaTextScrollSpeed / 1000
            stepInterval: PlayerMetrics.mediaTextScrollStep
            // the focused item can't stop being a Tab stop, so it stays one until the focus has moved
            activeFocusOnTab: root.hasAlbum || activeFocus
            Accessible.role: root.hasAlbum ? Accessible.Link : Accessible.StaticText
            Accessible.description: root.hasAlbum ? UiConfig.elementLabel("goToAlbum") : ""
            Accessible.onPressAction: root.openAlbum()
            Keys.onPressed: event => {
                if (!root.hasAlbum || ![Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space].includes(event.key))
                    return;
                root.openAlbum();
                event.accepted = true;
            }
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
            }

            MouseArea {
                id: titleMouse
                anchors.fill: parent
                enabled: root.hasAlbum
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onClicked: root.openAlbum()
            }
        }

        // beside the title, which clips what reaches over its edges
        FocusRing {
            anchors.fill: title
            radius: Theme.cornerRadiusXS
            visible: root.hasAlbum && title.activeFocus
        }

        FavoriteButton {
            id: heart
            x: LayoutMirroring.enabled ? title.x - width - Theme.spacingXS : title.x + title.width + Theme.spacingXS
            anchors.verticalCenter: parent.verticalCenter
            kind: "track"
            item: root.track
            buttonSize: Theme.buttonHeightS
            activeColor: ArtColors.accent
            inactiveColor: ArtColors.textVariant
        }
    }

    MediaSubtitle {
        width: parent.width
        track: root.track
        line: "artists"
        centered: false
        fontSize: root.artistSize
        scrolls: true
        active: root.active
    }
}
