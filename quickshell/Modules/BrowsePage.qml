pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings

// Every browse view: Library and Favorites with their tabs, albums, artists, tracks, playlists, genres, most played, a
// genre, a library's lists, recently added albums and saved views. The page top stays above the list; a tab's list
// is built on its first visit and kept, so going back to it only shows it.
Item {
    id: root

    // the route this page shows; a kept page is given its own and stays on it while another one shows
    property string page: Router.page
    property string itemId: Router.itemId
    readonly property bool current: page === Router.page && itemId === Router.itemId

    readonly property bool tabbed: page === "collection" || page === "favorites"
    readonly property var tabSections: !tabbed ? [] : page === "collection" ? UiConfig.librarySections : UiConfig.pageOptions(page, "").sections
    // through strings, so a layout write that leaves the tabs alone rebuilds neither them nor their lists
    readonly property string tabList: tabSections.filter(s => !s.hidden).map(s => s.type).join(",")
    readonly property var tabs: tabbed ? tabList.split(",") : []
    readonly property string listKeys: tabSections.map(s => s.type).sort().join(",")
    property string pickedFavorites: ""
    readonly property string picked: page === "collection" ? UiConfig.libraryTab : pickedFavorites
    readonly property string tab: tabs.indexOf(picked) >= 0 ? picked : tabs[0] ?? ""
    // the list on screen: the wanted one once it is built
    property string shownList: ""
    // a BrowseList, or the SourcesPage that answers like one
    property var list: null
    readonly property string type: list?.type ?? ""
    readonly property var items: list?.items ?? []
    readonly property bool offersShelf: list !== null && list.context.shelf !== undefined

    readonly property bool editing: Router.editing && current

    // what the header's search field holds; a new page starts unfiltered
    property string filterText: ""
    property int shuffleSeed: Date.now() % 1000000007
    // a kept page starts each visit unfiltered, like a new one
    onCurrentChanged: {
        if (!current)
            return;
        filterText = "";
        shuffleSeed = Date.now() % 1000000007;
    }

    property string slidFrom: ""
    onTabChanged: slideTab()

    function showList(key: string, built: var): void {
        const first = list === null;
        shownList = key;
        list = built;
        // the page's first list follows the route, also back to where it was scrolled
        if (!first)
            list.startAtTop(current);
        slideTab();
    }

    // waits for the tab's list, and for the picked tab where the list stays
    function slideTab(): void {
        if (shownList !== tab || slidFrom === tab)
            return;
        const order = tabSections.map(s => s.type);
        const was = order.indexOf(slidFrom);
        const now = order.indexOf(tab);
        slidFrom = tab;
        if (was < 0 || now < 0 || !Theme.animationsEnabled)
            return;
        list.slide((now > was ? 1 : -1) * (I18n.isRtl ? -1 : 1) * Theme.spacingXL);
    }

    // a tab is the same route: no history step, an empty field and the list from the top
    function pickTab(picked: string): void {
        if (picked === tab || tabs.indexOf(picked) < 0)
            return;
        filterText = "";
        if (page === "collection")
            SettingsData.libraryTab = picked;
        else
            pickedFavorites = picked;
    }

    PageHeader {
        id: pageTop
        x: PlayerMetrics.pagePadding
        width: root.width - PlayerMetrics.pagePadding * 2
        title: root.list?.context.title ?? ""
        tabs: root.tabs.map(t => ({
                    "value": t,
                    "text": UiConfig.typeLabel(t)
                }))
        currentTab: root.tab
        onTabPicked: tab => root.pickTab(tab)
        searchPlaceholder: root.list?.searchPlaceholder ?? ""
        searchText: root.filterText
        onSearchEdited: text => root.filterText = text
        editable: true
        onEditRequested: Router.editing = true
        subtitle: {
            const list = root.list;
            if (!list || list.countless === true)
                return "";
            const count = list.ruled ? I18n.tr("%1 of %2", "browse page count on a filtered page, %2 is the whole count with its noun: 312 of 1105 tracks").arg(list.items.length).arg(Phrases.count(list.type, list.unruledCount)) : Phrases.count(list.type, list.itemCount);
            return list.type === "tracks" && (CatalogService.tracksLoading || CatalogService.ordering) ? I18n.tr("%1, loading more…", "browse page item count while tracks still load").arg(count) : count;
        }

        // the list's own buttons, up here while the header has room, else above the list
        readonly property BrowseList shownBrowse: root.list as BrowseList
        readonly property bool shuffles: shownBrowse?.shuffleShown ?? false
        readonly property bool sorts: shownBrowse?.sortList?.sortMenu ?? false
        extraWidth: (shuffles ? headerShuffle.implicitWidth : 0) + (sorts ? headerSort.width : 0) + (shuffles && sorts ? Theme.spacingS : 0)
        extras: [
            DButton {
                id: headerShuffle
                objectName: "headerShuffle"
                anchors.verticalCenter: parent?.verticalCenter
                visible: pageTop.shuffles
                buttonHeight: Theme.buttonHeightS
                text: I18n.tr("Shuffle all", "tracks page action")
                iconName: "shuffle"
                onClicked: pageTop.shownBrowse?.shuffleAll()
            },
            TrackSortButton {
                id: headerSort
                anchors.verticalCenter: parent?.verticalCenter
                list: pageTop.shownBrowse?.sortList ?? null
                visible: pageTop.sorts
                maximumWidth: pageTop.width / 2
            }
        ]

        DIconButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.offersShelf
            iconName: "dashboard_customize"
            enabled: root.offersShelf && !root.list.onHome
            tooltipText: enabled ? I18n.tr("Add to home", "page header action adding a home shelf") : I18n.tr("Already on home", "an item that is already a home shelf")
            Accessible.name: tooltipText
            onClicked: root.list.addToHome()
        }
    }

    Item {
        id: body
        anchors.top: pageTop.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom

        Repeater {
            id: lists
            model: root.listKeys.split(",")

            Loader {
                id: loader
                required property string modelData
                readonly property bool wanted: modelData === root.tab
                readonly property bool shown: modelData === root.shownList
                // PageScroll leaves the list of another tab alone by it
                objectName: shown || root.list === null ? "" : "hiddenTab"
                active: false
                // the page's first list comes with it; another tab's is built while the old one still shows
                asynchronous: root.list !== null
                visible: shown
                enabled: shown
                onWantedChanged: show()
                onStatusChanged: show()
                Component.onCompleted: show()

                function show(): void {
                    if (!wanted)
                        return;
                    active = true;
                    if (status === Loader.Ready && root.list !== item)
                        root.showList(modelData, item);
                }

                // a hidden list would still lay out on every resize
                Binding on width {
                    when: loader.visible || loader.status !== Loader.Ready
                    value: body.width
                    restoreMode: Binding.RestoreNone
                }
                Binding on height {
                    when: loader.visible || loader.status !== Loader.Ready
                    value: body.height
                    restoreMode: Binding.RestoreNone
                }

                sourceComponent: modelData === "sources" ? sourcesTab : listTab

                Component {
                    id: sourcesTab

                    SourcesPage {
                        filterText: loader.shown ? root.filterText : ""
                        onFilterCleared: root.filterText = ""
                    }
                }

                Component {
                    id: listTab

                    BrowseList {
                        page: root.page
                        itemId: root.itemId
                        tab: loader.modelData
                        filterText: loader.shown ? root.filterText : ""
                        shuffleSeed: root.shuffleSeed
                        fabRoom: fab.height + Theme.spacingL
                        onFilterCleared: root.filterText = ""
                        actionsInPageHeader: pageTop.extraFits
                    }
                }
            }
        }
    }

    DFab {
        id: fab
        objectName: "newPlaylist"
        visible: root.list?.isPlaylists ?? false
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

    PageEditor {
        id: sheet
        readonly property var viewed: root.list
        readonly property var groupChoices: viewed?.savedView ? UiConfig.groupChoices(viewed.type) : []
        readonly property bool tracksView: viewed?.savedView != null && viewed.type === "tracks"

        shown: root.editing
        kind: viewed?.context.kind ?? ""
        itemId: viewed?.pageItem ?? ""
        type: viewed?.type ?? "tracks"
        layouts: type === "sources" ? [] : type === "tracks" ? ["list", "compact"] : ["list", "grid", "compact"]
        fixedLines: viewed?.mostPlayed ? ["playCount"] : []
        savedView: viewed?.savedView ?? null
        sectionsKind: !viewed ? "" : viewed.tab !== "" ? root.page : viewed.context.kind
        sectionsResolve: root.page === "collection" ? list => UiConfig.resolveLibraryTabs(list, UiConfig.windowNavigation) : null
        onRenameRequested: Router.prompt(I18n.tr("Rename page", "custom page action"), savedView.name, I18n.tr("Save", "dialog confirm button"), name => UiConfig.updateSavedView(savedView.id, {
                "name": name
            }))
        onDuplicateRequested: {
            const view = savedView;
            const id = UiConfig.saveView(I18n.tr("%1 (copy)", "name of a duplicated custom page").arg(view.name), view.type, UiConfig.savedViewOptions(view));
            if (view.icon)
                UiConfig.updateSavedView(id, {
                    "icon": view.icon
                });
            UiConfig.pin("view", id);
            Router.editPage("view", id);
        }
        onDeleteRequested: {
            const id = savedView.id;
            Router.forget("view", id);
            UiConfig.deleteSavedView(id);
            Router.leave();
        }

        SettingsToggleRow {
            visible: sheet.type === "playlists"
            text: I18n.tr("Group by location", "page options: playlists under On this device and On <server>")
            checked: sheet.options.group === "location"
            onToggled: value => sheet.apply({
                    "group": value ? "location" : ""
                })
        }

        SettingsToggleRow {
            visible: root.list?.isArtists ?? false
            text: I18n.tr("Subscriptions", "artists page section and page: the artists followed on a service")
            checked: sheet.options.subscriptions !== false
            onToggled: value => sheet.apply({
                    "subscriptions": value
                })
        }

        SettingsToggleRow {
            visible: root.list?.isPlaylists ?? false
            text: I18n.tr("Collection tiles", "page options: Favorites, Most played, History and Downloads as tiles above the playlists")
            checked: sheet.options.collectionTiles === true
            onToggled: value => sheet.apply({
                    "collectionTiles": value
                })
        }

        SettingsRow {
            visible: sheet.savedView !== null
            title: I18n.tr("Limit", "custom page option: how many items the page keeps")

            DDropdown {
                id: limitDropdown
                anchors.verticalCenter: parent?.verticalCenter
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: [0].concat(UiConfig.pageLimits).map(n => UiConfig.limitLabel(n))
                optionValues: [0].concat(UiConfig.pageLimits).map(n => String(n))
                onValueChanged: value => sheet.apply({
                        "limit": Number(value) > 0 ? Number(value) : undefined
                    })
            }

            Binding {
                target: limitDropdown
                property: "currentValue"
                value: String(sheet.options.limit ?? 0)
            }
        }

        SettingsRow {
            visible: sheet.groupChoices.length > 1 && sheet.options.layout !== "grid"
            title: I18n.tr("Group by", "custom page option: section headers in the list")

            DDropdown {
                id: groupDropdown
                anchors.verticalCenter: parent?.verticalCenter
                dropdownWidth: SettingsMetrics.dropdownWidth
                emptyText: UiConfig.groupLabel("")
                options: sheet.groupChoices.map(g => UiConfig.groupLabel(g))
                optionValues: sheet.groupChoices
                onValueChanged: value => sheet.apply({
                        "group": value === "" ? undefined : value
                    })
            }

            Binding {
                target: groupDropdown
                property: "currentValue"
                value: sheet.groupChoices.indexOf(sheet.options.group ?? "") >= 0 ? sheet.options.group ?? "" : ""
            }
        }

        SettingsButtonGroupRow {
            visible: sheet.tracksView
            text: I18n.tr("Click plays", "custom page option: what a click on a track plays")
            model: [I18n.tr("The list", "custom page option: a click plays the whole list from the track"), I18n.tr("Only the track", "custom page option: a click plays just that track")]
            currentIndex: sheet.options.click === "one" ? 1 : 0
            onSelectionChanged: (index, selected) => {
                if (selected)
                    sheet.apply({
                        "click": index === 1 ? "one" : undefined
                    });
            }
        }

        SettingsToggleRow {
            visible: sheet.tracksView
            text: I18n.tr("Number the rows", "custom page option: rank numbers in place of covers")
            checked: sheet.options.ranked === true
            onToggled: value => sheet.apply({
                    "ranked": value ? true : undefined
                })
        }

        SettingsToggleRow {
            visible: sheet.tracksView
            text: I18n.tr("Shuffle button", "custom page option: the Shuffle all button above the list")
            checked: sheet.options.shuffleButton !== false
            onToggled: value => sheet.apply({
                    "shuffleButton": value ? undefined : false
                })
        }
    }
}
