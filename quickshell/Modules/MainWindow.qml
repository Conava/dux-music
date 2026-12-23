pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Templates as T
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings
import qs.Modules.Setup
import "../Common/EscapeStack.js" as Escape
import "../Common/NavFit.js" as NavFit

DFloatingWindow {
    id: window

    signal closeRequested

    // the bottom bar's slides
    component PanelMotion: NumberAnimation {
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }

    // the side panel moves like the rail widening
    component SideMotion: NumberAnimation {
        duration: Theme.expressiveDurations.large
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasized
    }

    readonly property bool compact: width < PlayerMetrics.compactBreakpoint
    // "rail" | "top" | "bottom"; automatic follows M3: a rail on wide windows, a bar at the bottom on narrow ones
    readonly property string navMode: UiConfig.navStyle === "rail" || UiConfig.navStyle === "auto" && !compact ? "rail" : UiConfig.navStyle === "bar" ? UiConfig.navBarPosition : "bottom"
    readonly property bool railNav: navMode === "rail"
    readonly property bool topNav: navMode === "top"
    readonly property bool bottomNav: navMode === "bottom"
    // what the bar at the window's bottom takes there, 0 without it; the player, the pages and the snackbar stay above
    readonly property real bottomNavHeight: bottomNav ? bottomEntries.implicitHeight : 0

    // The rail stands beside the page, or on a narrow window keeps its narrow place there and opens over the page
    // ("over"), which is never remembered. "" without a rail.
    readonly property string railPlace: !railNav ? "" : compact ? "over" : "beside"
    // railPlace once the rail has moved there; the rail lands there at its width instead of animating a resize
    property string railPlaced: ""
    property bool railMoving: false
    onRailPlaceChanged: {
        railMoving = true;
        railOpen = false;
        railPlaced = railPlace;
        railMoving = false;
    }
    readonly property bool railOver: railPlaced === "over"
    property bool railOpen: false
    readonly property bool labelsChosen: railOver ? railOpen : SettingsData.railExpanded
    // the rail's width beside the page
    readonly property real railWidth: Theme.navigationRailWidth * (labelsChosen && !railOver ? 2 : 1)
    // 0 rail, 1 rail with labels
    property real railMix: labelsChosen ? 1 : 0
    // a pick, or any other way to a page
    readonly property string shownRoute: Router.route
    onShownRouteChanged: railOpen = false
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
    // a rail shows Search and Settings at its bottom, apart from the destinations; the bar keeps them as entries
    readonly property var railEntries: railPart(Router.navEntries)
    readonly property int railIndex: railEntries.indexOf(Router.navEntries[Router.navIndex])
    readonly property var railModel: entriesModel(railEntries)
    // Search as an entry, null while the header has the search field. From the whole list, which the rail's height
    // decides the folding of, so this can't depend on it.
    readonly property var searchEntry: UiConfig.shownNavigation.find(isSearch) ?? null
    readonly property bool searchSelected: searchEntry !== null && Router.navEntries[Router.navIndex]?.key === searchEntry.key
    readonly property var searchModel: entriesModel(searchEntry ? [searchEntry] : [])
    readonly property bool railSearchShown: railNav && searchEntry !== null
    // the room the rail keeps for Search: the entry as high as it gets with labels chosen, and the gap above it
    readonly property real railSearchRoom: railSearchShown ? (UiConfig.railLabels ? labelSearch.labelledHeight : labelSearch.plainHeight) + labelSearch.ringRoom * 2 + Theme.spacingL : 0
    // one Settings entry, whether or not the navigation holds one (it does only with the title bars off)
    readonly property var settingsModel: entriesModel([
        {
            "kind": "settings",
            "target": ""
        }
    ])
    // with title bars off the compositor decorates, or leaves the window to its own means of moving it
    readonly property bool handleShown: chromeLayout === "handle"
    // Hidden has no control to restore a maximized window, nor one to close it: Escape closes
    readonly property bool closesOnEscape: chromeLayout === "hidden"
    // what the header's place at the top holds: the header, the handle's strip, or just the inset
    readonly property real topHeight: !headerOff ? header.height : handleShown ? Theme.windowInset * 2 + Theme.bottomSheetHandleHeight : Theme.windowInset
    // the bottom bar is the floating pill over the content pane, which then reaches the window's bottom
    readonly property bool floatingBar: UiConfig.floatingLook
    // the card bar opens the side panel itself, but has no such buttons compact and isn't there with nothing playing
    readonly property bool barOpensPanes: !floatingBar && !compact && bottomBar.placed && UiConfig.sideViews.length === UiConfig.panes.length
    // a bottom sheet of this window covers the floating player's place; the player steps aside for it
    readonly property bool sheetOpen: Router.sheets.some(sheet => sheet.hostWindow === window.contentItem.Window.window)
    readonly property var navModel: entriesModel(Router.navEntries)
    // both lists the navigation can show, whichever does; their sizes decide
    readonly property var fullModel: entriesModel(UiConfig.shownNavigation)
    readonly property var foldedModel: entriesModel(Router.foldedEntries)
    readonly property bool navFolded: topNav ? topEntries.fit.folded : bottomNav ? bottomEntries.fit.folded : labelRail.fit.folded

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

    function isSearch(entry) {
        return entry.kind === "page" && entry.target === "search";
    }

    function railPart(entries) {
        return entries.filter(e => e.kind !== "settings" && !isSearch(e));
    }

    function entriesModel(entries) {
        return entries.map(e => ({
                    "text": UiConfig.entryLabel(e),
                    "icon": UiConfig.entryIcon(e),
                    "brand": UiConfig.entryBrand(e),
                    "action": e.kind === "settings"
                }));
    }

    // the arrows leave the pages for Search and come back from it, on the first or last page
    function focusSearchRail() {
        Router.openEntry(searchEntry);
        labelSearch.forceActiveFocus();
    }

    function focusPagesRail(direction) {
        const entry = railEntries[direction < 0 ? railEntries.length - 1 : 0];
        if (!entry)
            return;
        Router.openEntry(entry);
        labelRail.forceActiveFocus();
    }

    // the wide rail's Settings entry stands in for the button once the rail leaves its narrow width; the keyboard
    // focus goes along
    property bool settingsEntryShown: railMix > 0
    function swapSettings() {
        const entry = railMix > 0;
        if (entry === settingsEntryShown)
            return;
        const focused = (entry ? railSettings : labelSettings).activeFocus;
        settingsEntryShown = entry;
        if (focused)
            (entry ? labelSettings : railSettings).forceActiveFocus();
    }
    onRailMixChanged: swapSettings()

    // while a bar shows, this only remembers the rail's labels
    function toggleRailLabels() {
        if (railOver)
            railOpen = !railOpen;
        else
            SettingsData.railExpanded = !SettingsData.railExpanded;
    }

    Behavior on appReveal {
        enabled: Theme.animationsEnabled && window.revealArmed
        PanelMotion {}
    }

    Behavior on setupReveal {
        enabled: Theme.animationsEnabled && window.revealArmed
        NumberAnimation {
            duration: Router.setupOpen ? Theme.expressiveDurations.normal : Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Router.setupOpen ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
        }
    }

    // on the way to the wide rail the labels under the icons fade out first; the edge then uncovers the labels beside them
    Behavior on railMix {
        enabled: Theme.animationsEnabled && window.railNav && !window.railMoving
        SequentialAnimation {
            PauseAnimation {
                duration: window.labelsChosen ? Theme.expressiveDurations.expressiveFastEffects : 0
            }
            NumberAnimation {
                duration: Theme.expressiveDurations.large
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasized
            }
        }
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
    surfaceColor: Theme.withAlpha(Theme.blend(Theme.hostRecessSurface, ArtColors.surface, body.fullReveal), Theme.floatingWindowTransparency)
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

        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        Component.onCompleted: forceActiveFocus()

        Shortcut {
            sequence: UiConfig.shortcut("searchPage")
            enabled: Router.pageSearch !== null && window.appShown && !window.inlineSettingsOpen
            onActivated: Router.pageSearch.forceActiveFocus()
        }

        Shortcut {
            sequence: UiConfig.shortcut("searchAll")
            enabled: window.appShown && !window.inlineSettingsOpen
            onActivated: Router.searchEverything()
        }

        Shortcut {
            sequences: [StandardKey.Preferences, "Ctrl+,"]
            onActivated: Router.openSettings("")
        }

        Shortcut {
            sequence: "Ctrl+Space"
            enabled: window.appShown
            onActivated: PlayerService.toggle()
        }

        // a dialog, sheet or volume panel is open in this window: it owns the keys and the mouse buttons
        readonly property bool dialogOpen: window.railOpen || Escape.top(Router.escapeLayers, l => (l.handlesKey || (l.owner as VolumePanel) !== null) && l.owner.visible && l.owner.Window.window === focusScope.Window.window) !== null

        // Player keys: a Shortcut fires before the focused item, so `enabled` is what leaves a key to a field or to a control reached by Tab
        readonly property Item keyItem: Window.activeFocusItem
        // the keyboard went on to the page behind the opened rail
        onKeyItemChanged: {
            if (window.railOpen && main.holds(keyItem))
                window.railOpen = false;
        }
        readonly property bool typing: (keyItem as TextInput) !== null || (keyItem as TextEdit) !== null
        readonly property bool onSlider: keyItem?.Accessible.role === Accessible.Slider
        // Tab gives a control visualFocus and a click doesn't; items that aren't Controls only take focus from Tab
        readonly property bool keyboardHeld: (keyItem as T.Control)?.visualFocus ?? keyItem?.activeFocusOnTab ?? false
        readonly property bool playerKeys: !dialogOpen && !typing && window.appShown
        readonly property bool plainKeys: playerKeys && (onSlider || !keyboardHeld)
        readonly property bool arrowKeys: plainKeys && !onSlider
        // Hyprland leaves the keyboard here under an open dropdown, so every Shortcut would beat its popup. Its trigger holds the focus.
        readonly property bool dropdownOpen: (keyItem?.parent as DDropdown)?.menuOpen ?? false
        Keys.onShortcutOverride: event => event.accepted = dropdownOpen
        readonly property bool canSeek: PlayerService.seekable && PlayerService.duration > 0

        Shortcut {
            sequence: "Space"
            enabled: focusScope.plainKeys
            autoRepeat: false
            onActivated: PlayerService.toggle()
        }

        // left is back in right-to-left layouts too, as on the seekbar
        Shortcut {
            sequence: "Left"
            enabled: focusScope.arrowKeys && focusScope.canSeek
            onActivated: PlayerService.seek(PlayerService.livePosition() - 5)
        }

        Shortcut {
            sequence: "Right"
            enabled: focusScope.arrowKeys && focusScope.canSeek
            // the end itself would skip the track, as on the seekbar
            onActivated: PlayerService.seek(Math.max(PlayerService.livePosition(), Math.min(PlayerService.livePosition() + 5, PlayerService.duration * 0.99)))
        }

        Shortcut {
            sequence: "Ctrl+Left"
            enabled: focusScope.playerKeys
            onActivated: PlayerService.previous()
        }

        Shortcut {
            sequence: "Ctrl+Right"
            enabled: focusScope.playerKeys
            onActivated: PlayerService.next()
        }

        // with no track the view would hide the page over nothing
        Shortcut {
            sequence: "F"
            enabled: focusScope.plainKeys && (Router.nowPlayingOpen || PlayerService.current !== null)
            autoRepeat: false
            onActivated: Router.nowPlayingOpen ? Router.nowPlayingOpen = false : Router.openNowPlaying("")
        }

        // the only Escape shortcut: it closes whatever was opened or focused last (EscapeLayer), and with nothing
        // left to close, the window in the hidden layout
        Shortcut {
            readonly property var layer: Escape.top(Router.escapeLayers, l => l.owner.visible && l.owner.Window.window === focusScope.Window.window)
            readonly property bool closing: layer === null && window.closesOnEscape && window.appShown && !focusScope.typing && !focusScope.dialogOpen && !focusScope.dropdownOpen
            sequence: "Escape"
            enabled: layer !== null && !layer.handlesKey || closing
            onActivated: layer !== null ? layer.escaped() : window.closeRequested()
        }

        readonly property EscapeLayer _viewLayer: EscapeLayer {
            owner: focusScope
            active: Router.nowPlayingOpen && window.appShown
            onEscaped: Router.escapeNowPlaying()
        }

        readonly property EscapeLayer _railLayer: EscapeLayer {
            owner: labelRail
            active: window.railOpen
            onEscaped: window.railOpen = false
        }

        Shortcut {
            sequences: ["Alt+Left", "Back"]
            enabled: window.appShown && !focusScope.dialogOpen && (Router.canGoBack || Router.nowPlayingOpen)
            onActivated: Router.back()
        }

        Shortcut {
            sequences: ["Alt+Right", "Forward"]
            enabled: window.appShown && !focusScope.dialogOpen && Router.canGoForward
            onActivated: Router.forward()
        }

        TapHandler {
            // a thumb press is held and shoves the mouse; act on release like browsers do
            acceptedButtons: Qt.BackButton | Qt.ForwardButton
            gesturePolicy: TapHandler.ReleaseWithinBounds
            longPressThreshold: 0
            enabled: window.appShown && !focusScope.dialogOpen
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
                if (text === "" || window.searchRoute)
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
                        objectName: "headerPanel"
                        visible: window.appShown && UiConfig.sideViews.length > 0 && !window.barOpensPanes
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
                        window.railOpen = false;
                        (viewLoader.item as NowPlayingView)?.forceActiveFocus();
                    } else if (sideHost.covering)
                        (panelLoader.item as SidePanel)?.takeFocus();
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

                    // the menu button stays put on the rail's centre line, with the destinations' icons below it
                    Column {
                        id: railTop
                        visible: window.railNav
                        x: I18n.isRtl ? parent.width - width : 0
                        width: labelRail.implicitWidth
                        height: window.railNav ? implicitHeight + Theme.spacingM : 0
                        z: 2

                        DIconButton {
                            id: railMenu
                            objectName: "railMenu"
                            readonly property real start: (Theme.navigationRailWidth - width) / 2
                            x: I18n.isRtl ? railTop.width - start - width : start
                            iconName: window.labelsChosen ? "menu_open" : "menu"
                            iconColor: Theme.hostTextVariant
                            rotation: I18n.isRtl ? 180 : 0
                            Accessible.role: Accessible.Button
                            Accessible.name: I18n.tr("Show labels", "rail menu button")
                            Accessible.checkable: true
                            Accessible.checked: window.labelsChosen
                            onClicked: window.toggleRailLabels()
                        }
                    }

                    DExpandedRail {
                        id: labelRail
                        objectName: "railDestinations"
                        z: 2
                        // the height once a sliding player has its place
                        readonly property var fit: NavFit.rail(window.railPart(UiConfig.shownNavigation), window.railPart(Router.foldedEntries), UiConfig.railLabels, contentPane.pageHeight - railTop.height - labelSettings.height - window.railSearchRoom, {
                            "entry": plainHeight,
                            "labelled": labelledHeight,
                            "spacing": entrySpacing,
                            "ends": ringRoom * 2
                        })
                        collapsedLabels: fit.labels
                        visible: window.railNav
                        anchors.left: parent.left
                        anchors.top: railTop.bottom
                        anchors.bottom: labelSearch.top
                        anchors.bottomMargin: window.railSearchShown ? Theme.spacingL : 0
                        width: implicitWidth
                        mutedColor: Theme.hostTextVariant
                        selectedLabelColor: Theme.hostSelectedText
                        expansion: window.railMix
                        expanded: window.labelsChosen
                        model: window.railModel
                        currentIndex: window.railIndex
                        // the arrows go on to Search past the last page, which then no longer wraps
                        wrapping: !window.railSearchShown
                        onEdged: direction => window.focusSearchRail()
                        onActivated: index => {
                            window.railOpen = false;
                            Router.openEntry(window.railEntries[index]);
                        }
                    }

                    // Search stands above Settings, apart from the pages; it comes and goes without moving them
                    DExpandedRail {
                        id: labelSearch
                        objectName: "railSearchEntry"
                        z: 2
                        visible: window.railSearchShown
                        anchors.left: parent.left
                        anchors.bottom: labelSettings.top
                        width: implicitWidth
                        height: window.railSearchShown ? (collapsedLabels ? labelledHeight : plainHeight) + ringRoom * 2 : 0
                        collapsedLabels: labelRail.fit.labels
                        mutedColor: Theme.hostTextVariant
                        selectedLabelColor: Theme.hostSelectedText
                        expansion: window.railMix
                        expanded: window.labelsChosen
                        model: window.searchModel
                        currentIndex: window.searchSelected ? 0 : -1
                        wrapping: false
                        onEdged: direction => window.focusPagesRail(direction)
                        onActivated: {
                            window.railOpen = false;
                            Router.openEntry(window.searchEntry);
                        }
                    }

                    // Settings apart from the pages; it opens its own window, so it never shows as selected. The button
                    // stands in for the narrow rail and swaps with the entry while the rail is wider, on the same spot.
                    DExpandedRail {
                        id: labelSettings
                        objectName: "railSettingsEntry"
                        z: 2
                        visible: window.railNav && window.settingsEntryShown
                        Accessible.role: Accessible.Button
                        Accessible.name: railSettings.tooltipText
                        anchors.left: parent.left
                        anchors.bottom: window.floatingBar ? parent.bottom : bottomBar.top
                        anchors.bottomMargin: Theme.windowInset
                        width: implicitWidth
                        height: Theme.navigationHeight + ringRoom * 2
                        collapsedLabels: false
                        mutedColor: Theme.hostTextVariant
                        selectedLabelColor: Theme.hostSelectedText
                        expansion: window.railMix
                        expanded: window.labelsChosen
                        model: window.settingsModel
                        onActivated: Router.openSettings("")
                    }

                    // a one-entry rail can't be activated from the keyboard while nothing is selected
                    DIconButton {
                        id: railSettings
                        objectName: "railSettings"
                        z: 2
                        readonly property real start: (Theme.navigationRailWidth - width) / 2
                        visible: window.railNav && !window.settingsEntryShown
                        x: I18n.isRtl ? parent.width - start - width : start
                        Accessible.role: Accessible.Button
                        Accessible.name: tooltipText
                        anchors.verticalCenter: labelSettings.verticalCenter
                        iconName: "settings"
                        iconColor: Theme.hostTextVariant
                        tooltipText: I18n.tr("Settings", "the settings window")
                        tooltipSide: I18n.isRtl ? "left" : "right"
                        onClicked: Router.openSettings("")
                    }

                    Item {
                        id: main
                        // the width once the rail has its final width
                        readonly property real finalWidth: pages.width - (window.railNav ? window.railWidth : Theme.windowInset) - Theme.windowInset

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
                        anchors.leftMargin: !window.railNav ? Theme.windowInset : window.railOver ? window.railWidth : labelRail.width
                        anchors.rightMargin: Theme.windowInset
                        anchors.bottomMargin: Theme.windowInset + (window.floatingBar ? window.bottomNavHeight : 0)

                        Rectangle {
                            id: contentPane
                            anchors.left: parent.left
                            anchors.right: parent.right
                            // grows with the side panel, so the gap doesn't jump as it slides in
                            anchors.rightMargin: (sideHost.width + Theme.windowInset * sideHost.reveal) * (1 - sideHost.overlayMix)
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            radius: PlayerMetrics.paneRadius
                            color: SettingsMetrics.paneColor
                            clip: true
                            objectName: "pagePane"

                            // Home, library pages and the browse pages (albums, artists, tracks, playlists, favorites, custom pages, …)
                            // stay built while hidden, the last keptMax of them, so going back to one only shows it; other pages are
                            // rebuilt on each visit. A page built ahead is asynchronous, so the window keeps drawing while it builds.
                            readonly property int keptMax: 8
                            // route -> its kept Loader, and the kept routes from the least recently shown on
                            property var kept: ({})
                            property var keptOrder: []
                            // the other pages' Loader source and the id it was built for, "" for a page without one
                            property string transientSource: ""
                            property string transientId: ""
                            // the transient pages that take the route's id
                            readonly property var idPages: ["AlbumPage.qml", "ArtistPage.qml", "PlaylistPage.qml", "ArtistSongsPage.qml", "ArtistReleasesPage.qml", "ServiceShelfPage.qml", "ExplorePage.qml"]
                            // the loader for the route, the one showing and the one entering
                            property Loader wanted: null
                            property Loader shown: null
                            property Loader entering: null
                            property string enteredRoute: ""
                            // how many page enter animations ran, for the headless checks
                            property int enterCount: 0
                            // Back and Forward settle in from slightly larger, a new visit from slightly smaller
                            property real enterScale: PlayerMetrics.pageEnterScale
                            // the page follows the pane's width while the rail or the side panel moves; finalWidth is where it lands
                            readonly property real finalWidth: Math.max(0, main.finalWidth - (sideHost.overlay || !sideHost.shown ? 0 : sideHost.dockedFull + Theme.windowInset))
                            readonly property real pageWidth: Math.max(0, width)
                            readonly property real pageHeight: Math.max(0, pages.height - Theme.windowInset - (bottomBar.shown && !window.floatingBar ? bottomBar.reach : window.bottomNavHeight))
                            readonly property string route: Router.route
                            readonly property bool switching: Router.switching
                            readonly property bool appBuilt: window.appBuilt
                            onAppBuiltChanged: follow()
                            onRouteChanged: {
                                if (!Router.switching)
                                    follow();
                            }
                            onSwitchingChanged: {
                                if (!Router.switching)
                                    follow();
                            }
                            Component.onCompleted: follow()

                            function sourceOf(page: string): string {
                                switch (page) {
                                case "home":
                                    return "HomePage.qml";
                                case "library":
                                    return "LibraryHomePage.qml";
                                case "album":
                                    return "AlbumPage.qml";
                                case "artist":
                                    return "ArtistPage.qml";
                                case "playlist":
                                    return "PlaylistPage.qml";
                                case "search":
                                    return "SearchPage.qml";
                                case "history":
                                    return "HistoryPage.qml";
                                case "stats":
                                    return "StatisticsPage.qml";
                                case "explore":
                                    return "ExplorePage.qml";
                                case "catalogSearch":
                                    return "CatalogSearchPage.qml";
                                case "artistSongs":
                                    return "ArtistSongsPage.qml";
                                case "artistReleases":
                                    return "ArtistReleasesPage.qml";
                                case "serviceShelf":
                                    return "ServiceShelfPage.qml";
                                }
                                return "BrowsePage.qml";
                            }

                            // the loader for the route, built or found
                            function follow() {
                                wanted = null;
                                // no page is built while the setup stands in for the app, until its last step
                                if (!window.appBuilt)
                                    return;
                                const page = Router.page;
                                const source = sourceOf(page);
                                if (keeps(source)) {
                                    const route = Router.route;
                                    // a page still building ahead is replaced by one built whole in this frame, so the click
                                    // never shows the old page; the page itself opens on the click, with one enter
                                    if (kept[route]?.status === Loader.Loading) {
                                        kept[route].destroy();
                                        delete kept[route];
                                    }
                                    const loader = (kept[route] as Loader) ?? build(route, page, Router.itemId, source, false);
                                    keptOrder = keptOrder.filter(r => r !== route).concat([route]);
                                    wanted = loader;
                                    evict();
                                } else {
                                    showTransient(source);
                                    wanted = pageLoader;
                                }
                                settle();
                            }

                            // A page with an id gets it at creation: bound to Router.itemId, the page being replaced would load
                            // the next route's id as its own kind while the route changes, before this runs.
                            function showTransient(source: string): void {
                                const id = idPages.indexOf(source) >= 0 ? Router.itemId : "";
                                if (source === transientSource && id === transientId && pageLoader.item)
                                    return;
                                transientSource = source;
                                transientId = id;
                                // setSource keeps the item when the source is the same
                                pageLoader.source = "";
                                pageLoader.setSource(source, id === "" ? {} : {
                                    "itemId": id
                                });
                            }

                            function keeps(source: string): bool {
                                return source === "HomePage.qml" || source === "LibraryHomePage.qml" || source === "BrowsePage.qml";
                            }

                            function build(route: string, page: string, itemId: string, source: string, async: bool): Loader {
                                const loader = keptPage.createObject(contentPane, {
                                    "route": route,
                                    "asynchronous": async,
                                    "width": pageWidth,
                                    "height": pageHeight
                                }) as Loader;
                                loader.setSource(source, source === "HomePage.qml" ? {} : {
                                    "page": page,
                                    "itemId": itemId
                                });
                                kept[route] = loader;
                                return loader;
                            }

                            // the navigation entries' pages are built ahead, one at a time once the window shows a page, so a first
                            // visit only shows its page too
                            readonly property var navEntries: Router.navEntries
                            onNavEntriesChanged: prebuildTimer.restart()
                            function prebuild() {
                                if (!window.appShown || !shown || !CatalogService.librariesLoaded || Object.keys(kept).some(r => kept[r].status === Loader.Loading))
                                    return;
                                for (const entry of navEntries) {
                                    const to = UiConfig.entryRoute(entry);
                                    const route = to.page + "/" + to.itemId;
                                    const source = sourceOf(to.page);
                                    if (!keeps(source) || kept[route])
                                        continue;
                                    if (keptOrder.length >= keptMax)
                                        return;
                                    build(route, to.page, to.itemId, source, true);
                                    // the first to go when a visited page needs the room
                                    keptOrder = [route].concat(keptOrder);
                                    return;
                                }
                            }

                            Timer {
                                id: prebuildTimer
                                interval: PlayerMetrics.prebuildDelay
                                running: window.appShown && contentPane.shown !== null && CatalogService.librariesLoaded
                                onTriggered: contentPane.prebuild()
                            }

                            // drops the least recently shown kept pages beyond keptMax, never one in use
                            function evict() {
                                const busy = [wanted, shown];
                                let order = keptOrder;
                                while (order.length > keptMax) {
                                    const route = order.find(r => busy.indexOf(kept[r]) < 0);
                                    if (route === undefined)
                                        break;
                                    kept[route].destroy();
                                    delete kept[route];
                                    order = order.filter(r => r !== route);
                                }
                                keptOrder = order;
                            }

                            // shows the wanted page once it is built and starts its enter; a kept page left fades out under it
                            function settle() {
                                const loader = wanted;
                                if (!loader || loader.status !== Loader.Ready || enteredRoute === Router.route)
                                    return;
                                const first = enteredRoute === "";
                                enteredRoute = Router.route;
                                const previous = shown;
                                shown = loader;
                                const animate = !first && Theme.animationsEnabled;
                                if (previous && previous !== loader) {
                                    if (previous === pageLoader) {
                                        transientSource = "";
                                        transientId = "";
                                        pageLoader.source = "";
                                    } else if (animate) {
                                        if (entering === previous) {
                                            pageEnter.stop();
                                            previous.scale = 1;
                                        }
                                        // the old page goes in the frame the new one starts, so their texts never share a frame
                                        previous.opacity = 1;
                                    }
                                }
                                if (!animate)
                                    return;
                                if (entering && entering !== loader) {
                                    entering.opacity = 1;
                                    entering.scale = 1;
                                }
                                entering = loader;
                                enterScale = Router.historyStep ? PlayerMetrics.pageBackScale : PlayerMetrics.pageEnterScale;
                                enterCount++;
                                pageEnter.restart();
                            }

                            Component {
                                id: keptPage

                                Loader {
                                    id: keptLoader
                                    required property string route
                                    // PageScroll finds a kept page and its route by it
                                    objectName: "kept:" + route
                                    visible: contentPane.shown === keptLoader
                                    enabled: contentPane.shown === keptLoader
                                    anchors.left: parent?.left
                                    anchors.top: parent?.top
                                    onStatusChanged: {
                                        contentPane.settle();
                                        if (status === Loader.Ready)
                                            Qt.callLater(contentPane.prebuild);
                                    }

                                    // a hidden page still lays out on every resize, which stalls a docking panel on any page
                                    Binding on width {
                                        when: keptLoader.visible
                                        value: contentPane.pageWidth
                                        restoreMode: Binding.RestoreNone
                                    }
                                    Binding on height {
                                        when: keptLoader.visible
                                        value: contentPane.pageHeight
                                        restoreMode: Binding.RestoreNone
                                    }
                                }
                            }

                            Loader {
                                id: pageLoader
                                anchors.left: parent.left
                                anchors.top: parent.top
                                width: contentPane.pageWidth
                                height: contentPane.pageHeight
                                onStatusChanged: contentPane.settle()
                            }

                            SequentialAnimation {
                                id: pageEnter
                                PropertyAction {
                                    target: contentPane.entering
                                    property: "opacity"
                                    value: 0
                                }
                                PropertyAction {
                                    target: contentPane.entering
                                    property: "scale"
                                    value: contentPane.enterScale
                                }
                                ParallelAnimation {
                                    NumberAnimation {
                                        target: contentPane.entering
                                        property: "opacity"
                                        from: 0
                                        to: 1
                                        duration: Theme.expressiveDurations.normal
                                        easing.type: Easing.BezierSpline
                                        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
                                    }
                                    NumberAnimation {
                                        target: contentPane.entering
                                        property: "scale"
                                        from: contentPane.enterScale
                                        to: 1
                                        duration: Theme.expressiveDurations.normal
                                        easing.type: Easing.BezierSpline
                                        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
                                    }
                                }
                            }
                        }

                        Rectangle {
                            anchors.fill: parent
                            visible: sideHost.overlayMix > 0 && sideHost.reveal > 0
                            radius: PlayerMetrics.paneRadius
                            color: Theme.scrimColor
                            opacity: Theme.scrimAlpha * sideHost.reveal * sideHost.overlayMix

                            MouseArea {
                                anchors.fill: parent
                                enabled: sideHost.overlay
                                onClicked: Router.panel = ""
                            }
                        }

                        Rectangle {
                            id: sideHost
                            anchors.right: parent.right
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            // covering the page, it ends above the pill
                            anchors.bottomMargin: Router.pageEndInset * overlayMix
                            // a compact window has no room beside the page, so the panel covers it
                            readonly property bool overlay: window.compact
                            readonly property bool covering: overlay && Router.panel !== ""
                            readonly property Component wanted: !window.appShown ? null : Router.panel !== "" ? panelComponent : null
                            // keeps the outgoing panel on screen while the host closes
                            property Component held: null
                            readonly property Component content: wanted ?? held
                            readonly property real dockedFull: PlayerMetrics.queueWidth
                            // the content's width, apart from reveal: the panel slides in instead of reflowing as it grows
                            readonly property real fullWidth: dockedFull + (coverWidth - dockedFull) * overlayMix
                            readonly property bool shown: wanted !== null
                            // animated instead of the width, so resizing the window doesn't make the panel trail behind
                            property real reveal: shown && panelLoader.status === Loader.Ready ? 1 : 0
                            // animated instead of the width for the same reason
                            property real overlayMix: overlay ? 1 : 0
                            // capped at the widest compact one, so widening settles beside the page without first growing
                            readonly property real coverWidth: Math.min(parent.width, compactMax) - PlayerMetrics.compactPanelPeek
                            // this area's width in a window at the compact breakpoint, where the rail is narrow or gives way to a bar
                            readonly property real compactMax: PlayerMetrics.compactBreakpoint - window.width + main.finalWidth + (window.railNav ? window.railWidth - (UiConfig.navStyle === "auto" ? Theme.windowInset : Theme.navigationRailWidth) : 0)
                            property Item returnFocus: null

                            width: (dockedFull + (coverWidth - dockedFull) * overlayMix) * reveal
                            visible: shown || reveal > 0
                            opacity: body.sourceFade
                            radius: PlayerMetrics.paneRadius
                            color: SettingsMetrics.paneColor
                            clip: true

                            onWantedChanged: {
                                if (wanted)
                                    held = wanted;
                            }

                            onCoveringChanged: {
                                if (covering) {
                                    returnFocus = Window.activeFocusItem;
                                    // turning compact shows the panel's switcher in the same turn
                                    Qt.callLater(sideHost.focusPanel);
                                } else if (Router.panel !== "") {
                                    // widened: that hides the header's panel button in the same turn
                                    Qt.callLater(sideHost.keepFocus);
                                } else if (returnFocus) {
                                    // at once: a page field focused right after closing keeps the focus
                                    returnFocus.forceActiveFocus();
                                    returnFocus = null;
                                }
                            }

                            function focusPanel() {
                                if (covering)
                                    (panelLoader.item as SidePanel)?.takeFocus();
                            }

                            function keepFocus() {
                                if (covering)
                                    return;
                                if (returnFocus?.visible)
                                    returnFocus.forceActiveFocus();
                                else
                                    (panelLoader.item as SidePanel)?.takeFocus();
                                returnFocus = null;
                            }

                            readonly property EscapeLayer _escapeLayer: EscapeLayer {
                                owner: sideHost
                                active: sideHost.covering
                                onEscaped: Router.panel = ""
                            }

                            Behavior on reveal {
                                enabled: Theme.animationsEnabled
                                SideMotion {}
                            }

                            Behavior on overlayMix {
                                enabled: Theme.animationsEnabled && sideHost.reveal > 0
                                SideMotion {}
                            }

                            Loader {
                                id: panelLoader
                                // built off the main thread while closed (reveal waits for it)
                                asynchronous: sideHost.reveal === 0
                                anchors.left: parent.left
                                anchors.top: parent.top
                                height: sideHost.height
                                width: sideHost.fullWidth
                                active: sideHost.shown || sideHost.reveal > 0
                                sourceComponent: sideHost.content
                                onLoaded: {
                                    if (sideHost.covering)
                                        (item as SidePanel)?.takeFocus();
                                }
                            }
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

                    // the narrow window's rail opened over the page: what it covers, then the surface it stands on
                    Rectangle {
                        objectName: "railScrim"
                        anchors.fill: main
                        z: 1
                        visible: window.railOver && window.railMix > 0
                        radius: PlayerMetrics.paneRadius
                        color: Theme.scrimColor
                        opacity: Theme.scrimAlpha * window.railMix

                        MouseArea {
                            anchors.fill: parent
                            enabled: window.railOpen
                            hoverEnabled: true
                            onClicked: window.railOpen = false
                            onWheel: wheel => wheel.accepted = true
                        }
                    }

                    Rectangle {
                        objectName: "railSurface"
                        anchors.left: parent.left
                        anchors.top: parent.top
                        // an edge above the menu button, over the header's free end
                        anchors.topMargin: -Theme.windowInset
                        anchors.bottom: main.bottom
                        anchors.bottomMargin: -Theme.windowInset
                        z: 1
                        width: labelRail.width
                        visible: window.railOver && window.railMix > 0
                        topLeftRadius: I18n.isRtl ? PlayerMetrics.paneRadius : 0
                        bottomLeftRadius: topLeftRadius
                        topRightRadius: I18n.isRtl ? 0 : PlayerMetrics.paneRadius
                        bottomRightRadius: topRightRadius
                        color: Theme.hostChipSurface
                        opacity: Math.min(1, window.railMix / PlayerMetrics.railSurfaceShare)

                        // the page under it gets no clicks, hovers or wheel turns
                        MouseArea {
                            anchors.fill: parent
                            hoverEnabled: true
                            onWheel: wheel => wheel.accepted = true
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
                    color: Theme.blend(from, Theme.withAlpha(ArtColors.surface, from.a), body.fullReveal)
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

                Column {
                    anchors.centerIn: parent
                    width: parent.width - PlayerMetrics.pagePadding * 2
                    spacing: Theme.spacingS

                    DIcon {
                        anchors.horizontalCenter: parent.horizontalCenter
                        name: "link_off"
                        size: Theme.iconSizeLarge
                        color: Theme.hostTextVariant
                    }

                    StyledText {
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        text: I18n.tr("Not connected to the player", "main window state when the daemon is unreachable")
                        font.pixelSize: Theme.fontSizeLarge
                        color: Theme.surfaceText
                    }

                    StyledText {
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        text: I18n.tr("Trying again…", "main window state when the daemon is unreachable")
                        color: Theme.hostTextVariant
                    }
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

        AddToPlaylistDialog {}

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

        SavePicker {
            id: savePicker
        }

        Connections {
            target: Router
            function onSettingsRequested() {
                window.railOpen = false;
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

    Component {
        id: panelComponent
        SidePanel {
            objectName: "sidePanel"
            switchable: !window.barOpensPanes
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
