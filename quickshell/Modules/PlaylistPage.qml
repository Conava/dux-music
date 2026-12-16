pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format
import "../Services/Catalog.js" as Catalog

Item {
    id: root

    property bool reordering: false
    // after "Reorder tracks" the list shows the playlist's order until the user sorts or leaves; the saved sort
    // stays
    property bool playlistOrder: false
    property string filterText: ""
    readonly property bool filtering: filterText.trim() !== ""

    // the window sets it at creation
    property string itemId
    readonly property string playlistId: itemId
    readonly property var catalogPlaylist: PlayerService.playlist(playlistId)
    // the answer of catalog.playlist for a playlist outside the library; null until it arrives or when it fails
    property var livePlaylist: null
    // {error, code} when the library couldn't answer
    property var liveFailure: null
    // the same for the tracks of a listed playlist
    property var tracksFailure: null
    readonly property string libraryId: playlistId.slice(0, Math.max(0, playlistId.indexOf(":")))
    readonly property bool liveCapable: CatalogService.enabledLibrary(libraryId) && PlayerService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool missing: PlayerService.playlistMissing(playlistId)
    readonly property var listFailure: !catalogPlaylist && !missing ? PlaylistService.listFailures[libraryId] ?? null : null
    // the id to ask the library for: only once the playlists are known not to hold it, or couldn't be listed
    readonly property string liveKey: !catalogPlaylist && liveCapable && (missing || listFailure !== null) ? playlistId : ""
    readonly property var playlist: catalogPlaylist ?? (livePlaylist?.id === playlistId ? livePlaylist : null)
    // read-only and not stored: nothing here edits the playlist
    readonly property bool live: !catalogPlaylist && playlist !== null
    readonly property var context: ({
            "type": "playlist",
            "id": root.playlist?.id ?? "",
            "name": root.playlist?.name ?? ""
        })
    readonly property bool server: playlist?.kind === "server"
    // in playlist order, each with its `position`, so a sorted view still edits the right entries
    readonly property var tracks: {
        const items = playlist?.items ?? [];
        const out = [];
        for (let i = 0; i < items.length; i++) {
            const t = live ? items[i] : CatalogService.track(items[i]);
            if (t)
                out.push(Object.assign({}, t, {
                    "position": i
                }));
        }
        return out;
    }
    readonly property var shownTracks: {
        const tracks = Catalog.filterText(root.tracks, filterText);
        if (sortKey === "position")
            return sortDescending ? tracks.slice().reverse() : tracks;
        return CatalogService.refine(tracks, "tracks", {
            "sort": sortKey,
            "descending": sortDescending,
            "lines": options.lines,
            "lineOptions": options.lineOptions
        });
    }
    readonly property int libraryCount: tracks.map(t => t.library).filter((id, i, all) => all.indexOf(id) === i).length
    readonly property string serverName: PlayerService.libraryName(playlist?.library ?? "")
    // each playlist remembers its own sort and view
    readonly property var options: UiConfig.pageOptions("playlist", playlistId)
    readonly property string sortKey: playlistOrder ? "position" : options.sort
    readonly property bool sortDescending: !playlistOrder && options.descending
    readonly property bool editing: Router.editing
    readonly property bool loaded: playlist !== null && playlist.loaded !== false
    readonly property var failure: loaded ? null : playlist ? tracksFailure : liveCapable ? liveFailure : listFailure
    readonly property bool notFound: !playlist && (failure?.code === "notFound" || missing && !liveCapable)
    readonly property bool failed: failure !== null && !notFound
    readonly property bool loading: !loaded && !failed && !notFound
    // reordering edits the whole list at its full width
    readonly property bool sideBySide: options.detailLayout === "sideBySide" && !notFound && !reordering
    readonly property string reorderBlocker: PlayerService.whyNot("playlistReorder", playlist)

    // the cover the collage starts with, as PlaylistCover picks it
    readonly property var tintItem: {
        const cover = playlist?.cover ?? {
            "type": "auto"
        };
        if (cover.type === "shape")
            return null;
        if (cover.type === "art")
            return PlayerService.track(cover);
        return playlist?.loaded === false ? playlist.mosaic?.[0] ?? null : tracks[0] ?? null;
    }

    // a listed playlist fetches its tracks when opened, or once the playlists arrive after the page; a loaded one is
    // kept current by the playlists events
    readonly property string loadKey: catalogPlaylist && !catalogPlaylist.loaded ? playlistId : ""
    onLoadKeyChanged: loadTracks()

    onPlaylistIdChanged: {
        filterText = "";
        playlistOrder = false;
    }

    function loadTracks() {
        const key = loadKey;
        tracksFailure = null;
        if (key === "")
            return;
        PlaylistService.loadPlaylist(key, null, reply => {
            if (root?.loadKey === key)
                root.tracksFailure = reply;
        }, true);
    }

    // also runs once at creation: the key differs from the default then
    onLiveKeyChanged: loadLive()

    function loadLive() {
        const key = liveKey;
        livePlaylist = null;
        liveFailure = null;
        if (key === "")
            return;
        const cut = key.indexOf(":");
        OnlineCatalogService.playlist(key.slice(0, cut), key.slice(cut + 1), reply => {
            if (root?.liveKey !== key)
                return;
            if (reply.error) {
                root.liveFailure = reply;
                return;
            }
            if (!reply.live)
                return;
            root.livePlaylist = reply;
            if (reply.partial)
                DaemonBridge.notice(I18n.tr("Some tracks couldn't be loaded", "toast when a playlist of an online library loaded only in part"));
        });
    }

    function retry() {
        if (loadKey !== "")
            loadTracks();
        else if (liveKey !== "")
            loadLive();
        else
            PlaylistService.retryList(libraryId);
    }

    function sortBy(key) {
        const descending = key === sortKey && !sortDescending;
        playlistOrder = false;
        UiConfig.setPageOptions("playlist", playlistId, Object.assign({}, options, {
            "sort": key,
            "descending": descending
        }));
    }

    // drop tracks dragged from any list to add them here
    TrackDropArea {
        radius: PlayerMetrics.paneRadius
        enabled: root.playlist !== null && !root.live && Router.dragSource !== root.playlist?.id
        onDropped: PlayerService.reportSkipped(PlayerService.addToPlaylist(root.playlist.id, Router.dragTracks))
    }

    // under the hero in both views: the playlist's, and the one that reorders it
    component Top: DetailTop {
        layout: detail

        EmptyState {
            width: parent.width
            visible: root.notFound
            iconName: "search_off"
            title: I18n.tr("Not found", "page title when an album, artist or playlist doesn't exist")
        }

        EmptyState {
            width: parent.width
            visible: root.failed
            iconName: "cloud_off"
            title: I18n.tr("Couldn't load the playlist", "toast when a playlist's tracks can't be loaded")
            text: Phrases.reason(root.failure?.code, root.failure?.error)
            actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
            actionIcon: "refresh"
            onActionClicked: root.retry()
        }

        Row {
            visible: root.loading
            spacing: Theme.spacingM
            topPadding: Theme.spacingL

            DLoadingIndicator {
                anchors.verticalCenter: parent.verticalCenter
                size: Theme.iconSizeLarge
            }

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Loading", "something still waiting for data: the play button, a list")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }
        }

        StyledText {
            width: parent.width
            visible: root.loaded && (root.tracks.length === 0 || root.shownTracks.length === 0)
            text: root.tracks.length === 0 ? root.live ? I18n.tr("No tracks", "browse page empty state") : I18n.tr("Add tracks from the track menu or drag them here.", "empty playlist hint") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.filterText.trim())
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
        }

        Row {
            visible: root.reordering
            spacing: Theme.spacingM

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: root.server ? I18n.tr("Drag to reorder. Saved to %1.", "playlist reorder hint for a server playlist").arg(root.serverName) : I18n.tr("Drag to reorder.", "playlist reorder hint")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DButton {
                text: I18n.tr("Done", "edit mode finish button")
                iconName: "check"
                buttonHeight: Theme.buttonHeightXS
                onClicked: root.reordering = false
            }
        }
    }

    DetailLayout {
        id: detail
        anchors.fill: parent
        view: (reorderLoader.item as DFlickable) ?? trackList.view
        sideBySide: root.sideBySide
        editing: root.editing
        heroShown: root.playlist !== null
        tint: root.tintItem ? PlayerService.coverColor(root.tintItem) : ""
        rowCount: root.shownTracks.length

        pageTop: PageHeader {
            title: root.editing ? root.playlist?.name ?? "" : ""
            subtitle: root.editing ? Phrases.tracks(root.tracks.length) : ""
            // reordering edits the whole list
            searchPlaceholder: root.reordering || !root.playlist ? "" : I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(root.playlist?.name ?? "")
            searchText: root.filterText
            onSearchEdited: text => root.filterText = text
            editable: !root.reordering
            editing: root.editing
            onEditRequested: Router.editing = true
            onDone: Router.editing = false
            onResetRequested: (detail.editorItem as PageEditor)?.reset()

            DIconButton {
                id: moreButton
                visible: root.playlist !== null
                anchors.verticalCenter: parent.verticalCenter
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: menu.open(moreButton)
            }
        }

        editor: PageEditor {
            sheetHost: root
            kind: "playlist"
            itemId: root.playlistId
            type: "tracks"
            scopeThis: I18n.tr("This playlist", "page edit scope")
            scopeAll: I18n.tr("All playlists", "page edit scope")
            layouts: ["list", "compact"]
            sorts: ["position"].concat(UiConfig.sortChoices("tracks"))
            itemType: "track"
            coverChoice: true
            coverRoom: detail.wide
        }

        hero: DetailHero {
            eyebrow: root.server ? I18n.tr("Playlist on %1", "playlist kind label for a server playlist, %1 is the library").arg(root.serverName) : I18n.tr("Local playlist", "playlist kind label")
            title: root.playlist?.name ?? ""
            cover: PlaylistCover {
                anchors.fill: parent
                radius: Theme.cornerRadiusXL
                playlist: root.playlist
            }

            StyledText {
                width: parent.width
                visible: root.loaded
                text: {
                    const facts = Phrases.join(Phrases.tracks(root.tracks.length), Format.duration(root.tracks.reduce((sum, t) => sum + t.duration, 0)));
                    if (!root.server && root.libraryCount > 1)
                        return Phrases.join(facts, I18n.tr("from %1 libraries", "playlist info line").arg(root.libraryCount));
                    return facts;
                }
                horizontalAlignment: Text.AlignLeft
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            TrackListHeaderRow {
                // beside the cover there is no room for it; it stands over the tracks instead
                list: detail.beside || root.reordering ? null : trackList
                anchors.left: parent.left
                // as wide as its buttons without the sort button, so they stand at the start in RTL
                width: list?.sortMenu ? parent.width : Math.min(lead?.implicitWidth ?? 0, parent.width)
                topPadding: Theme.spacingS
                buttonHeight: Theme.buttonHeightM

                PlayButtons {
                    note: keep.blocker
                    enabled: root.tracks.length > 0
                    onPlay: shuffle => {
                        // a search plays what it found; a live playlist plays its tracks as refs
                        const list = root.filtering ? root.shownTracks : root.tracks;
                        if ((root.filtering || root.live) && shuffle)
                            PlayerService.shuffleTracks(list, root.context, true);
                        else if (root.filtering || root.live)
                            PlayerService.playTracks(list, 0, root.context);
                        else
                            PlayerService.playPlaylist(root.playlist.id, shuffle);
                    }

                    KeepButton {
                        id: keep
                        kind: "playlist"
                        item: root.playlist
                    }
                }
            }
        }

        TrackList {
            id: trackList
            anchors.fill: parent
            visible: !root.reordering
            tracks: root.shownTracks
            lines: root.options.lines
            lineOptions: root.options.lineOptions ?? ({})
            layout: root.options.layout
            playlistId: root.live ? "" : root.playlist?.id ?? ""
            context: root.context
            showArt: false
            numbered: true
            sortable: true
            orderKey: "position"
            sortKey: root.sortKey
            descending: root.sortDescending
            onSortRequested: key => root.sortBy(key)
            onColumnsResized: sizes => UiConfig.setColumnSizes(sizes, "playlist", root.playlistId, null, root.editing && Router.editScope === 1)
            header: Component {
                Top {
                    view: trackList.view

                    TrackListHeaderRow {
                        visible: detail.beside && trackList.sortMenu
                        list: trackList
                    }
                }
            }
            footer: Component {
                Item {
                    height: detail.tail
                }
            }
        }

        // built only while reordering
        Loader {
            id: reorderLoader
            anchors.fill: parent
            active: root.reordering
            visible: active
            sourceComponent: reorderView
        }
    }

    Component {
        id: reorderView

        DFlickable {
            id: reorderFlick
            contentWidth: width
            contentHeight: reorderColumn.height + PlayerMetrics.pagePadding + Router.pageEndInset
            clip: true

            Column {
                id: reorderColumn
                width: reorderFlick.width

                Top {
                    view: reorderFlick
                }

                DReorderList {
                    id: reorder
                    width: parent.width
                    flickable: reorderFlick
                    model: root.tracks
                    onReordered: indices => PlayerService.reorderPlaylist(root.playlist.id, indices)

                    delegate: ReorderRow {
                        id: entry
                        required property var modelData
                        view: reorder
                        label: modelData.title

                        StyledText {
                            anchors.left: entry.handle.right
                            anchors.leftMargin: Theme.spacingS
                            anchors.right: parent.right
                            anchors.rightMargin: Theme.spacingL
                            anchors.verticalCenter: parent.verticalCenter
                            text: Phrases.join(entry.modelData.title, entry.modelData.artist)
                            font.pixelSize: Theme.fontSizeMedium
                            color: entry.contentColor
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                        }
                    }
                }
            }
        }
    }

    MediaMenu {
        id: menu
        kind: "playlist"
        item: root.playlist
        extra: root.live ? [] : [menu.entry("cover", I18n.tr("Change cover", "playlist menu action"), "image"), menu.entry("reorder", I18n.tr("Reorder tracks", "playlist menu action"), "swap_vert", root.reorderBlocker)]
        onExtraTriggered: id => {
            if (id === "cover") {
                coverDialog.active = true;
                (coverDialog.item as CoverDialog).opened = true;
            } else if (id === "reorder") {
                Router.editing = false;
                root.playlistOrder = true;
                root.filterText = "";
                root.reordering = true;
            }
        }
    }

    // built on its first open: it draws a swatch per album and shape
    Loader {
        id: coverDialog
        active: false

        sourceComponent: CoverDialog {
            host: root
            playlist: root.playlist
        }
    }
}
