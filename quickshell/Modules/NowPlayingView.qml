pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules.Settings
import qs.DCommon.Widgets
import qs.Widgets

// Expanded now playing: the header and its menus over one of the two layouts, and in a narrow window the bottom sheet
// with the lyrics and the queue over them. Router.openNowPlaying picks which panes it opens with.
Rectangle {
    id: root

    // how far the window's header sits above the view: the ambient backdrop runs up under it
    property real ambientReach: 0
    // the view's cover, and whether the travelling one stands in for it
    readonly property PlayerArt artItem: layout?.artItem ?? null
    property bool artHeld: false
    readonly property bool shown: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property FullViewLayout layout: layoutLoader.item as FullViewLayout
    readonly property bool wide: width >= PlayerMetrics.fullWideBreakpoint
    // what the controls take at the bottom, 0 under the sheet; the window's snackbar sits above it
    readonly property real controlsHeight: karaoke.open ? karaoke.controlsHeight : sheet.visible ? 0 : layout?.controlsHeight ?? 0
    readonly property bool singlePane: layout?.singlePane ?? true
    // the sheet covers the player: Escape closes that first
    readonly property bool panesCover: sheet.open

    // why the track has no karaoke, "" when it has
    readonly property string karaokeReason: {
        if (PlayerService.lyricsSynced)
            return "";
        switch (PlayerService.lyricsState) {
        case "ready":
            return I18n.tr("No synced lyrics", "karaoke: the track's lyrics have no timing");
        case "idle":
        case "loading":
            return I18n.tr("Loading lyrics", "lyrics loading indicator");
        }
        return PlayerService.lyricsMessage;
    }

    LyricsHold {
        active: root.shown && UiConfig.lyricsOn
    }

    // The compositor refuses a second popup while the first fades, so the next menu opens once the last one is gone.
    property DMenu nextMenu: null
    readonly property bool menusGone: !viewMenu.opened && viewMenu.t === 0 && !customizeMenu.opened && customizeMenu.t === 0
    onMenusGoneChanged: Qt.callLater(openNextMenu)

    function switchMenu(next: DMenu) {
        nextMenu = next;
        Qt.callLater(openNextMenu);
    }

    function openNextMenu() {
        if (!nextMenu || !menusGone)
            return;
        const next = nextMenu;
        nextMenu = null;
        next.openLike(next === viewMenu ? customizeMenu : viewMenu);
    }

    Connections {
        target: UiConfig
        function onSideLayoutChanged() {
            if (root.shown && Theme.animationsEnabled)
                layoutFade.restart();
        }
    }

    // the window paints the background, so the view has the same transparency as every other page
    color: "transparent"
    focus: true
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    // the tab chain would leave for the window's controls before reaching the view's own
    Keys.onTabPressed: event => {
        if (activeFocus && karaoke.open)
            karaoke.takeFocus(Qt.TabFocusReason);
        else if (activeFocus && sheet.open)
            sheet.takeFocus(Qt.TabFocusReason);
        else if (activeFocus)
            closeButton.forceActiveFocus(Qt.TabFocusReason);
        else
            event.accepted = false;
    }

    // the blurred cover behind everything, up under the window's header
    Loader {
        y: -root.ambientReach
        width: parent.width
        height: parent.height + root.ambientReach
        active: UiConfig.ambientMode
        visible: !karaoke.covers
        sourceComponent: FullViewBackground {}
    }

    // swallows clicks so the pages underneath stay inert
    MouseArea {
        anchors.fill: parent
    }

    DIconButton {
        id: closeButton
        anchors.left: parent.left
        anchors.top: parent.top
        anchors.margins: Theme.spacingL
        iconName: "keyboard_arrow_down"
        variant: "tonal"
        containerColor: ArtColors.accentSecondaryContainer
        contentColor: ArtColors.onAccentSecondaryContainer
        // no Tab stop under the sheet, once the focus has moved into it
        focusPolicy: activeFocus || !sheet.covers ? Qt.StrongFocus : Qt.NoFocus
        enabled: !karaoke.covers
        Accessible.name: I18n.tr("Close now playing", "expanded now playing close button")
        tooltipText: Accessible.name
        onClicked: Router.nowPlayingOpen = false
    }

    NowPlayingZone {
        id: playingFrom
        anchors.left: closeButton.right
        anchors.right: karaokeNote.visible ? karaokeNote.left : karaokeButton.visible ? karaokeButton.left : moreButton.left
        anchors.leftMargin: Theme.spacingM
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: closeButton.verticalCenter
        // a zone turns mirroring off for its transport; this one is a line of text between the header's buttons
        LayoutMirroring.enabled: I18n.isRtl
        context: "view"
        textLook: "header"
        types: ["playingFrom"]
        enabled: !sheet.open && !karaoke.covers
    }

    // a disabled button has no tooltip, so the reason stands beside it
    StyledText {
        id: karaokeNote
        objectName: "karaokeNote"
        anchors.right: karaokeButton.left
        anchors.rightMargin: Theme.spacingS
        anchors.verticalCenter: moreButton.verticalCenter
        visible: karaokeButton.visible && !sheet.open && root.karaokeReason !== ""
        text: root.karaokeReason
        color: ArtColors.textVariant
        font.pixelSize: Theme.fontSizeSmall
        wrapMode: Text.NoWrap
        Accessible.ignored: true
    }

    DIconButton {
        id: karaokeButton
        objectName: "viewKaraoke"
        anchors.right: moreButton.left
        anchors.rightMargin: Theme.spacingS
        anchors.verticalCenter: moreButton.verticalCenter
        visible: UiConfig.lyricsOn
        enabled: root.karaokeReason === "" && !karaoke.covers
        iconName: "mic"
        iconColor: ArtColors.textVariant
        focusPolicy: activeFocus || !sheet.covers ? Qt.StrongFocus : Qt.NoFocus
        Accessible.name: I18n.tr("Karaoke", "full view button and the view it opens: large synced lyrics for singing along")
        Accessible.description: root.karaokeReason
        tooltipText: Accessible.name
        onClicked: Router.openKaraoke()
    }

    DIconButton {
        id: moreButton
        objectName: "viewMore"
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: Theme.spacingL
        iconName: "more_vert"
        variant: "tonal"
        containerColor: ArtColors.accentSecondaryContainer
        contentColor: ArtColors.onAccentSecondaryContainer
        focusPolicy: activeFocus || !sheet.covers ? Qt.StrongFocus : Qt.NoFocus
        enabled: !karaoke.covers
        Accessible.name: I18n.tr("More", "track row menu button")
        tooltipText: Accessible.name
        onClicked: viewMenu.open(moreButton)

        DMenu {
            id: viewMenu
            // the zone's entries, so they are enabled and lit by the same rules as in the player's ⋮
            model: ["goToArtist", "goToAlbum", "sleep", "speed"].concat(UiConfig.sideLayout ? ["device"] : [], "details").map(type => Object.assign(playingFrom.menuEntry(type), type === "details" ? {
                    "text": I18n.tr("Track details", "now playing full view menu: opens the track's details")
                } : {})).concat([
                {
                    "divider": true
                },
                {
                    "id": "customize",
                    "text": I18n.tr("Customize", "now playing full view menu: its options"),
                    "icon": "tune"
                }
            ])
            onTriggered: id => {
                if (id === "customize")
                    root.switchMenu(customizeMenu);
                else
                    Router.runElement(id, "view");
            }
        }

        DMenu {
            id: customizeMenu
            minimumWidth: SettingsMetrics.choiceCardWidth * 2 + Theme.spacingL * 4
            model: [
                {
                    "id": "back",
                    "text": I18n.tr("Back", "menu entry that returns to the previous menu"),
                    "icon": I18n.isRtl ? "arrow_forward" : "arrow_back"
                },
                {
                    "divider": true
                },
                {
                    "id": "side",
                    "text": I18n.tr("Side panel", "full view layout: lyrics and queue in panels beside the player"),
                    "icon": I18n.isRtl ? "dock_to_right" : "dock_to_left",
                    "checked": UiConfig.sideLayout,
                    "keepOpen": true
                },
                {
                    "id": "bar",
                    "text": I18n.tr("Bottom bar", "full view layout: every control in a bar at the bottom"),
                    "icon": "bottom_navigation",
                    "checked": !UiConfig.sideLayout,
                    "keepOpen": true
                }
            ].concat(UiConfig.sideLayout ? [] : [
                {
                    "divider": true
                },
                {
                    "id": "controls",
                    "text": I18n.tr("Full view controls", "now playing setting"),
                    "content": controlCards
                }
            ], [
                {
                    "divider": true
                },
                {
                    "id": "ambient",
                    "text": I18n.tr("Ambient mode", "now playing setting: the blurred cover behind the full view"),
                    "icon": "blur_on",
                    "active": UiConfig.ambientMode,
                    "keepOpen": true
                }
            ])
            onTriggered: id => {
                switch (id) {
                case "back":
                    root.switchMenu(viewMenu);
                    return;
                case "side":
                case "bar":
                    UiConfig.setNowPlaying({
                        "layout": id
                    });
                    return;
                case "ambient":
                    UiConfig.setNowPlaying({
                        "ambient": !UiConfig.ambientMode
                    });
                    return;
                }
            }

            Component {
                id: controlCards
                FullViewCards {
                    takesFocus: false
                    cardWidth: (width - spacing) / 2
                }
            }
        }
    }

    Loader {
        id: layoutLoader
        anchors.left: parent.left
        anchors.right: parent.right
        y: closeButton.y + closeButton.height + Theme.spacingL
        height: root.height - y
        visible: !karaoke.covers
        sourceComponent: UiConfig.sideLayout ? sideLayout : barLayout
    }

    Component {
        id: sideLayout
        FullViewSide {
            artHeld: root.artHeld
            home: root
            shown: root.shown && !sheet.covers && !karaoke.covers
            enabled: !sheet.covers && !karaoke.covers
        }
    }

    Component {
        id: barLayout
        FullViewBar {
            artHeld: root.artHeld
            home: root
            shown: root.shown && !sheet.covers && !karaoke.covers
            enabled: !sheet.covers && !karaoke.covers
        }
    }

    Item {
        anchors.fill: parent
        visible: !karaoke.covers

        FullViewSheet {
            id: sheet
            anchors.fill: parent
            open: !root.wide && Router.viewPane !== ""
            wide: root.wide
            animated: Theme.animationsEnabled && root.visible
            home: root
            onDismissed: Router.setViewPanes([])
        }
    }

    KaraokeView {
        id: karaoke
        objectName: "karaoke"
        anchors.fill: parent
        open: Router.karaokeOpen
        animated: Theme.animationsEnabled && root.visible
        shown: root.shown
        ambientReach: root.ambientReach
        message: root.karaokeReason
        home: root
    }

    // the layout picked in the view's own menu fades in in place of the other
    NumberAnimation {
        id: layoutFade
        target: layoutLoader
        property: "opacity"
        from: 0
        to: 1
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }
}
