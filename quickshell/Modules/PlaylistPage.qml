pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Common/Format.js" as Format
import "../Services/Catalog.js" as Catalog

Item {
    id: root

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
            "name": root.playlist?.name ?? "",
            "shelf": Router.fromShelf
        })
    readonly property bool server: (playlist ?? seed)?.kind === "server"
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
    readonly property var shownTracks: PlaylistService.arrangeView(tracks, viewSpec)
    // the filter and sort as plain data
    readonly property var viewSpec: ({
            "filter": filterText,
            "sortKey": sortKey,
            "descending": sortDescending,
            "lines": options.lines,
            "lineOptions": options.lineOptions,
            "listId": (live ? "live:" : "playlist:") + playlistId
        })
    readonly property int libraryCount: tracks.map(t => t.library).filter((id, i, all) => all.indexOf(id) === i).length
    readonly property string serverName: PlayerService.libraryName((playlist ?? seed)?.library ?? "")
    // each playlist remembers its own sort and view
    readonly property var options: UiConfig.pageOptions("playlist", playlistId)
    readonly property string sortKey: options.sort
    readonly property bool sortDescending: options.descending
    readonly property bool editing: Router.editing
    readonly property bool loaded: playlist !== null && playlist.loaded !== false
    readonly property var failure: loaded ? null : playlist ? tracksFailure : liveCapable ? liveFailure : listFailure
    readonly property bool notFound: !playlist && (failure?.code === "notFound" || missing && !liveCapable)
    readonly property bool failed: failure !== null && !notFound
    readonly property bool loading: !loaded && !failed && !notFound
    readonly property bool sideBySide: options.detailLayout === "sideBySide" && !notFound
    // the rows have a handle only where a move lands in the stored order: the whole list is in, sorted by it, nothing
    // hidden by a search
    readonly property bool reorderable: loaded && !loadingMore && playlist.cut !== true && !live && PlayerService.allows("playlistReorder", playlist) && sortKey === "position" && !sortDescending && !filtering

    // what the click knew of the playlist: its header until the answer arrives. It holds no tracks, whatever the tile
    // it came from did.
    readonly property var seed: Router.seedOf("playlist", playlistId)
    readonly property var shown: playlist ?? (seed ? Object.assign({}, seed, {
            "items": [],
            "loaded": false
        }) : null)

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
    // kept current by the playlists events, except one a failed read cut short
    readonly property string loadKey: catalogPlaylist && !catalogPlaylist.loaded ? playlistId : ""
    onLoadKeyChanged: loadTracks()

    onPlaylistIdChanged: filterText = ""

    // opening a playlist an earlier read cut short reads it again
    Component.onCompleted: {
        if (catalogPlaylist?.cut === true)
            loadTracks(playlistId);
    }

    function loadTracks(again) {
        const key = again ?? loadKey;
        tracksFailure = null;
        if (key === "")
            return;
        PlaylistService.loadPlaylist(key, null, reply => {
            if (root?.loadKey === key)
                root.tracksFailure = reply;
        }, true, true);
    }

    // a read that failed while the server had no music works again
    Connections {
        target: CatalogService

        function onLibraryRefilled(id) {
            if (root.tracksFailure)
                root.loadTracks();
        }
    }

    // also runs once at creation: the key differs from the default then
    onLiveKeyChanged: loadLive()

    // keep: the playlist shown stays until the whole one replaces it
    function loadLive(keep) {
        const key = liveKey;
        if (keep !== true)
            livePlaylist = null;
        liveFailure = null;
        if (key === "")
            return;
        const cut = key.indexOf(":");
        PlaylistService.forgetEnd(key.slice(0, cut), key.slice(cut + 1));
        OnlineCatalogService.playlist(key.slice(0, cut), key.slice(cut + 1), reply => {
            if (root?.liveKey !== key)
                return;
            if (reply.error) {
                // the follow-up read of a list that came in part failed: what loaded stays, cut short
                if (keep === true)
                    root.markCut();
                else
                    root.liveFailure = reply;
                return;
            }
            if (!reply.live)
                return;
            root.livePlaylist = reply;
            const ended = reply.partial === true ? PlaylistService.endOf(key.slice(0, cut), key.slice(cut + 1)) : undefined;
            if (ended)
                root.onEnded(key.slice(0, cut), key.slice(cut + 1), ended.ok);
        }, keep !== true);
    }

    // only the first page of the tracks is in; the rest follows
    readonly property bool loadingMore: playlist?.partial === true

    // whether the rows show in playlist order, unfiltered
    readonly property bool plainView: sortKey === "position" && !sortDescending && !filtering

    // A row of the loading list plays like a row of the loaded one: the whole list in the view's filter and sort, from
    // the clicked row (matched by position). The list is read through the player's pick, and the view is copied now:
    // the page may be gone or changed when the list arrives.
    function playRow(track) {
        if (plainView) {
            playWhole(track, false);
            return;
        }
        playView(track, false);
    }

    // the whole list as the view shows it, from track (the first row when null)
    function playView(track, shuffle) {
        const view = Object.assign({}, viewSpec, track ? {
            "position": track.position,
            "id": track.id
        } : {});
        if (live)
            PlayerService.playLive("playlist", livePlaylist, shuffle, undefined, view, undefined, context.shelf);
        else
            PlayerService.playPlaylist(playlist.id, shuffle, undefined, view, undefined, context.shelf);
    }

    // A list still coming in plays whole: its rest is read first, through the player's pick, then play starts at the
    // clicked row (the first when track is null). The row's position, not its id, tells which copy of a repeated track.
    function playWhole(track, shuffle) {
        if (live)
            PlayerService.playLive("playlist", livePlaylist, shuffle, track?.position, undefined, track?.id, context.shelf);
        else
            PlayerService.playPlaylist(playlist.id, shuffle, track?.position, undefined, track?.id, context.shelf);
    }

    // the daemon has the rest of a playlist that answered in part: a live one asks again, a listed one reloads itself
    function onEnded(library, rawId, ok) {
        const mine = library + ":" + rawId === playlistId;
        if (!mine || liveKey === "" || livePlaylist?.partial !== true)
            return;
        if (ok) {
            loadLive(true);
            return;
        }
        markCut();
    }

    function markCut() {
        livePlaylist = Object.assign({}, livePlaylist, {
            "partial": false,
            "cut": true
        });
        DaemonBridge.notice(I18n.tr("Some tracks couldn't be loaded", "toast when a playlist of an online library loaded only in part"));
    }

    readonly property Connections _ended: Connections {
        target: PlaylistService

        function onPlaylistEnded(library, id, ok) {
            root.onEnded(library, id, ok);
        }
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

    // `to` is an index in the shown list, which here is the stored order, minus tracks the catalog doesn't know
    function moveTrack(from, to) {
        const order = Catalog.moveOrder(playlist.items.length, shownTracks[from]?.position ?? -1, shownTracks[to]?.position ?? -1);
        if (order)
            PlayerService.reorderPlaylist(playlist.id, order);
    }

    // under the hero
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
            text: Phrases.reason(root.failure?.code, root.failure?.error, root.playlist?.library ? CatalogService.libraryName(root.playlist.library) : "")
            actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
            actionIcon: "refresh"
            onActionClicked: root.retry()
        }

        SkeletonRows {
            visible: root.loading
        }

        StyledText {
            width: parent.width
            visible: root.loaded && (root.tracks.length === 0 || root.shownTracks.length === 0)
            text: root.tracks.length === 0 ? root.live ? I18n.tr("No tracks", "browse page empty state") : I18n.tr("Add tracks from the track menu or drag them here.", "empty playlist hint") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.filterText.trim())
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
        }
    }

    DetailLayout {
        id: detail
        anchors.fill: parent
        view: trackList.view
        sideBySide: root.sideBySide
        heroShown: root.shown !== null || root.loading
        tint: root.tintItem ? PlayerService.coverColor(root.tintItem) : ""

        pageTop: PageHeader {
            searchPlaceholder: !root.playlist ? "" : I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(root.playlist?.name ?? "")
            searchText: root.filterText
            onSearchEdited: text => root.filterText = text
            onEditRequested: Router.editing = true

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

        hero: DetailHero {
            eyebrow: !root.shown ? "" : root.server ? I18n.tr("Playlist on %1", "playlist kind label for a server playlist, %1 is the library").arg(root.serverName) : I18n.tr("Local playlist", "playlist kind label")
            title: root.shown?.name ?? ""
            waiting: root.loading
            cover: PlaylistCover {
                anchors.fill: parent
                radius: Theme.cornerRadiusXL
                playlist: root.shown
            }

            StyledText {
                width: parent.width
                visible: root.loaded && !root.loadingMore
                text: {
                    const facts = Phrases.join(Phrases.tracks(root.tracks.length), Format.duration(root.tracks.reduce((sum, t) => sum + t.duration, 0)));
                    if (!root.server && root.libraryCount > 1)
                        return Phrases.join(facts, I18n.tr("from %1 sources", "playlist info line").arg(root.libraryCount));
                    return facts;
                }
                horizontalAlignment: Text.AlignLeft
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            TrackListHeaderRow {
                // beside the cover there is no room for it; it stands over the tracks instead
                list: detail.beside ? null : trackList
                anchors.left: parent.left
                // as wide as its buttons without the sort button, so they stand at the start in RTL
                width: list?.sortMenu ? parent.width : Math.min(lead?.implicitWidth ?? 0, parent.width)
                topPadding: Theme.spacingS
                buttonHeight: Theme.buttonHeightM

                PlayButtons {
                    note: keep.blocker
                    enabled: root.tracks.length > 0
                    onPlay: shuffle => {
                        if (root.loadingMore) {
                            // what the same press queues once loaded: the playlist's order, or what a search found
                            if (root.filtering)
                                root.playView(null, shuffle);
                            else
                                root.playWhole(null, shuffle);
                            return;
                        }
                        // a search plays what it found; a live playlist plays its tracks as refs
                        const list = root.filtering ? root.shownTracks : root.tracks;
                        if ((root.filtering || root.live) && shuffle)
                            PlayerService.shuffleTracks(list, root.context, true);
                        else if (root.filtering || root.live)
                            PlayerService.playTracks(list, undefined, root.context);
                        else
                            PlayerService.playPlaylist(root.playlist.id, shuffle, undefined, undefined, undefined, root.context.shelf);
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
            tracks: root.shownTracks
            lines: root.options.lines
            lineOptions: root.options.lineOptions ?? ({})
            layout: root.options.layout
            playlistId: root.live ? "" : root.playlist?.id ?? ""
            context: root.context
            partial: root.loadingMore
            onPlayWholeRequested: track => root.playRow(track)
            showArt: false
            numbered: true
            sortable: true
            orderKey: "position"
            sortKey: root.sortKey
            descending: root.sortDescending
            onSortRequested: key => root.sortBy(key)
            onColumnsResized: sizes => UiConfig.setColumnSizes(sizes, "playlist", root.playlistId, null)
            reorderable: root.reorderable
            onMoveRequested: (from, to) => root.moveTrack(from, to)
            footer: Component {
                SkeletonRows {
                    width: trackList.width
                    count: root.loadingMore ? 2 : 0
                }
            }
            header: Component {
                Top {
                    view: trackList.view

                    TrackListHeaderRow {
                        visible: detail.beside && trackList.sortMenu
                        list: trackList
                    }
                }
            }
        }
    }

    PageEditor {
        shown: root.editing
        kind: "playlist"
        itemId: root.playlistId
        type: "tracks"
        layouts: ["list", "compact"]
        coverChoice: true
        coverRoom: detail.wide
    }

    MediaMenu {
        id: menu
        kind: "playlist"
        item: root.playlist
        shelfId: root.context.shelf
        ownPage: true
        extra: root.live ? [] : [menu.entry("cover", I18n.tr("Change cover", "playlist menu action"), "image")]
        onExtraTriggered: id => {
            if (id === "cover") {
                coverDialog.active = true;
                (coverDialog.item as CoverDialog).opened = true;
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
