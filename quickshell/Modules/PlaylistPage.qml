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
    property bool liveFailed: false
    readonly property string libraryId: playlistId.slice(0, Math.max(0, playlistId.indexOf(":")))
    readonly property bool liveCapable: CatalogService.enabledLibrary(libraryId) && PlayerService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool missing: PlayerService.playlistMissing(playlistId)
    // the id to ask the library for: only once the playlists are known not to hold it
    readonly property string liveKey: !catalogPlaylist && liveCapable && missing ? playlistId : ""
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
    readonly property bool notFound: missing && (!liveCapable || liveFailed)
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

    // playlists fetch their tracks when opened; a loaded one is kept current by the playlists events
    onPlaylistIdChanged: {
        filterText = "";
        playlistOrder = false;
        if (!playlist?.loaded)
            PlayerService.loadPlaylist(playlistId);
    }

    // also runs once at creation: the key differs from the default then
    onLiveKeyChanged: loadLive()

    function loadLive() {
        const key = liveKey;
        livePlaylist = null;
        liveFailed = false;
        if (key === "")
            return;
        const cut = key.indexOf(":");
        OnlineCatalogService.playlist(key.slice(0, cut), key.slice(cut + 1), reply => {
            if (root?.liveKey !== key)
                return;
            if (reply.error)
                root.liveFailed = true;
            else if (reply.live)
                root.livePlaylist = reply;
        });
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

    component Header: Column {
        id: header
        // the list under this header, for its sort button
        property TrackList sortList: null
        width: parent?.width ?? 0
        spacing: PlayerMetrics.sectionSpacing
        bottomPadding: PlayerMetrics.sectionSpacing

        PageHeader {
            title: root.editing ? root.playlist?.name ?? "" : ""
            subtitle: root.editing ? Phrases.tracks(root.tracks.length) : ""
            // reordering edits the whole list
            searchPlaceholder: root.reordering ? "" : I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(root.playlist?.name ?? "")
            searchText: root.filterText
            onSearchEdited: text => root.filterText = text
            editable: !root.reordering
            editing: root.editing
            onEditRequested: Router.editing = true
            onDone: Router.editing = false
            onResetRequested: (editorLoader.item as PageEditor)?.reset()

            DIconButton {
                id: moreButton
                visible: !root.notFound
                anchors.verticalCenter: parent.verticalCenter
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: menu.open(moreButton)
            }
        }

        // built only while editing
        Loader {
            id: editorLoader
            width: parent.width
            active: root.editing
            visible: active

            sourceComponent: PageEditor {
                id: editor
                sheetHost: root
                kind: "playlist"
                itemId: root.playlistId
                type: "tracks"
                scopeThis: I18n.tr("This playlist", "page edit scope")
                scopeAll: I18n.tr("All playlists", "page edit scope")
                layouts: ["list", "compact"]
                sorts: ["position"].concat(UiConfig.sortChoices("tracks"))
                itemType: "track"
            }
        }

        EmptyState {
            width: parent.width
            visible: root.notFound
            iconName: "search_off"
            title: I18n.tr("Not found", "page title when an album, artist or playlist doesn't exist")
        }

        DetailHero {
            visible: !root.editing && !root.notFound
            eyebrow: root.server ? I18n.tr("Playlist on %1", "playlist kind label for a server playlist, %1 is the library").arg(root.serverName) : I18n.tr("Local playlist", "playlist kind label")
            title: root.playlist?.name ?? ""
            cover: PlaylistCover {
                anchors.fill: parent
                radius: Theme.cornerRadiusXL
                playlist: root.playlist
            }

            StyledText {
                width: parent.width
                text: {
                    const facts = Phrases.join(Phrases.tracks(root.tracks.length), Format.duration(root.tracks.reduce((sum, t) => sum + t.duration, 0)));
                    if (!root.server && root.libraryCount > 1)
                        return Phrases.join(facts, I18n.tr("from %1 libraries", "playlist info line").arg(root.libraryCount));
                    return facts;
                }
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            TrackListHeaderRow {
                list: header.sortList
                topPadding: Theme.spacingS
                buttonHeight: Theme.buttonHeightM

                PlayButtons {
                    note: download.blocker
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

                    DownloadButton {
                        id: download
                        kind: "playlist"
                        // nothing is stored before the playlist is saved
                        item: root.live ? null : root.playlist
                    }
                }
            }
        }

        StyledText {
            width: parent.width
            visible: !root.notFound && (root.tracks.length === 0 || root.shownTracks.length === 0)
            text: root.tracks.length === 0 ? I18n.tr("Add tracks from the track menu or drag them here.", "empty playlist hint") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.filterText.trim())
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

    PageTint {
        seed: root.editing || root.notFound || !root.tintItem ? "" : PlayerService.coverColor(root.tintItem)
        scroll: trackList.view.contentY - trackList.view.originY
    }

    TrackList {
        id: trackList
        anchors.fill: parent
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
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
            Header {
                sortList: trackList
            }
        }
    }

    // built only while reordering: it holds a second copy of the header
    Loader {
        anchors.fill: parent
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        active: root.reordering
        visible: active
        sourceComponent: reorderView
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

                Header {}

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
