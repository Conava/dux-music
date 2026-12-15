pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings
import "../Services/Catalog.js" as Catalog
import "../Services/Rules.js" as Rules
import "../Common/Letters.js" as Letters

// Every browse view: albums, artists, tracks, playlists, genres, favorites, most played, a genre, a library's
// lists, recently added albums and saved views. Display options come from UiConfig (or the saved view) and change in
// the page's edit mode.
Item {
    id: root

    // the route this page shows; a kept page is given its own and stays on it while another one shows
    property string page: Router.page
    property string itemId: Router.itemId
    readonly property bool current: page === Router.page && itemId === Router.itemId

    readonly property var savedView: root.page === "view" ? UiConfig.effective.savedViews.find(v => v.id === root.itemId) ?? null : null
    readonly property string libraryShown: context.library ?? ""
    // the Favorites tabs in their set order, hidden ones left out
    readonly property var favoriteTabs: (UiConfig.pageOptions("favorites", "")?.sections ?? []).filter(s => !s.hidden).map(s => s.type)
    property string pickedFavorites: ""
    readonly property string favoritesType: favoriteTabs.indexOf(pickedFavorites) >= 0 ? pickedFavorites : favoriteTabs[0] ?? "tracks"
    readonly property var context: {
        const page = root.page;
        const id = root.itemId;
        switch (page) {
        case "mostPlayed":
            return {
                "type": "tracks",
                "kind": "mostPlayed",
                "title": UiConfig.pageLabel(page)
            };
        case "favorites":
            return {
                "type": favoritesType,
                "kind": "favorites-" + favoritesType,
                "title": UiConfig.pageLabel(page),
                "locked": {
                    "favorites": true
                }
            };
        case "genre":
            return {
                "type": "albums",
                "kind": "genre",
                "itemId": id,
                "scope": [I18n.tr("This genre", "page edit scope"), I18n.tr("All genres", "page edit scope")],
                "title": PlayerService.genre(id)?.name ?? "",
                "locked": {
                    "genre": id
                },
                "shelf": {
                    "type": "genre",
                    "id": id
                }
            };
        case "libraryList":
            return libraryListContext(id);
        case "collection":
            return {
                "type": UiConfig.libraryTab,
                "kind": UiConfig.libraryTab,
                "title": UiConfig.pageLabel(page)
            };
        case "view":
            return {
                "type": savedView?.type ?? "albums",
                "kind": savedView?.type ?? "albums",
                "title": savedView?.name ?? "",
                "shelf": {
                    "type": "view",
                    "id": id
                }
            };
        }
        // the Subscriptions section's title opens every followed artist
        if (page === "artists" && id === "subscribed")
            return {
                "type": "artists",
                "kind": "artists",
                "title": I18n.tr("Subscriptions", "artists page section and page: the artists followed on a service"),
                "locked": {
                    "subscribed": true
                }
            };
        // Home's Recently added opens the albums newest first
        if (page === "albums" && id === "recent")
            return {
                "type": "albums",
                "kind": "albums",
                "title": UiConfig.shelfSourceLabel("recentlyAdded"),
                "sort": {
                    "sort": "added",
                    "descending": true
                }
            };
        return {
            "type": page,
            "kind": page,
            "title": UiConfig.typeLabel(page)
        };
    }
    // libraryList/<library>/<list>: a library page's section in full, the library locked in. Artists and tracks
    // keep their main pages' options; the albums keep the library's own.
    function libraryListContext(id) {
        const slash = id.lastIndexOf("/");
        const library = id.slice(0, Math.max(slash, 0));
        const list = id.slice(slash + 1);
        const whole = {
            "type": "library",
            "id": library
        };
        const base = {
            "library": library,
            "title": Phrases.join(PlayerService.libraryName(library), UiConfig.sectionLabel(list)),
            "locked": {
                "library": library
            },
            "play": whole
        };
        switch (list) {
        case "artists":
        case "tracks":
            return Object.assign(base, {
                "type": list,
                "kind": list
            });
        case "favorites":
            // a part of Favorites: Shuffle takes these tracks, not every favorite
            return Object.assign(base, {
                "type": "tracks",
                "kind": "favorites-tracks",
                "locked": {
                    "library": library,
                    "favorites": true
                },
                "play": {
                    "type": "favorites"
                },
                "partial": true
            });
        case "playlists":
            return Object.assign(base, {
                "type": "playlists",
                "kind": "playlists",
                "serverOnly": true
            });
        }
        return Object.assign(base, {
            "type": "albums",
            "kind": "library",
            "itemId": library,
            "scope": [I18n.tr("This library", "page edit scope"), I18n.tr("All libraries", "page edit scope")],
            "shelf": whole
        });
    }
    readonly property string type: context.type
    readonly property string pageItem: context.itemId ?? ""
    readonly property var playContext: context.play ?? ({
            "type": root.page === "mostPlayed" || root.page === "tracks" ? "tracks" : root.page === "collection" ? type : root.page,
            "id": root.itemId
        })
    readonly property string kind: UiConfig.kindOf(type)
    readonly property var options: {
        if (savedView)
            return UiConfig.savedViewOptions(savedView);
        return Object.assign({}, UiConfig.pageOptions(context.kind, pageItem), context.sort ?? {});
    }
    readonly property var queryOptions: Object.assign({}, options, {
        "filters": Object.assign({}, options.filters, context.locked ?? {}),
        "base": context.kind === "mostPlayed" ? "mostPlayed" : options.base ?? ""
    }, savedView && options.sort === "random" ? {
        "sort": ""
    } : {})
    readonly property bool editing: Router.editing && current
    // a page that lists things searches those things; a page of one item searches in it
    readonly property string searchPlaceholder: {
        if (root.page === "favorites") {
            switch (favoritesType) {
            case "albums":
                return I18n.tr("Search favorite albums", "Favorites page search field, Albums tab");
            case "artists":
                return I18n.tr("Search favorite artists", "Favorites page search field, Artists tab");
            }
            return I18n.tr("Search favorite tracks", "Favorites page search field, Tracks tab");
        }
        if (context.kind === "favorites-tracks")
            return I18n.tr("Search favorite tracks", "Favorites page search field, Tracks tab");
        if (root.page === type || root.page === "collection" || context.sort || context.library)
            switch (type) {
            case "albums":
                return I18n.tr("Search albums", "Albums page search field");
            case "artists":
                return I18n.tr("Search artists", "Artists page search field");
            case "tracks":
                return I18n.tr("Search tracks", "Tracks page search field");
            case "playlists":
                return I18n.tr("Search playlists", "Playlists page search field");
            case "genres":
                return I18n.tr("Search genres", "Genres page search field");
            }
        return I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(context.title);
    }
    // what the header's search field holds; a new page starts unfiltered
    property string filterText: ""
    // a custom page's random order holds until it is opened again
    property int shuffleSeed: Date.now() % 1000000007
    // a kept page starts each visit unfiltered, like a new one
    onCurrentChanged: {
        if (!current)
            return;
        filterText = "";
        shuffleSeed = Date.now() % 1000000007;
    }
    readonly property var items: Catalog.filterText(allItems, filterText)
    // playlists: grouped by where they live, in the order of the page's sections; a hidden section's are left out
    readonly property bool grouped: type === "playlists" && options.group === "location" && options.layout !== "grid"
    // a custom page's Group by; a grid has no section headers
    readonly property string groupKey: savedView && options.layout !== "grid" && UiConfig.groupChoices(type).indexOf(options.group ?? "") > 0 ? options.group : ""
    // the section of each shown item; empty when the list has none
    readonly property var groupNames: {
        if (groupKey !== "")
            return items.map(i => Catalog.groupLabel(groupKey, i) || I18n.tr("Other", "custom page group of the items that have no value to group by"));
        return grouped ? items.map(i => String(i.location ?? "")) : [];
    }
    readonly property var locationOrder: (options.sections ?? []).filter(s => !s.hidden).map(s => s.type)
    readonly property var allItems: {
        const queried = savedView ? Catalog.shape(PlayerService.query(type, queryOptions), options, shuffleSeed, groupKey) : PlayerService.query(type, queryOptions);
        // a library's playlists list holds its server playlists, not the local ones with its tracks
        const list = context.serverOnly ? queried.filter(p => p.kind === "server") : queried;
        if (type !== "playlists" || !grouped)
            return list;
        return Catalog.byPlace(list, locationOrder, PlayerService.libraries.map(l => l.id)).map(p => Object.assign({}, p, {
                "location": p.kind === "server" ? I18n.tr("On %1", "playlists section for one server, %1 is the library name").arg(PlayerService.libraryName(p.library)) : I18n.tr("On this device", "playlists section for local playlists")
            }));
    }
    readonly property bool ruled: Rules.active(options.rules, type).length > 0
    // the page without its rules, for "312 of 1105 tracks"; no sort, it is only counted
    readonly property int unruledCount: ruled ? PlayerService.query(type, Object.assign({}, queryOptions, {
        "rules": null,
        "sort": ""
    })).length : 0
    readonly property bool narrowed: filterText.trim() !== "" || ruled || Object.keys(options.filters ?? {}).some(k => (options.filters[k] ?? "") !== "" && options.filters[k] !== false)
    // the user narrowed the list (or it is a ranking): shuffling it can't hand the whole thing to the daemon
    readonly property bool filtered: context.kind === "mostPlayed" || context.partial === true || narrowed
    readonly property bool noMusic: CatalogService.librariesLoaded && PlayerService.libraries.length === 0 && type !== "playlists"
    // no empty state while the list may still arrive
    readonly property bool showEmpty: items.length === 0 && CatalogService.librariesLoaded && !(type === "tracks" && CatalogService.tracksLoading)
    readonly property real tileWidth: options.tileSize === "s" ? PlayerMetrics.tileSizeS : options.tileSize === "l" ? PlayerMetrics.tileSizeL : PlayerMetrics.gridCellWidth
    readonly property bool isPlaylists: type === "playlists" && root.page === "playlists"
    readonly property bool collectionTiles: isPlaylists && options.collectionTiles === true && !editing
    // the Artists page leads with the artists followed on a service, until the list is narrowed or edited
    readonly property bool subscriptionsOn: page === "artists" && itemId === "" && options.subscriptions !== false && !editing && !narrowed
    readonly property bool hasServer: CatalogService.libraries.some(l => CatalogService.isRemote(l.id))
    readonly property var homeShelves: UiConfig.surface("home")?.zones.shelves ?? []
    readonly property bool onHome: context.shelf !== undefined && homeShelves.some(s => s.type === context.shelf.type && (s.options.source ?? "") === context.shelf.id)

    // the letter index applies to a list in name order; a grouped list restarts the order per group
    readonly property bool indexable: UiConfig.letterIndexOn && !editing && groupNames.length === 0 && options.sort === UiConfig.sortChoices(type)[0] && items.length > 0
    // the scrolling view: a TrackList's list, or the list or grid itself
    readonly property var shown: content.item
    readonly property var view: shown?.view ?? shown ?? null
    // set from a later turn, not bound: the index narrows the rows, which can change the content height
    property bool indexShown: false
    readonly property var letters: indexable ? Letters.index(items.map(i => i.name ?? i.title), options.descending === true) : []
    // the rows and tiles make room for the index; the header keeps the full width
    readonly property real indexWidth: indexShown ? letterIndex.width : 0
    // what the rows show; it follows `items` once an edit has reached the view, so a removed row keeps its item
    property var shownItems: []
    property string shownKey: ""
    // an in-place edit (an item added, removed or moved) is being applied; only those animate, never a new list
    property bool rowEdit: false
    // bigger edits (a sync, a filter) replace the rows at once
    readonly property int editMax: 12
    readonly property var vanishing: ({})
    readonly property string viewKey: root.page + ":" + root.itemId + ":" + type + ":" + (options.layout ?? "")
    readonly property bool overflows: view !== null && view.contentHeight > view.height

    // the row under the letter index's top edge; a gap between rows keeps the last row found
    readonly property int topHit: view ? view.indexAt(view.width / 2, Math.max(view.contentY, view.originY + (view.headerItem?.height ?? 0)) + 1) : -1
    property int topRow: 0
    onTopHitChanged: {
        if (topHit >= 0)
            topRow = topHit;
    }

    function syncIndex() {
        indexShown = indexable && overflows;
    }
    onIndexableChanged: Qt.callLater(syncIndex)
    onOverflowsChanged: Qt.callLater(syncIndex)

    function itemKey(item) {
        return (item.library ?? "") + ":" + (item.id ?? item.name ?? item.title ?? "");
    }

    // An item added, removed or moved within the shown list goes to the view as that edit, so it animates;
    // anything else replaces the rows at once.
    function applyItems() {
        const model = shown?.rowModel;
        const sameView = viewKey === shownKey;
        shownKey = viewKey;
        if (!model || !sameView || shownItems.length === 0 || items.length === 0) {
            shownItems = items;
            return;
        }
        const to = items.map(itemKey);
        const edit = new Set(to).size === to.length ? Catalog.diff(shownItems.map(itemKey), to) : null;
        if (!edit || !(edit.move || edit.remove === 0 || edit.insert.length === 0)) {
            shownItems = items;
            return;
        }
        rowEdit = (edit.move ? 1 : Math.max(edit.remove, edit.insert.length)) <= editMax;
        if (edit.move)
            model.move(edit.move[0], edit.move[1], 1);
        else if (edit.remove > 0)
            model.remove(edit.at, edit.remove);
        else
            model.insert(edit.at, edit.insert.map(() => ({
                        "group": ""
                    })));
        shownItems = items;
        // the view starts its transitions while laying out, so the edit flag has to hold until then
        shown.forceLayout();
        rowEdit = false;
    }
    onItemsChanged: applyItems()
    onViewKeyChanged: {
        topRow = 0;
        applyItems();
    }
    Component.onCompleted: {
        shownKey = viewKey;
        shownItems = items;
    }

    onLibraryShownChanged: CatalogService.openedLibrary(libraryShown)

    function setOptions(next) {
        if (savedView) {
            UiConfig.updateSavedView(savedView.id, {
                "options": next
            });
            return;
        }
        UiConfig.setPageOptions(context.kind, pageItem, next);
    }

    function sortBy(key) {
        setOptions(Object.assign({}, options, key === options.sort ? {
            "descending": !options.descending
        } : {
            "sort": key,
            "descending": false
        }));
    }

    function clearSearch() {
        // through the field, as Escape does, so the field and the list agree
        const field = Router.pageSearch as ScopedSearch;
        if (field)
            field.text = "";
        filterText = "";
    }

    // the tab in use; the content slides in from the side of a newly picked one
    readonly property string shownTab: UiConfig.libraryTab
    property string slidFrom: ""
    onShownTabChanged: {
        const was = UiConfig.libraryTabs.indexOf(slidFrom);
        const now = UiConfig.libraryTabs.indexOf(shownTab);
        slidFrom = shownTab;
        if (was < 0 || now < 0 || root.page !== "collection" || !Theme.animationsEnabled)
            return;
        tabSlide.from = (now > was ? 1 : -1) * (I18n.isRtl ? -1 : 1) * Theme.spacingXL;
        tabSlide.restart();
    }

    // a Library tab is the same route: no history step, an empty field and the list from the top
    function pickLibraryTab(tab) {
        if (tab === UiConfig.libraryTab)
            return;
        clearSearch();
        SettingsData.libraryTab = tab;
        const scroll = Router.pageScroll;
        if (scroll) {
            scroll.pending = -1;
            scroll.view.contentY = scroll.view.originY;
        }
    }

    function clearFilters() {
        clearSearch();
        const cleared = {};
        for (const key of Object.keys(options.filters ?? {}))
            cleared[key] = typeof options.filters[key] === "boolean" ? false : "";
        const before = ruled ? options : null;
        const target = {
            "kind": context.kind,
            "itemId": pageItem,
            "allScope": false,
            "view": savedView?.id ?? ""
        };
        setOptions(Object.assign({}, options, {
            "filters": cleared,
            "rules": {
                "match": "all",
                "list": []
            }
        }));
        if (before)
            Router.offerUndo(I18n.tr("Filters cleared", "toast after clearing a page's filter rules"), UiConfig.optionsUndo(target, before));
    }

    function emptyTitle() {
        switch (type) {
        case "albums":
            return I18n.tr("No albums", "browse page empty state");
        case "artists":
            return I18n.tr("No artists", "browse page empty state");
        case "playlists":
            return I18n.tr("No playlists", "browse page empty state");
        case "genres":
            return I18n.tr("No genres", "browse page empty state");
        }
        return I18n.tr("No tracks", "browse page empty state");
    }

    function addToHome() {
        UiConfig.setSurface("home", {
            "zones": {
                "shelves": homeShelves.concat([
                    {
                        "type": context.shelf.type,
                        "options": {
                            "source": context.shelf.id
                        }
                    }
                ])
            }
        });
    }

    // a shortcut on the Playlists page to one of the collection pages
    component CollectionTile: StyledButton {
        id: tile
        property string accent
        property string iconName
        readonly property var pair: Theme.accent(accent)

        width: PlayerMetrics.tileSizeS
        height: width + PlayerMetrics.gridCaptionHeight
        // no stack: the surface starts one inset above the plate, like a track's
        topInset: PlayerMetrics.tileStackRoom
        radius: Theme.cornerRadiusL
        color: "transparent"
        Accessible.role: Accessible.Link
        Accessible.name: text

        StateLayer {
            anchors.margins: feedback.inset
            anchors.topMargin: PlayerMetrics.tileStackRoom + feedback.inset
            control: tile
            stateColor: Theme.onSurface
        }

        DPressFeedback {
            id: feedback
            control: tile
        }

        // the icon sits on the plate's resting box, so it stays put while a press draws the plate in
        Item {
            x: PlayerMetrics.tileInset
            y: x + PlayerMetrics.tileStackRoom
            width: tile.width - PlayerMetrics.tileInset * 2
            height: width

            Rectangle {
                anchors.fill: parent
                anchors.margins: feedback.inset
                radius: Theme.cornerRadiusL
                color: tile.pair?.container ?? Theme.secondaryContainer
            }

            DIcon {
                anchors.centerIn: parent
                name: tile.iconName
                filled: true
                size: Theme.iconSizeLarge
                color: tile.pair?.onContainer ?? Theme.onSecondaryContainer
            }
        }

        StyledText {
            x: PlayerMetrics.tileInset
            y: tile.width + PlayerMetrics.tileStackRoom
            width: tile.width - PlayerMetrics.tileInset * 2
            text: tile.text
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
        }
    }

    component Header: Column {
        id: pageHeader
        // the list under this header, for its sort button; none on pages without one
        readonly property TrackList sortList: root.shown as TrackList
        readonly property bool shuffleShown: root.type === "tracks" && root.items.length > 0 && !root.editing && root.options.shuffleButton !== false
        width: parent?.width ?? 0
        spacing: Theme.spacingS
        bottomPadding: Theme.spacingM

        PageHeader {
            title: root.context.title
            searchPlaceholder: root.searchPlaceholder
            searchText: root.filterText
            onSearchEdited: text => root.filterText = text
            editable: true
            editing: root.editing
            onEditRequested: Router.editing = true
            onDone: Router.editing = false
            onResetRequested: (editorLoader.item as PageEditor)?.reset()
            subtitle: {
                const count = root.ruled ? I18n.tr("%1 of %2", "browse page count on a filtered page, %2 is the whole count with its noun: 312 of 1105 tracks").arg(root.items.length).arg(Phrases.count(root.type, root.unruledCount)) : Phrases.count(root.type, root.items.length);
                return root.type === "tracks" && CatalogService.tracksLoading ? I18n.tr("%1, loading more…", "browse page item count while tracks still load").arg(count) : count;
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.isPlaylists
                text: I18n.tr("Import", "button that imports a file")
                iconName: "file_open"
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: Router.prompt(I18n.tr("Import playlist", "playlists page action"), "~/", I18n.tr("Import", "button that imports a file"), path => PlayerService.importPlaylist(Paths.expandTilde(path), id => Router.go("playlist", id)), I18n.tr("File (.m3u, .m3u8 or .pls)", "playlist import path field"))
            }

            DButtonGroup {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.page === "favorites" && root.favoriteTabs.length > 1
                size: "small"
                model: root.favoriteTabs.map(t => UiConfig.typeLabel(t))
                currentIndex: root.favoriteTabs.indexOf(root.favoritesType)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        root.pickedFavorites = root.favoriteTabs[index];
                }
            }

            DIconButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.context.shelf !== undefined
                iconName: "dashboard_customize"
                enabled: root.context.shelf !== undefined && !root.onHome
                tooltipText: enabled ? I18n.tr("Add to home", "page header action adding a home shelf") : I18n.tr("Already on home", "an item that is already a home shelf")
                Accessible.name: tooltipText
                onClicked: root.addToHome()
            }
        }

        DTabBar {
            objectName: "libraryTabs"
            // room for the focus ring, which the list view's clip would cut off
            readonly property real inset: Theme.focusRingOffset + Theme.focusRingWidth
            x: I18n.isRtl ? 0 : inset
            width: parent.width - inset
            visible: root.page === "collection"
            showIcons: false
            equalWidthTabs: false
            spacing: 0
            model: UiConfig.libraryTabs.map(t => ({
                        "text": UiConfig.typeLabel(t)
                    }))
            currentIndex: UiConfig.libraryTabs.indexOf(UiConfig.libraryTab)
            onTabClicked: index => root.pickLibraryTab(UiConfig.libraryTabs[index])
        }

        // built only while editing: a hidden editor still re-evaluated on every tab switch
        Loader {
            id: editorLoader
            width: parent.width
            active: root.editing
            visible: active

            sourceComponent: PageEditor {
                id: editor
                sheetHost: root
                kind: root.context.kind
                itemId: root.pageItem
                filterable: true
                type: root.type
                scopeThis: root.context.scope?.[0] ?? ""
                scopeAll: root.context.scope?.[1] ?? ""
                layouts: root.type === "tracks" ? ["list", "compact"] : ["list", "grid", "compact"]
                sorts: root.context.sort ? [] : UiConfig.sortChoices(root.type)
                itemType: root.kind
                savedView: root.savedView
                sectionsKind: root.page === "favorites" ? "favorites" : root.context.kind
                tabs: root.page === "favorites" ? UiConfig.pageOptions("favorites", "").sections.map(s => s.type) : []
                currentTab: root.favoritesType
                onTabPicked: tab => root.pickedFavorites = tab
                onRenameRequested: Router.prompt(I18n.tr("Rename page", "custom page action"), root.savedView.name, I18n.tr("Save", "dialog confirm button"), name => UiConfig.updateSavedView(root.savedView.id, {
                        "name": name
                    }))
                onDuplicateRequested: {
                    const view = root.savedView;
                    const id = UiConfig.saveView(I18n.tr("%1 (copy)", "name of a duplicated custom page").arg(view.name), view.type, UiConfig.savedViewOptions(view));
                    if (view.icon)
                        UiConfig.updateSavedView(id, {
                            "icon": view.icon
                        });
                    UiConfig.pin("view", id);
                    Router.editPage("view", id);
                }
                onDeleteRequested: {
                    const id = root.savedView.id;
                    Router.forget("view", id);
                    UiConfig.deleteSavedView(id);
                    Router.leave();
                }

                SettingsToggleRow {
                    visible: root.type === "playlists"
                    text: I18n.tr("Group by location", "page edit mode: playlists under On this device and On <server>")
                    checked: editor.options.group === "location"
                    onToggled: value => editor.apply({
                            "group": value ? "location" : ""
                        })
                }

                SettingsToggleRow {
                    visible: root.page === "artists" && root.itemId === ""
                    text: I18n.tr("Subscriptions", "artists page section and page: the artists followed on a service")
                    checked: editor.options.subscriptions !== false
                    onToggled: value => editor.apply({
                            "subscriptions": value
                        })
                }

                SettingsToggleRow {
                    visible: root.isPlaylists
                    text: I18n.tr("Collection tiles", "page edit mode: Favorites, Most played, History and Downloads as tiles above the playlists")
                    checked: editor.options.collectionTiles === true
                    onToggled: value => editor.apply({
                            "collectionTiles": value
                        })
                }
            }
        }

        Flow {
            width: parent.width
            visible: root.collectionTiles
            spacing: Theme.spacingM

            CollectionTile {
                accent: "pink"
                iconName: "favorite"
                text: UiConfig.pageLabel("favorites")
                onClicked: Router.go("favorites")
            }
            CollectionTile {
                accent: "green"
                iconName: "trending_up"
                text: UiConfig.pageLabel("mostPlayed")
                onClicked: Router.go("mostPlayed")
            }
            CollectionTile {
                accent: "blue"
                iconName: "history"
                text: UiConfig.pageLabel("history")
                onClicked: Router.go("history")
            }
            CollectionTile {
                visible: root.hasServer
                accent: "purple"
                iconName: "download"
                text: I18n.tr("Downloads", "the offline downloads: page, settings tab")
                onClicked: Router.openSettings("downloads")
            }
        }

        Loader {
            id: subscriptions
            width: parent.width
            active: root.subscriptionsOn
            visible: active && ((item as Shelf)?.hasContent ?? false)

            sourceComponent: Shelf {
                shelf: ({
                        "type": "subscriptions",
                        "options": ({})
                    })
                title: I18n.tr("Subscriptions", "artists page section and page: the artists followed on a service")
            }
        }

        StyledText {
            visible: subscriptions.visible
            width: parent.width
            topPadding: Theme.spacingM
            text: I18n.tr("All artists", "artists page: heading of the whole list under the Subscriptions section")
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.primary
        }

        TrackListHeaderRow {
            list: pageHeader.sortList
            visible: pageHeader.shuffleShown || (pageHeader.sortList?.sortMenu ?? false)

            DButton {
                visible: pageHeader.shuffleShown
                text: I18n.tr("Shuffle all", "tracks page action")
                iconName: "shuffle"
                onClicked: PlayerService.shuffleTracks(root.items, root.playContext, root.filtered)
            }
        }

        EmptyState {
            width: parent.width
            visible: root.showEmpty
            iconName: {
                if (root.narrowed)
                    return "search_off";
                if (root.noMusic)
                    return "library_music";
                return UiConfig.pageIcon(root.page === "favorites" || root.page === "mostPlayed" ? root.page : root.type);
            }
            title: {
                if (root.narrowed)
                    return "";
                if (root.noMusic)
                    return I18n.tr("No music", "home empty state title when no library is set up");
                return root.page === "favorites" || root.page === "mostPlayed" ? "" : root.emptyTitle();
            }
            text: {
                if (root.narrowed)
                    return I18n.tr("Nothing matches these filters.", "browse empty state");
                if (root.noMusic)
                    return I18n.tr("Add a music folder or server.", "home empty state when no library is set up");
                if (root.page === "favorites")
                    return I18n.tr("No favorites. Use the heart to add some.", "favorites empty state");
                if (root.page === "mostPlayed")
                    return I18n.tr("Nothing played yet.", "history and most played empty state");
                return "";
            }
            actionText: {
                if (root.narrowed)
                    return I18n.tr("Clear filters", "browse empty state action");
                return root.noMusic ? I18n.tr("Add library", "libraries settings primary action") : "";
            }
            actionIcon: root.narrowed ? "filter_alt_off" : "add"
            onActionClicked: root.narrowed ? root.clearFilters() : Router.addLibrary()
        }
    }

    // One header for every tab and layout: the views reserve its room and it follows their scroll, so a tab switch
    // swaps only the content. Wheel input over it reaches the view below, which is the same size.
    Item {
        id: headerLayer
        z: 1
        width: parent.width
        height: parent.height
        clip: true

        // a carousel in the header sends its vertical wheel to the list below
        function forwardWheel(event) {
            root.view?.forwardWheel(event);
        }
        function forwardWheelEnd() {
            root.view?.forwardWheelEnd();
        }

        // the tiles of a shelf reach into the page padding, so the layer spans the page
        Header {
            id: pageTop
            x: PlayerMetrics.pagePadding
            width: headerLayer.width - PlayerMetrics.pagePadding * 2
            y: root.view ? root.view.originY - root.view.contentY : 0
        }
    }

    Loader {
        id: content
        asynchronous: root.page === "collection"
        anchors.fill: parent
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        sourceComponent: root.options.layout === "grid" ? gridComponent : root.type === "tracks" ? tracksComponent : listComponent
        transform: Translate {
            id: shift
        }

        // the new tab's content slides in from the picked tab's side; the content is already laid out
        ParallelAnimation {
            id: tabSlide
            property real from: 0
            running: false

            NumberAnimation {
                target: shift
                property: "x"
                from: tabSlide.from
                to: 0
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
            NumberAnimation {
                target: content
                property: "opacity"
                from: 0
                to: 1
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
    }

    Component {
        id: tracksComponent

        TrackList {
            id: browseList
            tracks: root.items
            context: root.playContext
            lines: root.options.lines
            lineOptions: root.options.lineOptions ?? ({})
            layout: root.options.layout
            sortable: true
            endInset: root.indexWidth
            sortKey: root.savedView && root.options.sort === "random" ? "" : root.options.sort
            descending: root.options.descending
            sectionNames: root.groupNames
            ranked: root.savedView !== null && root.options.ranked === true
            showArt: !ranked
            playsOne: root.savedView !== null && root.options.click === "one"
            header: Component {
                Item {
                    height: pageTop.height
                }
            }
            onSortRequested: key => root.sortBy(key)
            onColumnsResized: sizes => UiConfig.setColumnSizes(sizes, root.context.kind, root.pageItem, root.savedView, root.editing && Router.editScope === 1 && (root.context.scope?.[0] ?? "") !== "")
        }
    }

    Component {
        id: listComponent

        DListView {
            id: list
            // unset, the view makes the first item current as items arrive, and that item takes the focus
            currentIndex: -1
            reuseItems: true
            readonly property PageScroll _scroll: PageScroll {
                view: list
            }
            clip: true
            spacing: Theme.groupedListGap
            bottomMargin: PlayerMetrics.pagePadding + (root.isPlaylists ? fab.height + Theme.spacingL : 0)
            readonly property alias rowModel: rowModel
            displaced: DListMotion.Displaced {
                active: root.rowEdit
            }
            move: DListMotion.Move {
                active: root.rowEdit
            }
            add: DListMotion.Add {
                active: root.rowEdit
            }
            remove: DListMotion.Remove {
                active: root.rowEdit
            }
            model: RowModel {
                id: rowModel
                rows: root.shownItems.length
                groups: root.groupNames
            }
            header: Item {
                width: list.width
                height: pageTop.height
            }
            // a footer, not bottomMargin: the view's wheel stops at the content's end and never reaches a margin
            footer: Item {
                width: list.width
                height: Router.pageEndInset
            }
            section.property: root.groupNames.length > 0 ? "group" : ""
            section.delegate: StyledText {
                required property string section
                x: I18n.isRtl ? root.indexWidth : 0
                width: list.width - root.indexWidth
                topPadding: Theme.spacingL
                bottomPadding: Theme.spacingS
                text: section
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: Theme.primary
            }

            delegate: MediaRow {
                id: row
                required property int index
                readonly property var live: root.shownItems[index]
                // a removed row (index -1) keeps its item while it leaves; a shorter list reaches the rows a moment
                // before the count drops
                property var held: root.vanishing
                readonly property var modelData: live ?? held
                onLiveChanged: {
                    if (live !== undefined)
                        held = live;
                }
                // DListView hides removed rows, also while their remove transition runs
                property bool leaving: false
                ListView.onRemove: leaving = list.remove.enabled
                // a row pooled after its remove transition would otherwise stay, transparent but clickable
                ListView.onPooled: {
                    leaving = false;
                    visible = false;
                }
                // the remove transition left it at the end edge
                ListView.onReused: x = Qt.binding(() => I18n.isRtl ? root.indexWidth : 0)
                onVisibleChanged: {
                    if (leaving && !visible && opacity > 0)
                        visible = true;
                }
                x: I18n.isRtl ? root.indexWidth : 0
                width: list.width - root.indexWidth
                kind: root.kind
                item: modelData
                lines: root.options.lines
                compact: root.options.layout === "compact"
                firstInGroup: index === 0 || root.groupNames[index - 1] !== root.groupNames[index]
                lastInGroup: index === root.shownItems.length - 1 || root.groupNames[index + 1] !== root.groupNames[index]
            }
        }
    }

    Component {
        id: gridComponent

        DGridView {
            id: grid
            // unset, the view makes the first item current as items arrive, and that item takes the focus
            currentIndex: -1
            reuseItems: true
            readonly property PageScroll _scroll: PageScroll {
                view: grid
            }
            readonly property CountWidth countWidth: CountWidth {
                item: grid
            }
            readonly property int columnCount: Math.max(1, Math.floor((countWidth.width - root.indexWidth) / root.tileWidth))
            clip: true
            cellWidth: Math.floor((width - root.indexWidth) / columnCount)
            cellHeight: cellWidth + (root.options.tileSize === "l" ? PlayerMetrics.gridCaptionHeightL : PlayerMetrics.gridCaptionHeight)
            bottomMargin: root.isPlaylists ? fab.height + Theme.spacingL : 0
            readonly property alias rowModel: rowModel
            displaced: DListMotion.Displaced {
                axes: "x,y"
                active: root.rowEdit
            }
            move: DListMotion.Move {
                axes: "x,y"
                active: root.rowEdit
            }
            add: DListMotion.Add {
                active: root.rowEdit
            }
            remove: DListMotion.Remove {
                active: root.rowEdit
            }
            model: RowModel {
                id: rowModel
                rows: root.shownItems.length
            }
            header: Item {
                width: grid.width
                height: pageTop.height
            }
            footer: Item {
                width: grid.width
                height: Router.pageEndInset
            }

            delegate: MediaTile {
                required property int index
                readonly property var live: root.shownItems[index]
                // a removed tile (index -1) keeps its item while it leaves
                property var held: root.vanishing
                readonly property var modelData: live ?? held
                onLiveChanged: {
                    if (live !== undefined)
                        held = live;
                }
                // a pooled tile holds still, and a remove transition leaves it faded or shrunk
                GridView.onPooled: {
                    placed = false;
                    visible = false;
                }
                GridView.onReused: {
                    visible = true;
                    opacity = 1;
                    scale = 1;
                    Qt.callLater(() => placed = true);
                }
                width: grid.cellWidth
                height: grid.cellHeight
                tileSize: root.options.tileSize ?? "m"
                kind: root.kind
                item: modelData
                lines: root.options.lines
                onActivated: PlayerService.playTracks(root.items, index, root.playContext)
            }
        }
    }

    DLetterIndex {
        id: letterIndex
        visible: opacity > 0
        opacity: root.indexShown ? 1 : 0
        model: root.letters
        position: root.topRow
        view: root.view
        // inside the view's reserved width, so the scroll bar in the page's gutter never covers it
        x: I18n.isRtl ? PlayerMetrics.pagePadding : parent.width - PlayerMetrics.pagePadding - width
        // below the header, which scrolls away with the content
        y: Math.max(Theme.spacingXS, (root.view?.headerItem?.height ?? 0) - ((root.view?.contentY ?? 0) - (root.view?.originY ?? 0)))
        height: Math.max(0, parent.height - y - Theme.spacingXS - (root.isPlaylists ? fab.height + Theme.spacingL : 0))
        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
        onPicked: first => {
            if (root.shown?.positionAt)
                root.shown.positionAt(first);
            else
                root.view.positionViewAtIndex(first, ListView.Beginning);
            // a grid row holds several letters; the picked one stays current until the next scroll
            root.topRow = first;
        }
    }

    DFab {
        id: fab
        visible: root.isPlaylists && !root.editing
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL + Router.pageEndInset
        text: I18n.tr("New playlist", "action and dialog that create a playlist")
        iconName: "add"
        onClicked: newPlaylist.show()
    }

    NewPlaylistDialog {
        id: newPlaylist
        host: root
    }
}
