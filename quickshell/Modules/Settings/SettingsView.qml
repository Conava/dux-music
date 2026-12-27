pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Settings as DSettings
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "SettingsSearch.js" as SettingsSearch
import "SettingsSearchIndex.js" as SettingsSearchIndex
import "../../Common/EscapeStack.js" as Escape

// Hosted by SettingsWindow, or inline over the main window.
FocusScope {
    id: root

    // Inline: over the main window, whose window buttons stay in this header.
    property bool inline: false
    property FloatingWindowControls hostControls: null
    property bool shown: false

    signal closeRequested
    // Inline: the header's close button closes the main window.
    signal windowCloseRequested

    property string currentPage: "libraries"
    // False while opening, so content lands without animating.
    property bool settled: false
    property Item navActive: null
    property bool menuVisible: false
    readonly property bool isCompactMode: width < SettingsMetrics.compactBreakpoint
    readonly property bool headerOff: !StyleSource.windowHeader
    readonly property string chromeLayout: StyleSource.windowLayout
    // inline, the main window has the handle
    readonly property bool handleShown: !inline && chromeLayout === "handle"
    // without the header the sidebar's own title row has the close or back button instead
    readonly property bool backInHeader: inline && !headerOff
    // narrow window without a header: the page itself returns to the section list
    readonly property bool listBack: headerOff && isCompactMode && subTitle === ""
    // the sidebar's title row and the page's header move the window where no header does; inline, the main window's strip does
    readonly property bool dragsWindow: !inline && chromeLayout !== "integrated"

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
        if (!isCompactMode)
            searchField.forceActiveFocus();
    }

    // entry: a search result; its row is revealed and highlighted.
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

    readonly property real searchBarHeight: Theme.buttonHeightM
    // Polls a result's page for its row while the page lays out.
    readonly property int revealPollInterval: 50
    readonly property int revealMaxTries: 20
    readonly property int searchHighlightDuration: 2500

    readonly property bool searching: searchField.text.trim() !== ""
    readonly property var searchEntries: SettingsSearch.merge(tabs.map(t => ({
                "page": t.id,
                "title": t.label,
                "text": Phrases.joinAll([t.title, t.hint]),
                "keywords": t.keywords ?? "",
                "isPage": true
            })).concat(SettingsSearchIndex.entries.map(e => ({
                "page": e.page,
                "pageLabel": tabLabel(e.page),
                "title": translated(e.title),
                "section": e.section ? translated(e.section) : "",
                "text": (e.text ?? []).map(translated).join(" "),
                "keywords": e.keywords ?? "",
                "subView": e.subView ?? ""
            }))), liveEntries)
    readonly property var searchResults: searching ? SettingsSearch.search(searchEntries, searchField.text) : []
    readonly property string backText: I18n.tr("Close settings", "tooltip of the back button leaving inline settings")
    readonly property string unavailableNote: I18n.tr("This setting isn't available in the current setup.", "settings search: the picked setting is hidden by other settings or missing hardware or software")
    property int searchSelected: 0
    property string revealTitle: ""
    property int revealTries: 0
    property real revealLastY: -1
    // this app's SettingsRow or a shared one from DCommon
    property Item highlightedRow: null
    // the picked result's row exists but the current setup hides it
    property bool revealHidden: false
    property string revealReason: ""

    // Pages are read once per session from an unseen copy; About is left to the index, as loading it checks installed programs.
    // A page whose list changes is read again at the next search.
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

    // the parts a page leaves out until they show are needed too
    function buildAll(page) {
        if (page?.buildAll === false)
            page.buildAll = true;
    }

    function recordProbe(page) {
        const id = probePage;
        buildAll(page);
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

    // A hidden row takes the reason of its outermost hidden container.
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
            return "GeneralPage.qml";
        case "nowplaying":
            return "NowPlayingSettings.qml";
        case "pages":
            return "PagesSettings.qml";
        case "appearance":
            return "AppearanceSettings.qml";
        case "integrations":
            return "IntegrationsSettings.qml";
        case "online":
            return "OnlineSettings.qml";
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

    // First row, card or label with this title; with hidden, an unshown one too.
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
        if (!target) {
            buildAll(pageLoader.item);
            target = findOnPage(pageLoader.item, revealTitle, false);
        }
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
        highlightedRow = (target as SettingsRow) ?? (target as DSettings.SettingsRow);
        if (!highlightedRow)
            return;
        setHighlighted(highlightedRow, true);
        highlightTimer.restart();
    }

    function setHighlighted(row: Item, on: bool) {
        const own = row as SettingsRow;
        if (own)
            own.highlighted = on;
        const shared = row as DSettings.SettingsRow;
        if (shared)
            shared.highlighted = on;
    }

    function clearHighlight() {
        if (highlightedRow)
            setHighlighted(highlightedRow, false);
        highlightedRow = null;
    }

    // Sub-pages set subTitle ("" on the main view) and leave through goBack().
    readonly property string subTitle: pageLoader.item?.subTitle ?? ""
    readonly property Item focusedItem: Window.activeFocusItem
    // the main view's last focused item, which gets the focus back when a sub-page closes
    property Item mainFocus: null

    onFocusedItemChanged: {
        if (subTitle === "" && focusedItem?.visible && isInPage(focusedItem))
            mainFocus = focusedItem;
    }
    onSubTitleChanged: {
        if (subTitle !== "")
            return;
        // Deferred until the visible bindings have updated.
        Qt.callLater(() => {
            const focused = focusedItem;
            if (focused && focused !== root && focused.visible && !isInPage(focused))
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

    // an add dialog asked for from outside the settings, held until a shown view has loaded the Libraries page
    readonly property LibrariesSettings addPage: shown && Router.wantAddLibrary !== "" && pageLoader.status === Loader.Ready ? pageLoader.item as LibrariesSettings : null
    // later: clearing the request here would change addPage inside its own change handler
    onAddPageChanged: {
        if (addPage)
            Qt.callLater(openWantedLibrary);
    }

    function openWantedLibrary() {
        addPage?.openWanted();
    }

    // "" returns a page with sub-views to its main view
    function applySubPage() {
        const page = pageLoader.item;
        page?.openSubView?.(pendingSubPage, false);
    }

    onShownChanged: {
        if (!shown) {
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

    // Qt fires the main window's Shortcuts for the keys of its Settings window too, unless the focused item or a
    // parent claims the key first
    Keys.onShortcutOverride: event => event.accepted = !inline && claimsKey(event)

    function claimsKey(event) {
        const mods = event.modifiers & ~Qt.KeypadModifier;
        if (event.matches(StandardKey.Find) || event.matches(StandardKey.SelectAll))
            return true;
        // any plain key can be a shortcut of the main window; a function key works from here too
        if (!(mods & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier)))
            return event.key < Qt.Key_F1 || event.key > Qt.Key_F35;
        // the keys that edit a field's text, as Shortcuts.editsText has them
        const typing = (root.focusedItem as TextInput) !== null || (root.focusedItem as TextEdit) !== null;
        if (typing && (mods & ~Qt.ShiftModifier) === Qt.ControlModifier && [Qt.Key_Delete, Qt.Key_U, Qt.Key_K, Qt.Key_Left, Qt.Key_Right, Qt.Key_Home, Qt.Key_End].includes(event.key))
            return true;
        return mods === Qt.AltModifier && (event.key === Qt.Key_Left || event.key === Qt.Key_Right);
    }

    Keys.onEscapePressed: root.closeRequested()
    // keys bubble up from the focused item, so a text field keeps its Backspace
    Keys.onPressed: event => {
        // claimed above, so the Find shortcut below only serves inline
        if (!inline && event.matches(StandardKey.Find)) {
            root.focusSearch();
            event.accepted = true;
            return;
        }
        const mods = event.modifiers & ~Qt.KeypadModifier;
        const backKey = I18n.isRtl ? Qt.Key_Right : Qt.Key_Left;
        const typing = (root.focusedItem as TextInput) !== null || (root.focusedItem as TextEdit) !== null;
        if ((event.key === backKey && mods === Qt.AltModifier) || (event.key === Qt.Key_Backspace && mods === Qt.NoModifier && !typing))
            event.accepted = root.goBack();
    }

    // Inline: the main window's keys stay off; Escape belongs to the settings.
    readonly property EscapeLayer escapeLayer: EscapeLayer {
        owner: root
        active: root.inline && root.shown
        handlesKey: true
    }

    Item {
        id: content
        anchors.fill: parent

        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        readonly property bool dialogOpen: Escape.top(Router.escapeLayers, l => l.handlesKey && l.owner !== root && l.owner.visible && l.owner.Window.window === root.Window.window) !== null

        Shortcut {
            sequences: [StandardKey.Find]
            onActivated: root.focusSearch()
        }

        Column {
            anchors.fill: parent
            spacing: 0

            DWindowHeader {
                id: header
                width: parent.width
                visible: !root.headerOff
                z: Theme.zHeader
                controls: root.hostControls
                // Inline, the back button row carries the title instead.
                title: root.backInHeader ? "" : I18n.tr("Settings", "the settings window")
                onCloseRequested: root.inline ? root.windowCloseRequested() : root.closeRequested()

                DActionButton {
                    visible: root.isCompactMode
                    iconName: "menu"
                    iconColor: Theme.hostTextVariant
                    buttonSize: Theme.buttonHeightXXS
                    Accessible.name: I18n.tr("Menu", "settings header button that shows the section list on narrow windows")
                    onClicked: root.menuVisible = !root.menuVisible
                }
            }

            Item {
                id: handleStrip
                width: parent.width
                height: root.handleShown ? Theme.windowInset * 2 + Theme.bottomSheetHandleHeight : Theme.windowInset
                visible: root.headerOff && !root.inline
                z: Theme.zHeader

                DWindowDragZone {
                    anchors.fill: parent
                    visible: root.dragsWindow
                    controls: root.hostControls
                    doubleClickMaximizes: root.chromeLayout !== "hidden"
                }

                DWindowHandle {
                    objectName: "settingsHandle"
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.top: parent.top
                    height: parent.height
                    visible: root.handleShown
                    controls: root.hostControls
                    onCloseRequested: root.closeRequested()
                }
            }

            Item {
                width: parent.width
                height: parent.height - (root.headerOff ? (handleStrip.visible ? handleStrip.height : 0) : header.height)
                clip: true

                Item {
                    id: sidebar
                    anchors.left: parent.left
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    width: root.isCompactMode ? parent.width : SettingsMetrics.sidebarWidth
                    visible: root.isCompactMode ? root.menuVisible : true
                    transform: Translate {
                        id: sidebarLift
                    }
                    onVisibleChanged: if (visible)
                        root.enterOf(sidebarEnter)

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
                        height: root.headerOff ? PlayerMetrics.pageHeaderHeight : 0
                        visible: root.headerOff

                        DWindowDragZone {
                            anchors.fill: parent
                            visible: root.dragsWindow
                            controls: root.hostControls
                            doubleClickMaximizes: root.chromeLayout !== "hidden"
                        }

                        DActionButton {
                            id: closeButton
                            objectName: "settingsClose"
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            buttonSize: Theme.iconButtonSize
                            iconName: !root.inline ? "close" : I18n.isRtl ? "arrow_forward" : "arrow_back"
                            iconSize: Theme.iconSize
                            iconColor: Theme.surfaceText
                            tooltipText: root.inline ? root.backText : I18n.tr("Close", "dialog dismiss button")
                            onClicked: root.closeRequested()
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
                        objectName: "settingsSearch"
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: sidebarHeader.bottom
                        anchors.leftMargin: SettingsMetrics.paneMargin
                        anchors.rightMargin: SettingsMetrics.paneMargin
                        height: root.searchBarHeight
                        placeholderText: I18n.tr("Search settings", "settings search field placeholder")
                        keyForwardTargets: [searchKeys]
                        onTextChanged: {
                            root.searchSelected = 0;
                            navFlick.contentY = 0;
                            if (root.searching)
                                root.startProbe();
                        }

                        Item {
                            id: searchKeys

                            function move(delta) {
                                root.searchSelected = Math.max(0, Math.min(root.searchSelected + delta, root.searchResults.length - 1));
                                const row = resultsRepeater.itemAt(root.searchSelected);
                                if (row) {
                                    const top = row.mapToItem(navFlick.contentItem, 0, 0).y;
                                    navFlick.revealRange(top, top + row.height);
                                }
                            }

                            function pick() {
                                const entry = root.searchResults[root.searchSelected];
                                if (entry)
                                    root.openSearchResult(entry);
                            }

                            Keys.onDownPressed: event => {
                                event.accepted = root.searching;
                                if (event.accepted)
                                    move(1);
                            }
                            Keys.onUpPressed: event => {
                                event.accepted = root.searching;
                                if (event.accepted)
                                    move(-1);
                            }
                            Keys.onReturnPressed: event => {
                                event.accepted = root.searching;
                                if (event.accepted)
                                    pick();
                            }
                            Keys.onEnterPressed: event => {
                                event.accepted = root.searching;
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

                        // Follows the active item; the first placement doesn't animate.
                        Rectangle {
                            id: indicator
                            property bool armed: false
                            readonly property Item item: root.navActive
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
                                visible: root.searching
                                transform: Translate {
                                    id: resultsLift
                                }
                                onVisibleChanged: if (visible)
                                    root.enterOf(resultsEnter)

                                Enter {
                                    id: resultsEnter
                                    target: resultsColumn
                                    lift: resultsLift
                                }

                                Repeater {
                                    id: resultsRepeater
                                    model: root.searchResults

                                    SettingsSidebarItem {
                                        id: resultItem
                                        required property var modelData
                                        required property int index
                                        readonly property var tab: root.tabOf(modelData.page)
                                        width: parent?.width ?? 0
                                        iconName: tab.icon
                                        title: modelData.title
                                        hint: {
                                            if (modelData.hidden)
                                                return modelData.reason || root.unavailableNote;
                                            if (modelData.isPage)
                                                return tab.hint;
                                            // sub-view rows repeat per library or surface: their section tells them apart
                                            return modelData.subView ? Phrases.joinAll([tab.label, modelData.section ?? ""]) : tab.label;
                                        }
                                        dimmed: modelData.hidden === true
                                        accent: tab.accent
                                        active: root.searchSelected === index
                                        onLitChanged: root.trackActive(resultItem)
                                        isFirstInGroup: index === 0
                                        isLastInGroup: index === root.searchResults.length - 1
                                        onClicked: {
                                            root.searchSelected = index;
                                            root.openSearchResult(modelData);
                                        }
                                    }
                                }

                                StyledText {
                                    width: parent.width
                                    visible: root.searchResults.length === 0
                                    topPadding: Theme.spacingM
                                    text: I18n.tr("Nothing matches.", "settings search empty result")
                                    font.pixelSize: Theme.fontSizeSmall
                                    color: Theme.hostTextVariant
                                    horizontalAlignment: Text.AlignHCenter
                                }
                            }

                            Repeater {
                                model: root.tabGroups

                                Column {
                                    id: navGroup
                                    required property var modelData
                                    width: navColumn.width - navColumn.padding * 2
                                    spacing: Theme.groupedListGap
                                    visible: !root.searching
                                    transform: Translate {
                                        id: groupLift
                                    }
                                    onVisibleChanged: if (visible)
                                        root.enterOf(groupEnter)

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
                                            active: root.currentTab.id === modelData.id
                                            onLitChanged: root.trackActive(navItem)
                                            isFirstInGroup: index === 0
                                            isLastInGroup: index === navGroup.modelData.length - 1
                                            onClicked: {
                                                root.showPage(modelData.id, "");
                                                root.menuVisible = false;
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
                    anchors.left: root.isCompactMode ? parent.left : sidebar.right
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.leftMargin: root.isCompactMode ? SettingsMetrics.paneMargin : 0
                    anchors.rightMargin: SettingsMetrics.paneMargin
                    anchors.bottomMargin: SettingsMetrics.paneMargin
                    visible: !root.isCompactMode || !root.menuVisible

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

                        DWindowDragZone {
                            anchors.fill: parent
                            visible: root.dragsWindow
                            controls: root.hostControls
                            doubleClickMaximizes: root.chromeLayout !== "hidden"
                        }

                        Item {
                            id: backSlot
                            readonly property bool shown: root.subTitle !== "" || root.listBack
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
                                onClicked: root.goBack()
                            }
                        }

                        // a sub-page's own header button
                        DButton {
                            id: pageAction
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            visible: text !== ""
                            text: pageLoader.item?.actionText ?? ""
                            variant: "tonal"
                            onClicked: pageLoader.item.runAction()
                        }

                        StyledText {
                            anchors.left: backSlot.right
                            anchors.right: pageAction.visible ? pageAction.left : parent.right
                            anchors.rightMargin: pageAction.visible ? Theme.spacingM : 0
                            anchors.verticalCenter: parent.verticalCenter
                            text: root.subTitle || (root.currentTab.title ?? root.currentTab.label)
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
                        visible: root.revealHidden
                        bottomPadding: Theme.spacingS
                        text: root.revealReason || root.unavailableNote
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
                        // a switch swaps in one frame: an async load leaves the pane blank in between
                        asynchronous: !root.settled
                        source: root.pageFile(root.currentTab.id)
                        onLoaded: {
                            root.applySubPage();
                            if (!root.settled)
                                Qt.callLater(() => root.settled = root.shown);
                        }
                    }

                    // Pages' Edit: the page opens in the main window, which comes to the front
                    Connections {
                        target: pageLoader.item as PagesSettings
                        function onCloseRequested() {
                            root.closeRequested();
                        }
                    }
                }
            }
        }

        // No mouse area here: the rest of the row still moves the window.
        Item {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.leftMargin: SettingsMetrics.paneMargin
            anchors.rightMargin: header.buttonsReserve
            height: header.height
            z: Theme.zHeader
            visible: root.backInHeader

            DActionButton {
                id: backButton
                objectName: "settingsBack"
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                buttonSize: Theme.buttonHeightXS
                iconName: I18n.isRtl ? "arrow_forward" : "arrow_back"
                iconSize: Theme.iconSizeSmall
                iconColor: Theme.surfaceText
                tooltipText: root.backText
                Accessible.name: tooltipText
                onClicked: root.closeRequested()
            }

            StyledText {
                anchors.left: backButton.right
                anchors.leftMargin: Theme.spacingS
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Settings", "the settings window")
                font.pixelSize: header.titleFontSize
                font.weight: header.titleWeight
                color: Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        // Over the content, so a control under the pointer can't take the back press.
        Item {
            anchors.fill: parent

            TapHandler {
                // a thumb press is held and shoves the mouse; act on release like browsers do
                acceptedButtons: Qt.BackButton
                gesturePolicy: TapHandler.ReleaseWithinBounds
                longPressThreshold: 0
                enabled: (root.subTitle !== "" || root.listBack) && !content.dialogOpen
                onTapped: root.goBack()
            }
        }

        // Unseen search copy: opacity, not visible, so each row's visible binding still evaluates.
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
                active: root.probePage !== ""
                source: active ? root.pageFile(root.probePage) : ""
                onLoaded: {
                    root.recordProbe(item);
                    Qt.callLater(root.probeNext);
                }
                onStatusChanged: {
                    if (status === Loader.Error)
                        Qt.callLater(root.probeNext);
                }
            }
        }
    }

    Connections {
        target: CacheService

        function onCacheChanged() {
            root.markStale("downloads");
        }
    }

    Connections {
        target: PlayerService

        function onLibrariesChanged() {
            root.markStale("libraries");
            root.markStale("downloads");
            root.markStale("scrobble");
        }

        function onOutputDevicesChanged() {
            root.markStale("devices");
        }

        function onLyricsProvidersChanged() {
            root.markStale("lyrics");
        }
    }

    Timer {
        id: revealTimer
        interval: root.revealPollInterval
        repeat: true
        onTriggered: root.reveal()
    }

    Timer {
        id: highlightTimer
        interval: root.searchHighlightDuration
        onTriggered: root.clearHighlight()
    }
}
