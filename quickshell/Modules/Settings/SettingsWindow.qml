pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "SettingsSearch.js" as SettingsSearch
import "SettingsSearchIndex.js" as SettingsSearchIndex
import "../../Common/EscapeStack.js" as Escape

DFloatingWindow {
    id: window

    property string currentPage: "libraries"
    // false while the window opens, so what is there lands at once
    property bool settled: false
    // the sidebar item the selection indicator sits on
    property Item navActive: null
    property bool menuVisible: false
    readonly property bool isCompactMode: width < SettingsMetrics.compactBreakpoint
    readonly property bool titleBarsOff: !StyleSource.windowTitleBars
    // KWin draws its own bar, so no handle there
    readonly property bool handleShown: titleBarsOff && DC.Compositor.desktop !== "kde"
    // narrow window without a header: the page itself returns to the section list
    readonly property bool listBack: titleBarsOff && isCompactMode && subTitle === ""

    readonly property var tabs: SettingsTabs.tabs
    readonly property var tabGroups: tabs.reduce((all, t) => {
        if (all.length <= t.group)
            all.push([]);
        all[t.group].push(t);
        return all;
    }, [])
    readonly property var currentTab: tabOf(currentPage)
    // the sub-page to show, e.g. "bar" for "nowplaying/bar" (the bar's editor)
    property string pendingSubPage: ""

    // a view that appears fades in and rises
    component Enter: ParallelAnimation {
        id: enter
        required property Item target
        required property Translate lift

        NumberAnimation {
            target: enter.target
            property: "opacity"
            from: 0
            to: 1
            duration: Theme.expressiveDurations.normal
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
        }

        NumberAnimation {
            target: enter.lift
            property: "y"
            from: PlayerMetrics.listRise
            to: 0
            duration: Theme.expressiveDurations.normal
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
        }
    }

    function trackActive(item) {
        if (item.lit)
            navActive = item;
    }

    function enterOf(animation) {
        if (settled && Theme.animationsEnabled)
            animation.restart();
    }

    // page: "" (as it was), a tab id, or "<tab>/<sub-page>"
    function open(page) {
        if (page) {
            const slash = page.indexOf("/");
            showPage(slash < 0 ? page : page.slice(0, slash), slash < 0 ? "" : page.slice(slash + 1));
            menuVisible = false;
        }
        visible = true;
        if (!isCompactMode)
            searchField.forceActiveFocus();
    }

    // entry: a settings search entry; its page shows with the row revealed and highlighted
    function openAt(entry) {
        open("");
        openSearchResult(entry);
    }

    function focusSearch() {
        if (isCompactMode)
            menuVisible = true;
        searchField.forceActiveFocus();
    }

    function showPage(id, sub) {
        pendingSubPage = sub;
        revealHidden = false;
        if (currentPage === id)
            applySubPage();
        currentPage = id;
    }

    // M3 search bar height
    readonly property real searchBarHeight: Theme.buttonHeightM
    // how often a search result's page is checked for its row while the page lays out, and for how long
    readonly property int revealPollInterval: 50
    readonly property int revealMaxTries: 20
    readonly property int searchHighlightDuration: 2500

    readonly property bool searching: searchField.text.trim() !== ""
    readonly property var searchEntries: SettingsSearch.merge(tabs.map(t => ({
                "page": t.id,
                "title": t.label,
                "text": t.hint,
                "isPage": true
            })).concat(SettingsSearchIndex.entries.map(e => ({
                "page": e.page,
                "pageLabel": tabLabel(e.page),
                "title": translated(e.title),
                "section": e.section ? translated(e.section) : "",
                "text": (e.text ?? []).map(translated).join(" "),
                "keywords": e.keywords ?? ""
            }))), liveEntries)
    readonly property var searchResults: searching ? SettingsSearch.search(searchEntries, searchField.text) : []
    readonly property string unavailableNote: I18n.tr("This setting isn't available in the current setup.", "settings search: the picked setting is hidden by other settings or missing hardware or software")
    property int searchSelected: 0
    property string revealTitle: ""
    property int revealTries: 0
    property real revealLastY: -1
    property SettingsRow highlightedRow: null
    // the picked result's row exists but the current setup hides it
    property bool revealHidden: false
    property string revealReason: ""

    // The search reads each page once per window session from an unseen copy, its sub-views too: the rows built
    // from lists, and which rows the setup hides and why. About is left to the index, as loading it checks the
    // installed programs. A page whose list changes is read again at the next search.
    property var liveEntries: []
    property var probeQueue: []
    property var probeStale: []
    property string probePage: ""
    property bool probed: false

    function startProbe() {
        const pages = probed ? probeStale : tabs.map(t => t.id).filter(id => id !== "about");
        probed = true;
        probeStale = [];
        probeQueue = probeQueue.concat(pages.filter(p => probeQueue.indexOf(p) < 0));
        if (probePage === "")
            probeNext();
    }

    function probeNext() {
        probePage = probeQueue[0] ?? "";
        probeQueue = probeQueue.slice(1);
    }

    function markStale(page) {
        if (probed && probeStale.indexOf(page) < 0)
            probeStale = probeStale.concat([page]);
    }

    function resetProbe() {
        probed = false;
        probeQueue = [];
        probeStale = [];
        probePage = "";
        liveEntries = [];
    }

    function recordProbe(page) {
        const id = probePage;
        const views = [""].concat(page.subViews ?? []);
        let rows = [];
        for (let i = 0; i < views.length; i++) {
            page.openSubView?.(views[i], true);
            rows = rows.concat(probeRows(page, views[i]));
        }
        liveEntries = liveEntries.filter(e => e.page !== id).concat(rows.map(r => Object.assign(r, {
                "page": id,
                "pageLabel": tabLabel(id)
            })));
    }

    // rows and cards with a title; a hidden one takes the reason of its outermost hidden container that has one
    function probeRows(item, view) {
        const rows = [];
        const walk = (it, section, reason) => {
            if (!reason && !it.visible && it.unavailableReason)
                reason = it.unavailableReason;
            const row = it.isSettingsRow === true || it.isSettingsEntry === true;
            const card = it.isSettingsCard === true;
            if ((row || card) && it.title && it.searchable !== false)
                rows.push({
                    "title": it.title,
                    "section": card ? "" : section,
                    "text": it.subtitle ?? "",
                    "keywords": it.keywords ?? "",
                    "hidden": !it.visible,
                    "reason": it.visible ? "" : reason,
                    "subView": view
                });
            if (row)
                return;
            const own = card && it.title ? it.title : (it.searchSection ?? section);
            for (let i = 0; i < it.children.length; i++)
                walk(it.children[i], own, reason);
        };
        walk(item, "", "");
        return rows;
    }

    function pageFile(id) {
        switch (id) {
        case "downloads":
            return "DownloadsSettings.qml";
        case "playback":
            return "PlaybackSettings.qml";
        case "lyrics":
            return "LyricsSettings.qml";
        case "scrobble":
            return "ScrobbleSettings.qml";
        case "devices":
            return "DevicesSettings.qml";
        case "general":
            return "GeneralSettings.qml";
        case "nowplaying":
            return "NowPlayingSettings.qml";
        case "pages":
            return "PagesSettings.qml";
        case "appearance":
            return "AppearanceSettings.qml";
        case "integrations":
            return "IntegrationsSettings.qml";
        case "about":
            return "AboutSettings.qml";
        }
        return "LibrariesSettings.qml";
    }

    // an index pair: [source, context] for I18n.tr, or [text, ""] for a brand name
    function translated(pair) {
        return pair[1] === "" ? pair[0] : I18n.tr(pair[0], pair[1]);
    }

    function tabOf(id) {
        return tabs.find(t => t.id === id) ?? tabs[0];
    }

    function tabLabel(id) {
        return tabOf(id).label;
    }

    function openSearchResult(entry) {
        showPage(entry.page, entry.subView ?? "");
        revealReason = entry.reason ?? "";
        menuVisible = false;
        clearHighlight();
        revealTitle = entry.isPage ? "" : entry.title;
        revealTries = 0;
        revealLastY = -1;
        if (revealTitle !== "")
            revealTimer.restart();
    }

    // the first row, card or section label on the page with this title; with hidden, also one that isn't shown
    function findOnPage(item, title, hidden) {
        if (!item || !(item.visible || hidden))
            return null;
        if (item.title === title || item.text === title)
            return item;
        for (let i = 0; i < item.children.length; i++) {
            const hit = findOnPage(item.children[i], title, hidden);
            if (hit)
                return hit;
        }
        return null;
    }

    function reveal() {
        if (pageLoader.status === Loader.Error) {
            revealTimer.stop();
            return;
        }
        // a page that is still building has nothing to find yet
        if (pageLoader.status !== Loader.Ready)
            return;
        let target = findOnPage(pageLoader.item, revealTitle, false);
        if (!target && findOnPage(pageLoader.item, revealTitle, true)) {
            revealTimer.stop();
            revealHidden = true;
            return;
        }
        let flick = null;
        for (let p = target?.parent; p && !flick; p = p.parent)
            flick = p as DFlickable;
        if (!flick) {
            if (++revealTries >= revealMaxTries)
                revealTimer.stop();
            return;
        }
        const y = target.mapToItem(flick.contentItem, 0, 0).y;
        flick.revealRange(y, y + flick.height);
        // the page may still be laying out: done once the target stays put
        if (y !== revealLastY && ++revealTries < revealMaxTries) {
            revealLastY = y;
            return;
        }
        revealTimer.stop();
        highlightedRow = target as SettingsRow;
        if (!highlightedRow)
            return;
        highlightedRow.highlighted = true;
        highlightTimer.restart();
    }

    function clearHighlight() {
        if (highlightedRow)
            highlightedRow.highlighted = false;
        highlightedRow = null;
    }

    // A page with sub-pages names the open one in subTitle ("" on its main view) and leaves it with goBack()
    readonly property string subTitle: pageLoader.item?.subTitle ?? ""
    readonly property Item focusedItem: focusScope.Window.activeFocusItem
    // the main view's last focused item, which gets the focus back when a sub-page closes
    property Item mainFocus: null

    onFocusedItemChanged: {
        if (subTitle === "" && focusedItem?.visible && isInPage(focusedItem))
            mainFocus = focusedItem;
    }
    onSubTitleChanged: {
        if (subTitle !== "")
            return;
        // later: the main view shows once every visible binding has updated
        Qt.callLater(() => {
            const focused = focusedItem;
            if (focused && focused !== focusScope && focused.visible && !isInPage(focused))
                return;
            (mainFocus?.visible && isInPage(mainFocus) ? mainFocus : pageLoader.item)?.forceActiveFocus();
        });
    }

    function isInPage(item) {
        for (let p = item; p; p = p.parent) {
            if (p === pageLoader)
                return true;
        }
        return false;
    }

    function goBack() {
        if (listBack && !menuVisible) {
            menuVisible = true;
            return true;
        }
        if (subTitle === "")
            return false;
        pageLoader.item.goBack();
        return true;
    }

    // "" returns a page with sub-views to its main view
    function applySubPage() {
        const page = pageLoader.item;
        page?.openSubView?.(pendingSubPage, false);
    }

    title: I18n.tr("Dux Player Settings", "settings window title")
    minimumSize: Qt.size(SettingsMetrics.windowMinWidth, SettingsMetrics.windowMinHeight)
    implicitWidth: SettingsMetrics.windowWidth
    implicitHeight: screen ? Math.min(SettingsMetrics.windowHeight, screen.height - PlayerMetrics.screenMargin) : SettingsMetrics.windowHeight
    surfaceColor: Theme.withAlpha(Theme.surface, Theme.floatingWindowTransparency)
    visible: false
    onClosed: visible = false
    onVisibleChanged: {
        if (!visible) {
            resetProbe();
            settled = false;
            navActive = null;
        } else if (pageLoader.status === Loader.Ready) {
            Qt.callLater(() => settled = true);
        }
    }
    onIsCompactModeChanged: {
        menuVisible = false;
        pageTakesFocus();
    }
    onMenuVisibleChanged: pageTakesFocus()

    // a hidden sidebar must not keep the focus, or its search field eats the page's keys
    function pageTakesFocus() {
        if (isCompactMode && !menuVisible && focusedItem && !isInPage(focusedItem))
            pageLoader.item?.forceActiveFocus();
    }

    FocusScope {
        id: focusScope
        anchors.fill: parent
        focus: true

        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        readonly property bool dialogOpen: Escape.top(Router.escapeLayers, l => l.handlesKey && l.owner.visible && l.owner.Window.window === focusScope.Window.window) !== null

        Keys.onEscapePressed: window.visible = false
        // keys bubble up from the focused item, so a text field keeps its Backspace
        Keys.onPressed: event => {
            const mods = event.modifiers & ~Qt.KeypadModifier;
            const backKey = I18n.isRtl ? Qt.Key_Right : Qt.Key_Left;
            const typing = (window.focusedItem as TextInput) !== null || (window.focusedItem as TextEdit) !== null;
            if ((event.key === backKey && mods === Qt.AltModifier) || (event.key === Qt.Key_Backspace && mods === Qt.NoModifier && !typing))
                event.accepted = window.goBack();
        }

        Shortcut {
            sequences: [StandardKey.Find]
            onActivated: window.focusSearch()
        }

        Column {
            anchors.fill: parent
            spacing: 0

            DWindowHeader {
                id: header
                width: parent.width
                visible: !window.titleBarsOff
                z: Theme.zHeader
                controls: windowControls
                title: I18n.tr("Settings", "the settings window")
                onCloseRequested: window.visible = false

                DActionButton {
                    visible: window.isCompactMode
                    iconName: "menu"
                    buttonSize: Theme.buttonHeightXXS
                    Accessible.name: I18n.tr("Menu", "settings header button that shows the section list on narrow windows")
                    onClicked: window.menuVisible = !window.menuVisible
                }
            }

            Item {
                id: handleStrip
                width: parent.width
                height: window.handleShown ? Theme.windowInset * 2 + Theme.bottomSheetHandleHeight : Theme.windowInset
                visible: window.titleBarsOff
                z: Theme.zHeader

                DSheetHandle {
                    objectName: "settingsHandle"
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.top: parent.top
                    height: parent.height
                    visible: window.handleShown
                    Accessible.name: I18n.tr("Move window", "drag handle of the full view")
                    onDragStarted: windowControls.tryStartMove()
                }
            }

            Item {
                width: parent.width
                height: parent.height - (window.titleBarsOff ? handleStrip.height : header.height)
                clip: true

                Item {
                    id: sidebar
                    anchors.left: parent.left
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    width: window.isCompactMode ? parent.width : SettingsMetrics.sidebarWidth
                    visible: window.isCompactMode ? window.menuVisible : true
                    transform: Translate {
                        id: sidebarLift
                    }
                    onVisibleChanged: if (visible)
                        window.enterOf(sidebarEnter)

                    Enter {
                        id: sidebarEnter
                        target: sidebar
                        lift: sidebarLift
                    }

                    Item {
                        id: sidebarHeader
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.leftMargin: SettingsMetrics.paneMargin
                        anchors.rightMargin: SettingsMetrics.paneMargin
                        height: window.titleBarsOff ? PlayerMetrics.pageHeaderHeight : 0
                        visible: window.titleBarsOff

                        DActionButton {
                            id: closeButton
                            objectName: "settingsClose"
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            buttonSize: Theme.iconButtonSize
                            iconName: "close"
                            iconSize: Theme.iconSize
                            iconColor: Theme.surfaceText
                            tooltipText: I18n.tr("Close", "dialog dismiss button")
                            onClicked: window.visible = false
                        }

                        StyledText {
                            anchors.left: closeButton.right
                            anchors.leftMargin: Theme.spacingM
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            text: I18n.tr("Settings", "the settings window")
                            font.pixelSize: Theme.fontSizeXXLarge
                            color: Theme.surfaceText
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                            horizontalAlignment: Text.AlignLeft
                        }
                    }

                    DSearchField {
                        id: searchField
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: sidebarHeader.bottom
                        anchors.leftMargin: SettingsMetrics.paneMargin
                        anchors.rightMargin: SettingsMetrics.paneMargin
                        height: window.searchBarHeight
                        placeholderText: I18n.tr("Search settings", "settings search field placeholder")
                        keyForwardTargets: [searchKeys]
                        onTextChanged: {
                            window.searchSelected = 0;
                            navFlick.contentY = 0;
                            if (window.searching)
                                window.startProbe();
                        }

                        Item {
                            id: searchKeys

                            function move(delta) {
                                window.searchSelected = Math.max(0, Math.min(window.searchSelected + delta, window.searchResults.length - 1));
                                const row = resultsRepeater.itemAt(window.searchSelected);
                                if (row) {
                                    const top = row.mapToItem(navFlick.contentItem, 0, 0).y;
                                    navFlick.revealRange(top, top + row.height);
                                }
                            }

                            function pick() {
                                const entry = window.searchResults[window.searchSelected];
                                if (entry)
                                    window.openSearchResult(entry);
                            }

                            Keys.onDownPressed: event => {
                                event.accepted = window.searching;
                                if (event.accepted)
                                    move(1);
                            }
                            Keys.onUpPressed: event => {
                                event.accepted = window.searching;
                                if (event.accepted)
                                    move(-1);
                            }
                            Keys.onReturnPressed: event => {
                                event.accepted = window.searching;
                                if (event.accepted)
                                    pick();
                            }
                            Keys.onEnterPressed: event => {
                                event.accepted = window.searching;
                                if (event.accepted)
                                    pick();
                            }
                            // with nothing typed, Escape goes on and closes the window
                            Keys.onEscapePressed: event => {
                                event.accepted = searchField.text !== "";
                                if (event.accepted)
                                    searchField.text = "";
                            }
                        }
                    }

                    DFlickable {
                        id: navFlick
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: searchField.bottom
                        anchors.bottom: parent.bottom
                        anchors.topMargin: SettingsMetrics.navGroupGap
                        contentWidth: width
                        contentHeight: navColumn.height
                        clip: true

                        // follows the active item; the first place lands at once
                        Rectangle {
                            id: indicator
                            property bool armed: false
                            readonly property Item item: window.navActive
                            readonly property Item group: item?.parent ?? null
                            property real topR: item?.topRadius ?? 0
                            property real bottomR: item?.bottomRadius ?? 0
                            visible: item !== null && item.lit
                            z: 1
                            x: (group?.x ?? 0) + (item?.x ?? 0)
                            y: (group?.y ?? 0) + (item?.y ?? 0)
                            width: item?.width ?? 0
                            height: item?.height ?? 0
                            topLeftRadius: topR
                            topRightRadius: topR
                            bottomLeftRadius: bottomR
                            bottomRightRadius: bottomR
                            color: Theme.withAlpha(Theme.onSurface, Theme.stateLayerDrag)
                            onItemChanged: {
                                armed = false;
                                if (item)
                                    Qt.callLater(() => armed = true);
                            }

                            Behavior on y {
                                enabled: Theme.animationsEnabled && indicator.armed
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveFastSpatial
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.expressiveFastSpatial
                                }
                            }
                            Behavior on height {
                                enabled: Theme.animationsEnabled && indicator.armed
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveFastSpatial
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.expressiveFastSpatial
                                }
                            }
                            Behavior on topR {
                                enabled: Theme.animationsEnabled && indicator.armed
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveEffects
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.standard
                                }
                            }
                            Behavior on bottomR {
                                enabled: Theme.animationsEnabled && indicator.armed
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveEffects
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.standard
                                }
                            }
                        }

                        Column {
                            id: navColumn
                            width: parent.width
                            padding: SettingsMetrics.paneMargin
                            topPadding: 0
                            spacing: SettingsMetrics.navGroupGap

                            Column {
                                id: resultsColumn
                                width: navColumn.width - navColumn.padding * 2
                                spacing: Theme.groupedListGap
                                visible: window.searching
                                transform: Translate {
                                    id: resultsLift
                                }
                                onVisibleChanged: if (visible)
                                    window.enterOf(resultsEnter)

                                Enter {
                                    id: resultsEnter
                                    target: resultsColumn
                                    lift: resultsLift
                                }

                                Repeater {
                                    id: resultsRepeater
                                    model: window.searchResults

                                    SettingsSidebarItem {
                                        id: resultItem
                                        required property var modelData
                                        required property int index
                                        readonly property var tab: window.tabOf(modelData.page)
                                        width: parent?.width ?? 0
                                        iconName: tab.icon
                                        title: modelData.title
                                        hint: {
                                            if (modelData.hidden)
                                                return modelData.reason || window.unavailableNote;
                                            if (modelData.isPage)
                                                return tab.hint;
                                            // sub-view rows repeat per library or surface: their section tells them apart
                                            return modelData.subView ? Phrases.joinAll([tab.label, modelData.section ?? ""]) : tab.label;
                                        }
                                        dimmed: modelData.hidden === true
                                        accent: tab.accent
                                        active: window.searchSelected === index
                                        onLitChanged: window.trackActive(resultItem)
                                        isFirstInGroup: index === 0
                                        isLastInGroup: index === window.searchResults.length - 1
                                        onClicked: {
                                            window.searchSelected = index;
                                            window.openSearchResult(modelData);
                                        }
                                    }
                                }

                                StyledText {
                                    width: parent.width
                                    visible: window.searchResults.length === 0
                                    topPadding: Theme.spacingM
                                    text: I18n.tr("Nothing matches.", "settings search empty result")
                                    font.pixelSize: Theme.fontSizeSmall
                                    color: Theme.surfaceVariantText
                                    horizontalAlignment: Text.AlignHCenter
                                }
                            }

                            Repeater {
                                model: window.tabGroups

                                Column {
                                    id: navGroup
                                    required property var modelData
                                    width: navColumn.width - navColumn.padding * 2
                                    spacing: Theme.groupedListGap
                                    visible: !window.searching
                                    transform: Translate {
                                        id: groupLift
                                    }
                                    onVisibleChanged: if (visible)
                                        window.enterOf(groupEnter)

                                    Enter {
                                        id: groupEnter
                                        target: navGroup
                                        lift: groupLift
                                    }

                                    Repeater {
                                        model: navGroup.modelData

                                        SettingsSidebarItem {
                                            id: navItem
                                            required property var modelData
                                            required property int index
                                            width: navGroup.width
                                            iconName: modelData.icon
                                            title: modelData.label
                                            hint: modelData.hint
                                            accent: modelData.accent
                                            active: window.currentTab.id === modelData.id
                                            onLitChanged: window.trackActive(navItem)
                                            isFirstInGroup: index === 0
                                            isLastInGroup: index === navGroup.modelData.length - 1
                                            onClicked: {
                                                window.showPage(modelData.id, "");
                                                window.menuVisible = false;
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                Item {
                    id: pane
                    // the fade of a scrolled page matches this, not the window behind it
                    readonly property color surfaceColor: SettingsMetrics.paneColor
                    anchors.left: window.isCompactMode ? parent.left : sidebar.right
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.leftMargin: window.isCompactMode ? SettingsMetrics.paneMargin : 0
                    anchors.rightMargin: SettingsMetrics.paneMargin
                    anchors.bottomMargin: SettingsMetrics.paneMargin
                    visible: !window.isCompactMode || !window.menuVisible

                    Rectangle {
                        anchors.fill: parent
                        radius: PlayerMetrics.paneRadius
                        color: SettingsMetrics.paneColor
                    }

                    Item {
                        id: pageHeader
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.leftMargin: SettingsMetrics.panePadding
                        anchors.rightMargin: SettingsMetrics.panePadding
                        height: PlayerMetrics.pageHeaderHeight

                        Item {
                            id: backSlot
                            readonly property bool shown: window.subTitle !== "" || window.listBack
                            // the arrow glyph lines up with the content edge, not the button's
                            readonly property real glyphInset: (Theme.iconButtonSize - Theme.iconSize) / 2
                            anchors.left: parent.left
                            anchors.leftMargin: shown ? -glyphInset : 0
                            anchors.verticalCenter: parent.verticalCenter
                            width: shown ? Theme.iconButtonSize + Theme.spacingM - glyphInset : 0
                            height: Theme.iconButtonSize

                            DActionButton {
                                buttonSize: Theme.iconButtonSize
                                iconName: I18n.isRtl ? "arrow_forward" : "arrow_back"
                                iconSize: Theme.iconSize
                                iconColor: Theme.surfaceText
                                tooltipText: I18n.tr("Back", "page header back button")
                                visible: backSlot.shown
                                onClicked: window.goBack()
                            }
                        }

                        StyledText {
                            anchors.left: backSlot.right
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            text: window.subTitle || window.currentTab.label
                            font.pixelSize: Theme.fontSizeXXLarge
                            color: Theme.surfaceText
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                            horizontalAlignment: Text.AlignLeft
                        }
                    }

                    StyledText {
                        id: hiddenNote
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: pageHeader.bottom
                        anchors.leftMargin: SettingsMetrics.panePadding
                        anchors.rightMargin: SettingsMetrics.panePadding
                        visible: window.revealHidden
                        bottomPadding: Theme.spacingS
                        text: window.revealReason || window.unavailableNote
                        font.pixelSize: Theme.fontSizeSmall
                        color: Theme.surfaceVariantText
                        wrapMode: Text.WordWrap
                        horizontalAlignment: Text.AlignLeft
                        Accessible.role: Accessible.AlertMessage
                    }

                    Loader {
                        id: pageLoader
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: hiddenNote.visible ? hiddenNote.bottom : pageHeader.bottom
                        anchors.bottom: parent.bottom
                        anchors.leftMargin: SettingsMetrics.panePadding
                        anchors.rightMargin: SettingsMetrics.panePadding
                        asynchronous: true
                        source: window.pageFile(window.currentTab.id)
                        transform: Translate {
                            id: pageLift
                        }
                        onLoaded: {
                            window.applySubPage();
                            window.enterOf(pageEnter);
                            if (!window.settled)
                                Qt.callLater(() => window.settled = window.visible);
                        }

                        Enter {
                            id: pageEnter
                            target: pageLoader
                            lift: pageLift
                        }
                    }

                    // Pages' Edit: the page opens in the main window, which comes to the front
                    Connections {
                        target: pageLoader.item as PagesSettings
                        function onCloseRequested() {
                            window.visible = false;
                        }
                    }
                }
            }
        }

        // over the content: a control under the pointer would take the back button before a handler further down
        Item {
            anchors.fill: parent

            TapHandler {
                // a thumb press is held and shoves the mouse; act on release like browsers do
                acceptedButtons: Qt.BackButton
                gesturePolicy: TapHandler.ReleaseWithinBounds
                longPressThreshold: 0
                enabled: (window.subTitle !== "" || window.listBack) && !focusScope.dialogOpen
                onTapped: window.goBack()
            }
        }

        Snackbar {
            inSettings: true
            z: Theme.zToast
        }

        // the search's unseen copy of a page: opacity, not visible, so each row's own visible binding can be read
        Item {
            width: pane.width
            height: 0
            clip: true
            opacity: 0
            enabled: false
            Accessible.ignored: true

            Loader {
                width: parent.width
                height: pane.height
                asynchronous: true
                active: window.probePage !== ""
                source: active ? window.pageFile(window.probePage) : ""
                onLoaded: {
                    window.recordProbe(item);
                    Qt.callLater(window.probeNext);
                }
                onStatusChanged: {
                    if (status === Loader.Error)
                        Qt.callLater(window.probeNext);
                }
            }
        }
    }

    Connections {
        target: SettingsService

        function onCacheChanged() {
            window.markStale("downloads");
        }
    }

    Connections {
        target: PlayerService

        function onLibrariesChanged() {
            window.markStale("libraries");
            window.markStale("downloads");
            window.markStale("scrobble");
        }

        function onOutputDevicesChanged() {
            window.markStale("devices");
        }

        function onLyricsProvidersChanged() {
            window.markStale("lyrics");
        }
    }

    FloatingWindowControls {
        id: windowControls
        targetWindow: window
    }

    Timer {
        id: revealTimer
        interval: window.revealPollInterval
        repeat: true
        onTriggered: window.reveal()
    }

    Timer {
        id: highlightTimer
        interval: window.searchHighlightDuration
        onTriggered: window.clearHighlight()
    }
}
