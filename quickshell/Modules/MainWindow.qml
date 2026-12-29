pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "../Services/SearchPopup.js" as SearchPopup
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings
import qs.Modules.Setup
import "../Common/NavFit.js" as NavFit

DFloatingWindow {
    id: window

    signal closeRequested
    signal miniRequested

    // while the mini player stands in for this window: what had the focus, and whether it was maximized
    property Item focusBeforeMini: null
    property bool maximizedBeforeMini: false

    function stepAside() {
        focusBeforeMini = focusScope.keyItem;
        maximizedBeforeMini = maximized;
    }

    // once shown again
    function comeBack() {
        maximized = maximizedBeforeMini;
        (focusBeforeMini?.visible ? focusBeforeMini : focusScope).forceActiveFocus();
        focusBeforeMini = null;
    }

    // the bottom bar's slides
    component PanelMotion: NumberAnimation {
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }

    readonly property bool compact: width < PlayerMetrics.compactBreakpoint
    // "rail" | "top" | "bottom"; automatic follows M3: a rail on wide windows, a bar at the bottom on narrow ones
    readonly property string navMode: UiConfig.navStyle === "rail" || UiConfig.navStyle === "auto" && !compact ? "rail" : UiConfig.navStyle === "bar" ? UiConfig.navBarPosition : "bottom"
    readonly property bool railNav: navMode === "rail"
    readonly property bool topNav: navMode === "top"
    readonly property bool bottomNav: navMode === "bottom"
    // what the bar at the window's bottom takes there, 0 without it; the player, the pages and the snackbar stay above
    readonly property real bottomNavHeight: bottomNav ? bottomEntries.implicitHeight : 0

    // Search and Settings are navigation entries while the header is gone: title bars off, or the handle or hidden layout
    readonly property bool headerOff: !StyleSource.windowHeader
    readonly property string chromeLayout: StyleSource.windowLayout
    // The header's search field. Wherever it is missing, Search is a navigation entry. It goes by the window's width and
    // the settings alone, never by what else the header holds, so it can't flip back and forth.
    readonly property bool headerFieldPlanned: !headerOff && !topNav && !compact
    readonly property bool headerField: headerFieldPlanned && !Router.setupOpen
    // nothing of the app builds or draws before the setup is decided, and not while it stands in for the app
    readonly property bool appShown: Router.setupDecided && !Router.setupOpen
    // the first page builds from the setup's last step on, hidden, so Finish reveals it finished
    readonly property bool appBuilt: Router.setupDecided && (!Router.setupOpen || Router.homePrepared)
    // 1 with the app shown; the pages settle in when the setup finishes
    property real appReveal: Router.setupOpen ? 0 : 1
    // 1 while the setup shows
    property real setupReveal: Router.setupOpen ? 1 : 0
    // the decision itself lands at once; only a later Finish animates
    property bool revealArmed: false
    readonly property bool decided: Router.setupDecided
    onDecidedChanged: {
        if (decided)
            Qt.callLater(() => window.revealArmed = true);
    }
    Component.onCompleted: {
        if (decided)
            Qt.callLater(() => window.revealArmed = true);
    }
    // the pages whose search field the header field stands in for
    readonly property bool searchRoute: Router.page === "search" || Router.page === "catalogSearch"
    // with title bars off the compositor decorates, or leaves the window to its own means of moving it
    readonly property bool handleShown: chromeLayout === "handle"
    // Hidden has no control to restore a maximized window, nor one to close it: Escape closes
    readonly property bool closesOnEscape: chromeLayout === "hidden"
    // what the header's place at the top holds: the header, the handle's strip, or just the inset
    readonly property real topHeight: !headerOff ? header.height : handleShown ? Theme.windowInset * 2 + Theme.bottomSheetHandleHeight : Theme.windowInset
    // the bottom bar is the floating pill over the content pane, which then reaches the window's bottom
    readonly property bool floatingBar: UiConfig.floatingLook
    // the card bar opens the side panel itself, but has no such buttons compact and isn't there with nothing playing
    readonly property bool barOpensPanes: !floatingBar && !compact && bottomBar.placed
    // a bottom sheet of this window covers the floating player's place; the player steps aside for it
    readonly property bool sheetOpen: Router.sheets.some(sheet => sheet.hostWindow === window.contentItem.Window.window)
    readonly property var navModel: UiConfig.entriesModel(Router.navEntries)
    // both lists the navigation can show, whichever does; their sizes decide
    readonly property var fullModel: UiConfig.entriesModel(UiConfig.shownNavigation)
    readonly property var foldedModel: UiConfig.entriesModel(UiConfig.foldedNavigation)
    readonly property bool navFolded: topNav ? topEntries.fit.folded : bottomNav ? bottomEntries.fit.folded : navRail.folded

    // Inline settings cover the pages, which stay hidden behind them.
    property bool inlineSettingsOpen: false
    readonly property SettingsView inlineSettings: inlineSettingsLoader.item as SettingsView
    property Item focusBeforeSettings: null

    // page: "" (as it was), a tab id, or "<tab>/<sub-page>"
    function openSettings(page) {
        if (!inlineSettingsOpen) {
            focusBeforeSettings = focusScope.keyItem;
            inlineSettingsOpen = true;
            inlineSettings.forceActiveFocus();
        }
        inlineSettings.open(page);
    }

    function openSettingsAt(entry) {
        openSettings("");
        inlineSettings.openSearchResult(entry);
    }

    function closeSettings() {
        if (!inlineSettingsOpen)
            return;
        inlineSettingsOpen = false;
        (focusBeforeSettings?.visible ? focusBeforeSettings : focusScope).forceActiveFocus();
        focusBeforeSettings = null;
    }

    Binding {
        target: Router
        property: "navFolded"
        value: window.navFolded
    }

    Binding {
        target: Router
        property: "pageWidthAhead"
        value: contentPane.finalWidth - contentPane.width
    }

    Binding {
        target: Router
        property: "headerSearchField"
        // the page built behind the setup is laid out for the field it will have
        value: window.headerFieldPlanned && (!Router.setupOpen || Router.homePrepared)
    }

    Binding {
        target: UiConfig
        property: "searchInHeader"
        value: window.headerFieldPlanned
    }

    Binding {
        target: Router
        property: "panelRoom"
        value: main.finalWidth
    }

    Binding {
        target: Router
        property: "panelReady"
        value: window.appShown && window.visible && window.backingWindowVisible && PlayerService.statusKnown
    }

    Binding {
        target: Router
        property: "panelBlocked"
        value: window.inlineSettingsOpen
    }

    // suggestions are counted on the page that shows, clear of the pill
    readonly property string shownRoute: Router.route
    onShownRouteChanged: SuggestionService.newVisit()
    onVisibleChanged: {
        if (visible)
            SuggestionService.poke();
        else
            SuggestionService.newVisit();
    }
    Binding {
        target: SuggestionService
        property: "covered"
        value: !window.appShown || window.inlineSettingsOpen || Router.nowPlayingOpen || sideHost.covering || window.sheetOpen || shortcuts.dialogOpen || Router.editing
    }
    Binding {
        target: SuggestionService
        property: "bottomInset"
        value: Router.pageEndInset
    }

    // the page ends scroll clear of the pill, following its slide
    Binding {
        target: Router
        property: "pageEndInset"
        value: window.floatingBar ? (PlayerMetrics.floatingHeight + PlayerMetrics.floatingMargin + PlayerMetrics.floatingEndGap) * bottomBar.placeReveal : 0
    }

    title: I18n.tr("Dux Music", "app name")
    minimumSize: Qt.size(PlayerMetrics.windowMinWidth, PlayerMetrics.windowMinHeight)
    implicitWidth: PlayerMetrics.windowWidth
    implicitHeight: screen ? Math.min(PlayerMetrics.windowHeight, screen.height - PlayerMetrics.screenMargin) : PlayerMetrics.windowHeight
    surfaceColor: Theme.withAlpha(Theme.blend(Theme.hostRecessSurface, ArtColors.windowSurface, body.fullReveal), Theme.floatingWindowTransparency)
    visible: true
    onClosed: window.closeRequested()
    // Hidden has no control to restore a maximized window
    onClosesOnEscapeChanged: {
        if (closesOnEscape && maximized)
            maximized = false;
    }

    FocusScope {
        id: focusScope
        anchors.fill: parent
        focus: true
        // a hidden window's items still count as visible, so their timers and animations would go on
        visible: window.visible

        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        Component.onCompleted: forceActiveFocus()

        readonly property Item keyItem: Window.activeFocusItem
        // nothing is counted while minimized, so coming back looks again
        readonly property int windowVisibility: Window.visibility
        onWindowVisibilityChanged: SuggestionService.poke()
        // the keyboard went on to the page behind the opened rail
        onKeyItemChanged: {
            if (navRail.open && main.holds(keyItem))
                navRail.open = false;
        }
        // the first pointer, wheel or touch input of a page. Here as an ancestor of everything: a layer on top
        // would take the hover from what is below.
        HoverHandler {
            enabled: !SuggestionService.touched
            onPointChanged: SuggestionService.pointerAt(point.scenePosition)
        }
        WheelHandler {
            enabled: !SuggestionService.touched
            blocking: false
            acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
            onWheel: SuggestionService.input()
        }
        PointHandler {
            acceptedButtons: Qt.AllButtons
            enabled: !SuggestionService.touched
            onActiveChanged: if (active)
                SuggestionService.input()
        }

        // the keys no field takes
        Keys.onShortcutOverride: event => {
            SuggestionService.input();
            event.accepted = shortcuts.dropdownOpen;
        }

        WindowShortcuts {
            id: shortcuts
            appShown: window.appShown
            inlineSettingsOpen: window.inlineSettingsOpen
            railOpen: navRail.open
            closesOnEscape: window.closesOnEscape
            keyItem: focusScope.keyItem
            onCloseRequested: window.closeRequested()
            onMiniRequested: window.miniRequested()
        }

        readonly property EscapeLayer _viewLayer: EscapeLayer {
            owner: focusScope
            active: Router.nowPlayingOpen && window.appShown
            onEscaped: Router.escapeNowPlaying()
        }

        TapHandler {
            // a thumb press is held and shoves the mouse; act on release like browsers do
            acceptedButtons: Qt.BackButton | Qt.ForwardButton
            gesturePolicy: TapHandler.ReleaseWithinBounds
            longPressThreshold: 0
            enabled: window.appShown && !shortcuts.dialogOpen
            onTapped: (point, button) => {
                if (button === Qt.BackButton)
                    Router.back();
                else
                    Router.forward();
            }
        }

        // over the header rather than in its row, so the width it takes from the header's buttons can't loop through itself
        ScopedSearch {
            id: headerSearch
            objectName: "headerSearchField"
            global: true
            visible: window.headerField && !window.inlineSettingsOpen
            // the search pages show no field of their own beside this one, so there this is the page's field and
            // takes the focus as the page's own would
            pageField: window.searchRoute
            onPageFieldChanged: {
                claim();
                if (pageField && visible)
                    forceActiveFocus();
            }
            z: Theme.zHeader
            x: (header.width - width) / 2
            y: (header.height - height) / 2
            width: PlayerMetrics.headerSearchWidth
            height: Theme.buttonHeightXS
            placeholderText: I18n.tr("Search albums, artists and tracks", "search field placeholder")
            Accessible.name: I18n.tr("Search", "header button")
            // Hiding clears the focus after `visible` is already false, so remember it while shown.
            property bool hadFocus: false
            onInputFocusedChanged: {
                if (visible)
                    hadFocus = inputFocused;
            }
            // narrowed while typing: the search page's own field shows in its place and takes over
            onVisibleChanged: {
                if (visible || !hadFocus)
                    return;
                hadFocus = false;
                Qt.callLater(() => {
                    if (window.searchRoute && !window.inlineSettingsOpen)
                        Router.pageSearch?.forceActiveFocus();
                });
            }
            onTextChanged: {
                if (!inputFocused)
                    return;
                PlayerService.search(text);
                // a link is opened from the list under the field, not searched for
                if (text === "" || window.searchRoute || SearchPopup.isLink(text))
                    return;
                Router.go("search");
                // the search page focuses its own field when it loads
                forceActiveFocus();
            }

            // a Binding, not a plain one: Escape's clear assigns the text
            readonly property Binding _query: Binding {
                target: headerSearch
                property: "text"
                value: PlayerService.searchQuery
                when: !headerSearch.inputFocused
                // the default would put back the text from before the binding, which is stale after a widen
                restoreMode: Binding.RestoreNone
            }
        }

        // the top bar: the entries stand in the header, over it for the same reason
        DFlexibleNavigationBar {
            id: topEntries
            objectName: "topNavigation"
            readonly property var fit: NavFit.top(widthsOf(window.fullModel), widthsOf(window.foldedModel), UiConfig.barLabels, header.width, {
                "start": header.edgeInset,
                "end": header.buttonsReserve,
                "title": Math.ceil(titleMetrics.advanceWidth),
                "titleGap": header.titleGap,
                "icon": iconEntryWidth,
                "spacing": spacing
            })
            visible: window.topNav && window.appShown && DaemonBridge.connected && !window.inlineSettingsOpen
            z: Theme.zHeader
            x: (I18n.isRtl ? header.width - fit.x - fit.width : fit.x) - ringRoom
            width: fit.width + ringRoom * 2
            height: header.height
            form: fit.labels ? "inline" : "inlineIcons"
            mutedColor: Theme.hostTextVariant
            pillColor: Theme.hostSelectedContainer
            model: window.navModel
            currentIndex: Router.navIndex
            onActivated: index => Router.openEntry(Router.navEntries[index])

            StyledTextMetrics {
                id: titleMetrics
                text: window.title
                font.pixelSize: header.titleFontSize
                font.weight: header.titleWeight
            }
        }

        Column {
            anchors.fill: parent
            spacing: 0
            visible: !window.inlineSettingsOpen

            DWindowHeader {
                id: header
                objectName: "windowHeader"
                width: parent.width
                z: Theme.zHeader
                visible: !window.headerOff
                controls: windowControls
                // a bar at the top is taller than the header's own row, which then stands in its middle
                height: Math.max(implicitHeight, window.topNav ? Theme.buttonHeightM : 0)
                verticalPadding: window.topNav ? (Theme.buttonHeightM - DC.Style.windowButtonSize) / 2 : DC.Style.windowChromeInset
                bottomPadding: verticalPadding
                // the entries may need the app name's place
                title: topEntries.visible && !topEntries.fit.title ? "" : window.title
                titleAlignment: Router.setupOpen ? Text.AlignHCenter : Text.AlignLeft
                onCloseRequested: window.closeRequested()

                // keeps the header's height while the field floats over it and the compositor draws the title
                Item {
                    width: 1
                    height: Theme.buttonHeightXS
                    visible: window.headerField
                }

                // the app's own actions, apart from the window buttons
                Row {
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Theme.spacingXS

                    // the rail has its own
                    DIconButton {
                        objectName: "headerSettings"
                        visible: !window.railNav && window.appShown
                        buttonSize: Theme.buttonHeightXS
                        iconSize: Theme.iconSizeSmall
                        iconName: "settings"
                        iconColor: Theme.hostTextVariant
                        tooltipText: I18n.tr("Settings", "the settings window")
                        Accessible.role: Accessible.Button
                        Accessible.name: tooltipText
                        onClicked: Router.openSettings("")
                    }

                    DIconButton {
                        objectName: "headerMini"
                        visible: window.appShown
                        buttonSize: Theme.buttonHeightXS
                        iconSize: Theme.iconSizeSmall
                        iconName: "picture_in_picture_alt"
                        iconColor: Theme.hostTextVariant
                        tooltipText: I18n.tr("Mini player", "header button and window: the small player window")
                        Accessible.role: Accessible.Button
                        Accessible.name: tooltipText
                        onClicked: window.miniRequested()
                    }

                    DIconButton {
                        objectName: "headerPanel"
                        visible: window.appShown && !window.barOpensPanes
                        buttonSize: Theme.buttonHeightXS
                        iconSize: Theme.iconSizeSmall
                        iconName: I18n.isRtl ? "left_panel_open" : "right_panel_open"
                        iconColor: filled ? contentColor : Theme.hostTextVariant
                        checkable: true
                        checked: Router.panel !== ""
                        // the full view has its own and covers the panel; the room stays, so nothing beside it moves
                        enabled: !Router.nowPlayingOpen
                        opacity: enabled ? 1 : 0
                        Behavior on opacity {
                            enabled: Theme.animationsEnabled
                            NumberAnimation {
                                duration: Theme.expressiveDurations.expressiveEffects
                                easing.type: Easing.BezierSpline
                                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                            }
                        }
                        Accessible.ignored: !enabled
                        tooltipText: I18n.tr("Lyrics and queue", "window header button showing the lyrics and queue beside the pages")
                        Accessible.role: Accessible.Button
                        Accessible.name: tooltipText
                        onClicked: Router.toggleSidePanel()
                    }
                }
            }

            Item {
                id: topSpace
                width: parent.width
                height: window.headerOff ? window.topHeight : 0
                visible: window.headerOff
            }

            Item {
                id: body
                width: parent.width
                height: parent.height - window.topHeight
                visible: DaemonBridge.connected

                readonly property bool fullWanted: window.appShown && Router.nowPlayingOpen && PlayerService.current !== null
                // follows the flag and outlives it, so the view is still there while the surface shrinks
                property real fullReveal: fullWanted ? 1 : 0
                // the player's own content (pill or panel) is gone first, the pages after it
                readonly property real sourceFade: Math.max(0, 1 - fullReveal / PlayerMetrics.morphPagesFade)

                // in the flag's turn, so a field Router.searchEverything focuses right after keeps the focus
                onFullWantedChanged: {
                    if (fullWanted) {
                        navRail.open = false;
                        (viewLoader.item as NowPlayingView)?.forceActiveFocus();
                    } else if (sideHost.covering)
                        sideHost.focusPanel();
                }

                Behavior on fullReveal {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.large
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.standard
                    }
                }

                // laid out at a fixed size the whole time, so nothing lays out again while the view moves
                Item {
                    id: pages
                    anchors.fill: parent
                    // by the surface's size, not the time: closing, the page is back as the surface uncovers it
                    opacity: Math.max(0, 1 - body.fullReveal / PlayerMetrics.morphViewCover) * window.appReveal
                    // faded as one picture: on their own, the rows would show through the fade under the floating player
                    layer.enabled: opacity > 0 && opacity < 1
                    scale: PlayerMetrics.pageEnterScale + (1 - PlayerMetrics.pageEnterScale) * window.appReveal
                    // back the moment the flag drops: Router.searchEverything focuses a page field in the same turn
                    visible: window.appShown && (body.fullReveal < 1 || !body.fullWanted)

                    NavRail {
                        id: navRail
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.bottom: window.floatingBar ? parent.bottom : bottomBar.top
                        z: 2
                        railNav: window.railNav
                        compact: window.compact
                        pageHeight: contentPane.pageHeight
                    }

                    Item {
                        id: main
                        // the width once the rail has its final width
                        readonly property real finalWidth: pages.width - (window.railNav ? navRail.railWidth : Theme.windowInset) - Theme.windowInset

                        function holds(item: Item): bool {
                            for (let i = item; i; i = i.parent) {
                                if (i === main)
                                    return true;
                            }
                            return false;
                        }
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.bottom: window.floatingBar ? parent.bottom : bottomBar.top
                        anchors.leftMargin: !window.railNav ? Theme.windowInset : navRail.over ? navRail.railWidth : navRail.currentWidth
                        anchors.rightMargin: Theme.windowInset
                        anchors.bottomMargin: Theme.windowInset + (window.floatingBar ? window.bottomNavHeight : 0)

                        PageHost {
                            id: contentPane
                            anchors.left: parent.left
                            anchors.right: parent.right
                            // grows with the side panel, so the gap doesn't jump as it slides in
                            anchors.rightMargin: (sideHost.paneWidth + Theme.windowInset * sideHost.reveal) * (1 - sideHost.overlayMix)
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            appShown: window.appShown
                            appBuilt: window.appBuilt
                            finalWidth: Math.max(0, main.finalWidth - (sideHost.overlay || !sideHost.shown ? 0 : sideHost.dockedFull + Theme.windowInset))
                            pageHeight: Math.max(0, pages.height - Theme.windowInset - (bottomBar.shown && !window.floatingBar ? bottomBar.reach : window.bottomNavHeight))
                        }

                        SidePanelHost {
                            id: sideHost
                            anchors.fill: parent
                            compact: window.compact
                            appShown: window.appShown
                            compactMax: PlayerMetrics.compactBreakpoint - window.width + main.finalWidth + (window.railNav ? navRail.railWidth - (UiConfig.navStyle === "auto" ? Theme.windowInset : Theme.navigationRailWidth) : 0)
                            switchable: !window.barOpensPanes
                            fade: body.sourceFade
                        }
                    }

                    // the page fades out under the floating player, so rows don't show beside and through its edges
                    Rectangle {
                        id: pageFade
                        readonly property color fadeTo: SettingsMetrics.paneColor
                        visible: window.floatingBar && bottomBar.barReveal > 0
                        opacity: bottomBar.barReveal
                        x: bottomBar.paneCentre - width / 2
                        width: contentPane.pageWidth
                        height: PlayerMetrics.floatingFadeHeight
                        anchors.bottom: parent.bottom
                        anchors.bottomMargin: Theme.windowInset + window.bottomNavHeight
                        radius: PlayerMetrics.paneRadius
                        gradient: Gradient {
                            GradientStop {
                                position: 0
                                color: Theme.withAlpha(pageFade.fadeTo, 0)
                            }
                            GradientStop {
                                position: PlayerMetrics.floatingFadeSolid
                                color: pageFade.fadeTo
                            }
                        }

                        // from the player's middle down the page can't be seen any more, so it takes no click; the wheel still scrolls it
                        MouseArea {
                            objectName: "pageFadeGuard"
                            anchors.fill: parent
                            anchors.topMargin: Math.max(0, parent.height - (bottomBar.reach - window.bottomNavHeight - Theme.windowInset - bottomBar.height / 2))
                            acceptedButtons: Qt.AllButtons
                            hoverEnabled: true
                        }
                    }

                    DFlexibleNavigationBar {
                        id: bottomEntries
                        objectName: "bottomNavigation"
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.bottom: parent.bottom
                        // the entries stand in the room from what is above to the window's edge: a page's bottom edge
                        // is a windowInset higher than the bar's top, a player's card is not
                        anchors.bottomMargin: Theme.windowInset / 2 * (window.floatingBar ? 1 : 1 - bottomBar.barReveal)
                        height: window.bottomNavHeight
                        visible: window.bottomNav
                        iconSize: PlayerMetrics.bottomEntryIconSize
                        indicatorWidth: PlayerMetrics.bottomIndicatorWidth
                        indicatorHeight: PlayerMetrics.bottomIndicatorHeight
                        pillHeight: PlayerMetrics.bottomPillHeight
                        minHeight: PlayerMetrics.bottomEntryHeight
                        readonly property var fit: NavFit.bottom(widthsOf(window.fullModel), widthsOf(window.foldedModel), UiConfig.barLabels, width, {
                            "wide": PlayerMetrics.compactBreakpoint,
                            "margin": Theme.windowInset,
                            "spacing": spacing,
                            "minEntry": PlayerMetrics.bottomEntryMinWidth,
                            "icon": iconEntryWidth
                        })
                        form: fit.form
                        mutedColor: Theme.hostTextVariant
                        pillColor: Theme.hostSelectedContainer
                        selectedLabelColor: Theme.hostSelectedText
                        spacing: Theme.spacingS
                        tooltipSide: "top"
                        model: window.navModel
                        currentIndex: Router.navIndex
                        onActivated: index => Router.openEntry(Router.navEntries[index])
                    }

                    NowPlayingBar {
                        id: bottomBar
                        // the page's height reads this: visible also follows the hidden parent
                        readonly property bool placed: window.appShown && PlayerService.current !== null
                        readonly property bool shown: placed && !(window.floatingBar && window.sheetOpen)
                        property real barReveal: shown ? 1 : 0
                        // the page keeps its end clear of the player's place while a sheet has the player out of the way
                        property real placeReveal: placed ? 1 : 0
                        enabled: shown
                        // above the navigation's bar it slides through the entries
                        opacity: body.sourceFade * (window.bottomNav ? barReveal : 1)
                        // the space under the bar; the pill floats that far over the content pane's bottom, and the card
                        // stands right on the navigation's bar
                        readonly property real gap: window.bottomNavHeight + (floating ? Theme.windowInset + PlayerMetrics.floatingMargin : window.bottomNav ? 0 : Theme.windowInset)
                        // how far the shown bar reaches up from the window's bottom
                        readonly property real reach: height + gap
                        // follows the pane every frame, so the pill moves with a sliding panel; the pane sits at the end of
                        // main in right-to-left layouts
                        readonly property real paneCentre: main.x + (I18n.isRtl ? main.width - contentPane.width / 2 : contentPane.width / 2)
                        visible: barReveal > 0
                        floating: window.floatingBar
                        x: floating ? paneCentre - width / 2 : Theme.windowInset
                        // a compact window gives the pill its whole width
                        width: floating ? Math.min(window.compact ? Number.POSITIVE_INFINITY : PlayerMetrics.floatingMaxWidth, contentPane.width - PlayerMetrics.floatingMargin * 2) : parent.width - Theme.windowInset * 2
                        anchors.bottom: parent.bottom
                        // at 0 its top edge is the window's bottom or the navigation's bar, which is where the page's edge
                        // rests without it
                        anchors.bottomMargin: gap - (reach - window.bottomNavHeight) * (1 - barReveal)
                        compact: window.compact

                        Behavior on barReveal {
                            enabled: Theme.animationsEnabled
                            PanelMotion {}
                        }

                        Behavior on placeReveal {
                            enabled: Theme.animationsEnabled
                            PanelMotion {}
                        }
                    }
                }

                // the now-playing surface growing out of the player into the window, over the pages
                Rectangle {
                    id: card
                    readonly property Rectangle source: bottomBar
                    readonly property point sourcePos: Qt.point(bottomBar.x, bottomBar.y)
                    readonly property real remaining: 1 - body.fullReveal

                    x: sourcePos.x * remaining
                    y: sourcePos.y * remaining
                    width: body.width + (source.width - body.width) * remaining
                    height: body.height + (source.height - body.height) * remaining
                    radius: source.radius * remaining
                    // a source with no fill of its own still needs a visible shape to read as growing
                    readonly property color from: source.color.a > 0 ? source.color : ArtColors.cardColor

                    // turns into the window's own surface as it grows and thins out all the way, so it never ends in a jump
                    color: Theme.blend(from, Theme.withAlpha(ArtColors.windowSurface, from.a), body.fullReveal)
                    // over the fading source this adds up to one layer of its colour, not two
                    readonly property real under: pages.opacity * body.sourceFade
                    opacity: (under < 1 ? (1 - under) / (1 - color.a * under) : 0) * (1 - body.fullReveal * body.fullReveal)
                    visible: body.fullReveal > 0 && body.fullReveal < 1
                }

                // full size throughout, so it lays out once; it covers the pages' clicks until it has faded
                Loader {
                    id: viewLoader
                    // never ahead of the surface, or the view would show outside it as it shrinks
                    readonly property real entry: Math.max(0, (body.fullReveal - PlayerMetrics.morphViewCover) / (1 - PlayerMetrics.morphViewCover))

                    // without the header the view reaches to the window's top, at this size all the time
                    readonly property real reach: window.headerOff ? window.topHeight : 0
                    // the view fades in once it is built, over the surface that has been growing since the click
                    property real ready: status === Loader.Ready ? 1 : 0

                    Behavior on ready {
                        enabled: Theme.animationsEnabled
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                        }
                    }

                    y: -reach
                    width: parent.width
                    height: parent.height + reach
                    opacity: entry * ready
                    enabled: body.fullWanted || entry > 0
                    asynchronous: true
                    // built while the pointer is on the floating player, so a click finds it ready and all of it moves as one
                    active: body.fullWanted || body.fullReveal > 0 || bottomBar.aimedAt && window.appShown
                    visible: body.fullWanted || body.fullReveal > 0
                    sourceComponent: NowPlayingView {
                        artHeld: flight.active
                        // the header is transparent and drawn over the view, so the backdrop can run up under it
                        ambientReach: window.headerOff ? 0 : window.topHeight
                    }
                    // only here is the view in the scene, so Tab starts in it and not at the window's controls
                    onLoaded: {
                        if (body.fullWanted)
                            (item as NowPlayingView)?.forceActiveFocus();
                    }

                    transform: Scale {
                        origin.x: card.sourcePos.x + card.source.width / 2
                        origin.y: card.sourcePos.y + card.source.height / 2 + viewLoader.reach
                        xScale: 1 - (1 - PlayerMetrics.pageEnterScale) * Math.pow(1 - viewLoader.entry, 2)
                        yScale: xScale
                    }
                }

                // here and not in the view, so they fall back once it or its layout is gone
                Binding {
                    target: Router
                    property: "viewPaneSingle"
                    value: (viewLoader.item as NowPlayingView)?.singlePane ?? true
                }
                Binding {
                    target: Router
                    property: "viewPaneCovers"
                    value: (viewLoader.item as NowPlayingView)?.panesCover ?? false
                }

                // the cover travelling between the floating player's and the view's while the surface moves
                Loader {
                    id: flight
                    objectName: "flight"
                    anchors.fill: parent
                    active: Theme.animationsEnabled && bottomBar.cover !== null && (body.fullReveal > 0 && body.fullReveal < 1 || body.fullWanted && viewLoader.ready < 1)
                    sourceComponent: CoverFlight {
                        from: bottomBar.cover
                        to: (viewLoader.item as NowPlayingView)?.artItem ?? null
                        progress: body.fullReveal
                        aim: viewLoader.ready
                    }
                }

                // the first-run setup, over everything while it shows and until it has faded
                Loader {
                    id: setupLoader
                    anchors.fill: parent
                    active: (Router.setupDecided && Router.setupOpen) || window.setupReveal > 0
                    opacity: window.setupReveal
                    scale: Router.setupOpen ? PlayerMetrics.pageEnterScale + (1 - PlayerMetrics.pageEnterScale) * window.setupReveal : 1
                    sourceComponent: SetupView {}
                    onLoaded: (item as SetupView)?.forceActiveFocus()
                }

                // a click that opened the view must not reach it before it shows
                MouseArea {
                    anchors.fill: viewLoader
                    visible: body.fullWanted && viewLoader.entry === 0 && viewLoader.status !== Loader.Error
                    hoverEnabled: true
                    acceptedButtons: Qt.AllButtons
                }
            }

            // instead of stale data while the bridge redials; the next link reloads everything
            Item {
                width: parent.width
                height: parent.height - window.topHeight
                visible: !DaemonBridge.connected

                DisconnectedState {
                    anchors.centerIn: parent
                    width: parent.width - PlayerMetrics.pagePadding * 2
                }
            }
        }

        Loader {
            id: inlineSettingsLoader
            anchors.fill: parent
            anchors.topMargin: window.headerOff ? window.topHeight : 0
            active: window.inlineSettingsOpen

            sourceComponent: SettingsView {
                inline: true
                shown: true
                hostControls: windowControls
                onCloseRequested: window.closeSettings()
                onWindowCloseRequested: window.closeRequested()
            }
        }

        // the top strip moves the window where no header does; the handle sits over it
        DWindowDragZone {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            height: window.topHeight
            z: Theme.zHeader
            visible: window.chromeLayout !== "integrated"
            controls: windowControls
            doubleClickMaximizes: !window.closesOnEscape
        }

        DWindowHandle {
            objectName: "windowHandle"
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.top: parent.top
            height: window.topHeight
            z: Theme.zHeader
            visible: window.handleShown
            controls: windowControls
            doubleClickMaximizes: !window.closesOnEscape
            onCloseRequested: window.closeRequested()
        }

        PressWatch {}

        AddToPlaylistDialog {}

        FolderDialog {}

        ImportListsDialog {
            id: importLists
        }

        Connections {
            target: Router

            function onImportListsRequested() {
                importLists.ask();
            }
        }

        DuplicatesDialog {
            z: Theme.zPrompt
        }

        PlaylistSharingDialog {}

        DevicePickerDialog {}

        SleepTimerDialog {}

        SpeedDialog {}

        Snackbar {
            z: Theme.zToast
            bottomInset: {
                if (!DaemonBridge.connected)
                    return 0;
                if (body.fullWanted)
                    return (viewLoader.item as NowPlayingView)?.controlsHeight ?? 0;
                return Router.nowPlayingOpen ? 0 : window.bottomNavHeight + (bottomBar.reach - window.bottomNavHeight) * bottomBar.barReveal;
            }
        }

        TextPromptDialog {
            id: prompt
            z: Theme.zPrompt
        }

        ConfirmDialog {
            id: confirmDialog
            property var callback: null
            z: Theme.zPrompt
            onConfirmed: callback?.()
        }

        DetailsDialog {}

        OnlineNotice {}

        SavePicker {
            id: savePicker
        }

        Connections {
            target: Router
            function onSettingsRequested() {
                navRail.open = false;
            }
            function onSaveFolderRequested(target) {
                savePicker.ask(target);
            }
            function onPromptRequested(title, initial, confirmText, callback, label) {
                prompt.ask(title, initial, confirmText, callback, label);
            }
            function onConfirmRequested(title, text, confirmText, callback) {
                confirmDialog.title = title;
                confirmDialog.supportingText = text;
                confirmDialog.confirmText = confirmText;
                confirmDialog.callback = callback;
                confirmDialog.ask();
            }
        }
    }

    FloatingWindowControls {
        id: windowControls
        targetWindow: window
    }

    Binding {
        target: Router
        property: "windowDragControls"
        value: window.chromeLayout !== "integrated" ? windowControls : null
    }
}
