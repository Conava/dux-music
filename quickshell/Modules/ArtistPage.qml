pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog

// An artist: image, favorite, biography, playlists holding their tracks, similar artists, then their albums
// or tracks (the page's sections: the first one shown is where it opens). An artist of a library with an online
// catalog shows its subscribers, Top songs, All songs and its releases as carousels instead.
Item {
    id: root

    // the window sets it at creation
    property string itemId
    readonly property string artistId: itemId
    readonly property var catalogArtist: CatalogService.artist(artistId)
    // browse.artist's answer; null until it arrives or when it fails
    property var info: null
    property var fetchedAlbums: null
    property var artistTracks: []
    property var playlistIds: []
    // the biography, playlists and similar artists show together once both answers are in, as one shift
    // instead of one per answer
    property bool infoDone: false
    property bool playlistsDone: false
    // catalog.artist's answer ({artist, topTracks, sections, related}); null until it arrives or when it fails
    property var live: null
    property bool liveDone: false
    // the failed answer ({error, code}) of the library, null while it is fine
    property var liveFailure: null
    // the first page of All songs, most played first
    property var songs: []
    // "newest" or "popular", picked in either releases carousel; runtime only
    property string releaseSort: "newest"
    readonly property var releaseSorts: [
        {
            "id": "newest",
            "text": I18n.tr("Newest first", "sort of an artist's songs or releases")
        },
        {
            "id": "popular",
            "text": I18n.tr("Popular", "sort of an artist's releases")
        }
    ]
    // sort -> the artist's releases in that order
    property var releasesBySort: ({})
    // the sort of the releases on screen: the last pick stays until its answer is in; "" before the first answer
    property string releaseShown: ""
    property bool releasesFailed: false
    readonly property bool hasSongs: liveOnly && PlayerService.hasCapability(libraryId, "artistSongs")
    readonly property bool hasReleases: liveOnly && PlayerService.hasCapability(libraryId, "artistReleases")
    readonly property var releases: releaseShown === "" ? [] : releasesBySort[releaseShown] ?? []
    readonly property var shownReleaseAlbums: Catalog.filterText(releases.filter(a => Catalog.coverKind("album", a, false) !== "single"), filterText)
    readonly property var shownSingles: Catalog.filterText(releases.filter(a => Catalog.coverKind("album", a, false) === "single"), filterText)
    readonly property var shownSongs: Catalog.filterText(songs, filterText)
    readonly property var shownOwnPlaylists: Catalog.filterText(live?.playlists ?? [], filterText)
    // the artist answer's own sections stand in for the releases where the library has none or they failed
    readonly property bool releaseSections: !hasReleases || releasesFailed
    readonly property bool liveEmpty: shownTracks.length + shownSongs.length + shownReleaseAlbums.length + shownSingles.length + shownOwnPlaylists.length + (releaseSections ? liveSections.length : 0) === 0
    // section id -> the whole section, once "Show all" loaded it; loadingSection is the one in flight
    property var fullSections: ({})
    property string loadingSection: ""
    readonly property string libraryId: artistId.slice(0, Math.max(0, artistId.indexOf(":")))
    readonly property bool liveCapable: browsesLive(libraryId)
    // a library that can browse online shows its artists from its live answer, whether or not the catalog holds them
    readonly property bool liveOnly: liveCapable && artistId.indexOf(":") > 0
    readonly property bool settled: infoDone && playlistsDone
    readonly property bool notFound: infoDone && artist === null && (!liveCapable || liveDone && (liveFailure === null || liveFailure.code === "notFound"))
    // the library couldn't answer: offline, unreachable, limited
    readonly property bool failed: infoDone && artist === null && liveCapable && liveFailure !== null && !notFound
    property string imageUrl: ""
    readonly property var options: UiConfig.pageOptions("artist", artistId)
    readonly property bool editing: Router.editing
    readonly property var shownSections: (options.sections ?? []).filter(s => !s.hidden).map(s => s.type)
    // the section picked on the page; runtime only, a new artist opens on the first one shown
    property string pickedView: ""
    readonly property string view: shownSections.indexOf(pickedView) >= 0 ? pickedView : shownSections[0] ?? "albums"
    readonly property real tileWidth: options.tileSize === "s" ? PlayerMetrics.tileSizeS : options.tileSize === "l" ? PlayerMetrics.tileSizeL : PlayerMetrics.gridCellWidth
    property bool biographyOpen: false
    property string filterText: ""
    readonly property bool filtering: filterText.trim() !== ""
    readonly property var shownAlbums: CatalogService.refine(Catalog.filterText(albums, filterText), "albums", {
        "sort": options.sort,
        "descending": options.descending
    })
    // the tracks most played first, with the Tracks page's info lines
    readonly property var shownTracks: {
        if (liveOnly)
            return Catalog.filterText(live?.topTracks ?? [], filterText);
        return CatalogService.refine(Catalog.filterText(artistTracks, filterText), "tracks", {
            "sort": "playCount",
            "descending": true,
            "listId": "artist:" + artistId
        });
    }
    // the live answer's album sections; a loaded section replaces its first page
    readonly property var liveSections: (live?.sections ?? []).map(s => {
        const whole = fullSections[s.id];
        return {
            "id": s.id,
            "title": s.title,
            "more": s.more && whole === undefined,
            "albums": Catalog.filterText(whole ?? s.albums, filterText)
        };
    }).filter(s => s.albums.length > 0)
    // what the click knew of the artist: its header until the answers arrive
    readonly property var seed: Router.seedOf("artist", artistId)
    readonly property var shown: artist ?? seed
    // the answers are on their way: the shelves are stand-ins
    readonly property bool waiting: !notFound && !failed && (liveOnly ? !liveDone : !settled)
    readonly property var similar: (info?.similar ?? []).length > 0 ? info.similar : live?.related ?? []

    readonly property var artist: {
        if (!catalogArtist && !info && !live)
            return null;
        const fresh = live?.artist ?? {};
        // the synced copy has no subscriber count; the live answer's photo is fresher
        if (liveOnly)
            return CatalogService.withArtistMarks(Object.assign({}, fresh, catalogArtist ?? {}, catalogArtist ? {
                "coverId": fresh.coverId || catalogArtist.coverId,
                "subscribers": fresh.subscribers ?? 0
            } : {}));
        return CatalogService.withArtistMarks(Object.assign({}, catalogArtist ? {} : fresh, catalogArtist ?? {}, info ?? {}));
    }
    readonly property var albums: fetchedAlbums ?? CatalogService.artistAlbums(artistId)
    readonly property var playlists: playlistIds.map(id => PlaylistService.playlist(id)).filter(p => p)
    readonly property string biography: (info?.biography ?? "").replace(/<[^>]*>/g, "").replace(/[ \t]+/g, " ").trim()
    readonly property int trackCount: info?.trackCount || artistTracks.length
    readonly property var context: ({
            "type": "artist",
            "id": root.artistId,
            "name": root.artist?.name ?? "",
            "shelf": Router.fromShelf
        })

    // also runs once at creation: the id differs from the default then
    onArtistIdChanged: load()

    // an account change or the AI filter switched: the artist is asked for again
    readonly property int account: OnlineCatalogService.accountRevision(libraryId)
    onAccountChanged: load()

    function releaseTitle(section: string): string {
        switch (section) {
        case "singles":
            return I18n.tr("EPs and singles", "an artist's singles and EPs");
        case "live":
            return I18n.tr("Live albums", "artist page section");
        case "compilations":
            return I18n.tr("Compilations", "artist page section");
        }
        return UiConfig.typeLabel("albums");
    }

    function load() {
        const id = artistId;
        info = null;
        fetchedAlbums = null;
        artistTracks = [];
        playlistIds = [];
        infoDone = false;
        playlistsDone = false;
        imageUrl = "";
        biographyOpen = false;
        filterText = "";
        pickedView = "";
        live = null;
        liveDone = false;
        liveFailure = null;
        fullSections = ({});
        loadingSection = "";
        liveFor = "";
        songs = [];
        releaseSort = "newest";
        releasesBySort = ({});
        releaseShown = "";
        releasesFailed = false;
        if (id.indexOf(":") < 0) {
            infoDone = playlistsDone = true;
            return;
        }
        loadLive();
        // browsing an artist the catalog doesn't hold would mark the library as failing; read from the id, since
        // libraryId may not have followed it yet when this runs
        if (browsesLive(id.slice(0, id.indexOf(":")))) {
            infoDone = playlistsDone = true;
            return;
        }
        // catalogArtist can follow the new id only after this function, so both places below ask, once
        let playlistsAsked = false;
        CatalogService.artistInfo(id, a => {
            if (root?.artistId !== id)
                return;
            root.info = a;
            root.infoDone = true;
            const who = root.artist;
            if (!who) {
                root.playlistsDone = true;
                return;
            }
            CatalogService.artistImage(who, url => {
                if (root?.artistId === id)
                    root.imageUrl = url;
            });
            if (!playlistsAsked) {
                playlistsAsked = true;
                root.loadPlaylists(who);
            }
        });
        CatalogService.artistAlbumList(id, list => {
            if (root?.artistId === id && list.length > 0)
                root.fetchedAlbums = list;
        });
        CatalogService.artistTracks(id, list => {
            if (root?.artistId === id)
                root.artistTracks = list;
        });
        // the slowest answer: asked on its own, the section shows when it comes
        if (catalogArtist?.id === id && !playlistsAsked) {
            playlistsAsked = true;
            loadPlaylists(catalogArtist);
        }
    }

    // the id whose live answer was asked for
    property string liveFor: ""

    // Also asked for a synced artist, whose live discography goes under the library's own albums.
    onLiveCapableChanged: loadLive()

    function browsesLive(library: string): bool {
        return CatalogService.enabledLibrary(library) && PlayerService.hasCapability(library, "onlineCatalog");
    }

    function retryLive() {
        liveFor = "";
        liveDone = false;
        liveFailure = null;
        loadLive();
    }

    function loadLive() {
        const id = artistId;
        const cut = id.indexOf(":");
        const library = id.slice(0, cut);
        if (cut < 0 || liveFor === id || !browsesLive(library))
            return;
        liveFor = id;
        const raw = id.slice(cut + 1);
        const answer = reply => {
            if (root?.artistId !== id)
                return;
            root.liveDone = true;
            root.liveFailure = reply.error ? reply : null;
            if (!reply.error && reply.artist)
                root.live = reply;
        };
        OnlineCatalogService.liveArtist(library, raw, answer);
        if (PlayerService.hasCapability(library, "artistSongs"))
            OnlineCatalogService.artistSongs(library, raw, "plays", "", reply => {
                if (root?.artistId === id && !reply.error)
                    root.songs = reply.items;
            });
        if (PlayerService.hasCapability(library, "artistReleases"))
            loadReleases(releaseSort);
    }

    // Shows the releases in the sort, asked for once per artist and sort. A failed first answer leaves the artist
    // answer's sections; a failed later one goes back to the sort on screen.
    function loadReleases(sort) {
        const id = artistId;
        releaseSort = sort;
        if (releasesBySort[sort] !== undefined) {
            releaseShown = sort;
            return;
        }
        const cut = id.indexOf(":");
        OnlineCatalogService.artistReleases(id.slice(0, cut), id.slice(cut + 1), sort, list => {
            if (root?.artistId !== id)
                return;
            if (list.error) {
                if (root.releaseShown === "") {
                    root.releasesFailed = true;
                    return;
                }
                // a later pick took over
                if (root.releaseSort !== sort)
                    return;
                PlayerService.notice(I18n.tr("Couldn't load the albums", "toast when an artist's album list can't be loaded"));
                root.releaseSort = root.releaseShown;
                return;
            }
            root.releasesBySort = Object.assign({}, root.releasesBySort, {
                [sort]: list
            });
            if (root.releaseSort === sort)
                root.releaseShown = sort;
        });
    }

    function showAll(section) {
        const id = artistId;
        const cut = id.indexOf(":");
        loadingSection = section;
        OnlineCatalogService.artistAlbums(id.slice(0, cut), id.slice(cut + 1), section, list => {
            if (root?.artistId !== id)
                return;
            root.loadingSection = "";
            if (list.error) {
                PlayerService.notice(I18n.tr("Couldn't load the albums", "toast when an artist's album list can't be loaded"));
                return;
            }
            root.fullSections = Object.assign({}, root.fullSections, {
                [section]: list
            });
        });
    }

    // the offset to put back once the list has redone its rows; -1 when none
    property real pendingOffset: -1
    readonly property int rowCount: list.view.count
    readonly property real listOrigin: list.view.originY
    readonly property bool listMoving: list.view.moving

    // A new track count resets the list to the top after the switch; the header above the switch is the same in
    // both views, so the offset is put back once the rows are redone.
    function setView(next) {
        pendingOffset = list.view.contentY - list.view.originY;
        pickedView = next;
        Qt.callLater(restoreOffset);
    }

    function restoreOffset() {
        if (pendingOffset < 0)
            return;
        const lv = list.view;
        lv.forceLayout();
        lv.contentY = lv.originY + Math.max(0, Math.min(pendingOffset, lv.contentHeight + lv.bottomMargin - lv.height));
    }

    // the rows and the header (the album grid comes and goes) settle a moment after the switch
    onRowCountChanged: Qt.callLater(restoreOffset)
    onListOriginChanged: Qt.callLater(restoreOffset)
    onListMovingChanged: {
        if (listMoving)
            pendingOffset = -1;
    }
    onFilterTextChanged: pendingOffset = -1

    function loadPlaylists(who) {
        const id = artistId;
        CatalogService.artistPlaylists(who, ids => {
            if (root?.artistId !== id)
                return;
            root.playlistIds = ids;
            root.playlistsDone = true;
        });
    }

    Connections {
        target: CatalogService

        // playlists can match by name across libraries, so any library's update counts
        function onArtistPlaylistsChanged() {
            if (root.catalogArtist)
                root.loadPlaylists(root.catalogArtist);
        }
    }

    component SectionTitle: StyledText {
        width: parent?.width ?? 0
        font.pixelSize: Theme.fontSizeLarge
        font.weight: Theme.fontWeightMedium
        color: Theme.surfaceText
        horizontalAlignment: Text.AlignLeft
    }

    // A carousel of the live layout: the title and the end tile open the full list, a track tile plays from
    // there, and sort set shows the releases' sort menu before the page arrows.
    component LiveShelf: Loader {
        id: shelf

        // built when it has something to show: most artists have none of these
        property bool shown: false
        property string title
        property var seeAll: null
        property string kind: "album"
        property var items: []
        // "newest" or "popular"; "" shows no sort menu
        property string sort: ""
        readonly property var options: UiConfig.pageOptions(kind + "s", "")
        readonly property real tileWidth: PlayerMetrics.shelfArtSize

        signal trackActivated(int index)
        signal sortPicked(string sort)

        width: parent?.width ?? 0
        visible: shown
        active: shown
        sourceComponent: Column {
            spacing: Theme.spacingS

            ShelfHeader {
                title: shelf.title
                seeAll: shelf.seeAll
                carousel: tileList
                tileStep: shelf.tileWidth + PlayerMetrics.tileInset * 2 + tileList.spacing
                trailing: ArtistSortButton {
                    visible: shelf.sort !== ""
                    buttonHeight: Theme.buttonHeightXS
                    sorts: root.releaseSorts
                    sort: shelf.sort
                    onPicked: id => shelf.sortPicked(id)
                }
            }

            DHorizontalList {
                id: tileList
                x: -PlayerMetrics.tileInset
                width: parent.width + PlayerMetrics.tileInset * 2
                height: shelf.tileWidth + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight
                spacing: Theme.spacingXS
                model: shelf.items

                // ends the row where the user is looking
                footer: shelf.seeAll === null ? null : seeAllTile

                Component {
                    id: seeAllTile

                    SeeAllTile {
                        width: shelf.tileWidth + PlayerMetrics.tileInset * 2
                        height: tileList.height
                        target: shelf.seeAll
                        captionHeight: PlayerMetrics.gridCaptionHeight
                    }
                }

                delegate: MediaTile {
                    required property var modelData
                    required property int index
                    width: shelf.tileWidth + PlayerMetrics.tileInset * 2
                    kind: shelf.kind
                    item: modelData
                    lines: shelf.options.lines
                    onActivated: shelf.trackActivated(index)
                }
            }
        }
    }

    DetailLayout {
        id: detail
        anchors.fill: parent
        view: list.view
        heroShown: !root.notFound
        tint: {
            if (root.notFound)
                return "";
            for (const a of root.liveOnly ? root.releases.concat(root.shownAlbums) : root.shownAlbums) {
                const c = PlayerService.coverColor(a);
                if (c !== "")
                    return c;
            }
            return "";
        }

        pageTop: PageHeader {
            // the live layout has no layout or sort to edit
            editable: !root.liveOnly
            onEditRequested: Router.editing = true
            searchPlaceholder: I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(root.artist?.name ?? "")
            searchText: root.filterText
            onSearchEdited: text => root.filterText = text

            DIconButton {
                id: moreButton
                anchors.verticalCenter: parent.verticalCenter
                visible: root.artist !== null
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: artistMenu.open(moreButton)
            }
        }

        hero: DetailHero {
            eyebrow: I18n.tr("Artist", "track list column")
            title: root.shown?.name ?? ""
            waiting: root.waiting
            cover: AlbumArt {
                objectName: "artistPicture"
                anchors.fill: parent
                radius: Theme.fullRadius(width, height)
                item: root.shown
                imageUrl: root.imageUrl
                placeholderIcon: "person"
            }

            Row {
                anchors.left: parent.left
                spacing: Theme.spacingS

                LibraryBadge {
                    named: true
                    anchors.verticalCenter: parent.verticalCenter
                    libraryId: root.shown?.library ?? ""
                }

                AIBadge {
                    anchors.verticalCenter: parent.verticalCenter
                    kind: "artist"
                    libraryId: root.artist?.library ?? ""
                    itemId: root.artist?.id ?? ""
                }

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    visible: text !== ""
                    // a live artist's counts would only be what was loaded
                    text: root.liveOnly ? Phrases.subscribers(root.artist?.subscribers ?? 0) : Phrases.joinAll([Phrases.albums(root.albums.length), root.trackCount > 0 ? Phrases.tracks(root.trackCount) : ""])
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                }
            }

            PlayButtons {
                id: playButtons
                anchors.left: parent.left
                topPadding: Theme.spacingS
                note: keep.blocker
                enabled: root.artist !== null
                onPlay: shuffle => {
                    // a search plays the tracks it found; a live artist plays its top songs as refs
                    if ((root.filtering || root.liveOnly) && shuffle)
                        PlayerService.shuffleTracks(root.shownTracks, root.context, true);
                    else if (root.filtering || root.liveOnly)
                        PlayerService.playTracks(root.shownTracks, undefined, root.context);
                    else
                        PlayerService.playArtist(root.artist, shuffle, root.context.shelf);
                }

                // the artist's favorite, as the service calls it
                DButton {
                    id: subscribe
                    readonly property bool subscribed: root.artist?.favorite === true
                    readonly property string subscribeText: I18n.tr("Subscribe", "button that follows an artist on the service")
                    readonly property string subscribedText: I18n.tr("Subscribed", "button state: the artist is followed on the service")
                    readonly property string blocker: PlayerService.whyNot("subscribe", root.artist)
                    visible: root.liveOnly
                    buttonHeight: playButtons.buttonHeight
                    variant: subscribed ? "tonal" : "outlined"
                    iconName: subscribed ? "check" : "person_add"
                    text: subscribed ? subscribedText : subscribeText
                    reserveText: subscribed ? subscribeText : subscribedText
                    // unsupported: dimmed but clickable, so the reason shows as tooltip and snackbar
                    opacity: blocker === "" ? 1 : Theme.disabledOpacity
                    tooltipText: blocker === "" ? null : blocker
                    Accessible.description: blocker
                    Accessible.checkable: true
                    Accessible.checked: subscribed
                    onClicked: {
                        if (blocker !== "") {
                            PlayerService.notice(blocker);
                            return;
                        }
                        PlayerService.setFavorite("artist", root.artist, !subscribed);
                    }
                }

                // centres the heart on the buttons; anchors inside a Flow stop it from laying out
                Item {
                    visible: !root.liveOnly
                    implicitWidth: heart.width
                    implicitHeight: playButtons.buttonHeight
                    width: implicitWidth
                    height: implicitHeight

                    FavoriteButton {
                        id: heart
                        anchors.verticalCenter: parent.verticalCenter
                        buttonSize: playButtons.buttonHeight
                        kind: "artist"
                        item: root.artist
                    }
                }

                KeepButton {
                    id: keep
                    kind: "artist"
                    item: root.artist
                }
            }
        }

        TrackList {
            id: list
            anchors.fill: parent
            tracks: root.liveOnly ? root.shownTracks : root.view === "tracks" ? root.shownTracks : []
            // the service's play count goes before the duration
            sortKey: root.liveOnly ? "plays" : ""
            context: root.context
            lines: UiConfig.pageOptions("tracks", "").lines
            lineOptions: UiConfig.pageOptions("tracks", "").lineOptions ?? ({})

            // after the albums or tracks, so the artist's own music comes first
            footer: Component {
                Column {
                    width: list.width
                    spacing: PlayerMetrics.sectionSpacing
                    topPadding: visibleChildren.length > 0 ? PlayerMetrics.sectionSpacing : 0

                    LiveShelf {
                        shown: root.hasSongs && root.shownSongs.length > 0
                        title: I18n.tr("All songs", "page and section of every song of an artist")
                        seeAll: ["artistSongs", root.artistId]
                        kind: "track"
                        items: root.shownSongs
                        onTrackActivated: index => PlayerService.playTracks(root.shownSongs, index, root.context)
                    }

                    LiveShelf {
                        shown: !root.releaseSections && root.shownReleaseAlbums.length > 0
                        title: I18n.tr("Albums", "navigation destination")
                        seeAll: ["artistReleases", root.artistId + "/albums"]
                        items: root.shownReleaseAlbums
                        sort: root.releaseSort
                        onSortPicked: sort => root.loadReleases(sort)
                    }

                    LiveShelf {
                        shown: !root.releaseSections && root.shownSingles.length > 0
                        title: I18n.tr("EPs and singles", "an artist's singles and EPs")
                        seeAll: ["artistReleases", root.artistId + "/singles"]
                        items: root.shownSingles
                        sort: root.releaseSort
                        onSortPicked: sort => root.loadReleases(sort)
                    }

                    // the live sections: a row of albums each, with Show all for the rest
                    Repeater {
                        model: root.releaseSections ? root.liveSections : []

                        Column {
                            id: liveSection
                            required property var modelData
                            width: list.width
                            spacing: PlayerMetrics.sectionSpacing

                            Item {
                                width: parent.width
                                height: Math.max(sectionTitle.implicitHeight, showAll.visible ? showAll.height : 0)

                                SectionTitle {
                                    id: sectionTitle
                                    anchors.left: parent.left
                                    anchors.verticalCenter: parent.verticalCenter
                                    width: parent.width - (showAll.visible ? showAll.width + Theme.spacingS : 0)
                                    text: liveSection.modelData.title
                                    elide: Text.ElideRight
                                }

                                DButton {
                                    id: showAll
                                    anchors.right: parent.right
                                    anchors.verticalCenter: parent.verticalCenter
                                    visible: liveSection.modelData.more
                                    enabled: root.loadingSection === ""
                                    text: I18n.tr("Show all", "expands an artist's list of albums")
                                    buttonHeight: Theme.buttonHeightXS
                                    backgroundColor: "transparent"
                                    textColor: Theme.primary
                                    onClicked: root.showAll(liveSection.modelData.id)
                                }
                            }

                            DHorizontalList {
                                width: parent.width
                                height: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight
                                spacing: Theme.spacingXS
                                model: liveSection.modelData.albums

                                delegate: MediaTile {
                                    required property var modelData
                                    width: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2
                                    kind: "album"
                                    item: modelData
                                }
                            }
                        }
                    }

                    LiveShelf {
                        shown: root.shownOwnPlaylists.length > 0
                        title: I18n.tr("Playlists by %1", "artist page section: playlists the artist made, %1 is the artist").arg(root.artist?.name ?? "")
                        kind: "playlist"
                        items: root.shownOwnPlaylists
                    }

                    Column {
                        id: similarSection
                        readonly property SeenArea _seen: SeenArea {
                            area: similarSection
                            shelfId: "similarArtists"
                            entries: root.similar
                            view: similarList
                            otherView: list.view
                        }
                        width: parent.width
                        visible: root.settled && root.similar.length > 0 && !root.filtering
                        spacing: root.liveOnly ? Theme.spacingS : PlayerMetrics.sectionSpacing

                        SectionTitle {
                            visible: !root.liveOnly
                            text: I18n.tr("Similar artists", "artist page section")
                        }

                        // the live layout's carousels all have this title
                        ShelfHeader {
                            visible: root.liveOnly
                            title: I18n.tr("Similar artists", "artist page section")
                            carousel: similarList
                            tileStep: similarList.spacing + PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2
                        }

                        DHorizontalList {
                            id: similarList
                            width: parent.width
                            height: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight
                            spacing: Theme.spacingXS
                            model: root.similar

                            delegate: MediaTile {
                                required property var modelData
                                width: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2
                                kind: "artist"
                                item: modelData
                                shelfId: "similarArtists"
                            }
                        }
                    }
                }
            }

            header: Component {
                DetailTop {
                    layout: detail
                    view: list.view

                    SkeletonShelf {
                        visible: root.waiting && !root.editing
                    }

                    EmptyState {
                        width: parent.width
                        visible: root.notFound
                        iconName: "search_off"
                        title: I18n.tr("Not found", "page title when an album, artist or playlist doesn't exist")
                    }

                    // built only when needed, so the click's frame doesn't pay for it
                    Loader {
                        width: parent.width
                        active: root.failed
                        visible: active
                        sourceComponent: EmptyState {
                            width: parent.width
                            iconName: "cloud_off"
                            title: I18n.tr("Couldn't load the artist", "page title when an artist of an online library can't load")
                            text: Phrases.reason(root.liveFailure?.code, root.liveFailure?.error)
                            actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                            actionIcon: "refresh"
                            onActionClicked: root.retryLive()
                        }
                    }

                    Column {
                        width: parent.width
                        spacing: Theme.spacingXS
                        visible: root.settled && root.biography !== "" && !root.editing

                        StyledText {
                            id: biographyText
                            width: parent.width
                            text: root.biography
                            font.pixelSize: Theme.fontSizeMedium
                            color: Theme.surfaceVariantText
                            wrapMode: Text.WordWrap
                            elide: root.biographyOpen ? Text.ElideNone : Text.ElideRight
                            horizontalAlignment: Text.AlignLeft

                            Binding on maximumLineCount {
                                value: PlayerMetrics.biographyLines
                                when: !root.biographyOpen
                            }
                        }

                        // pulled out by the text button's padding so its label lines up with the text
                        Row {
                            x: -moreLess.leftPadding
                            spacing: Theme.spacingS

                            DButton {
                                id: moreLess
                                visible: biographyText.truncated || root.biographyOpen
                                text: root.biographyOpen ? I18n.tr("Show less", "collapses an artist's biography") : I18n.tr("Show more", "expands an artist's biography")
                                // the other label's width too, so the button doesn't resize when it switches
                                reserveText: root.biographyOpen ? I18n.tr("Show more", "expands an artist's biography") : I18n.tr("Show less", "collapses an artist's biography")
                                buttonHeight: Theme.buttonHeightXS
                                backgroundColor: "transparent"
                                textColor: Theme.primary
                                onClicked: root.biographyOpen = !root.biographyOpen
                            }

                            LinkText {
                                anchors.verticalCenter: parent.verticalCenter
                                visible: (root.info?.biographySource?.name ?? "") !== ""
                                text: I18n.tr("From %1", "where an artist's biography comes from, %1 is the source").arg(root.info?.biographySource?.name ?? "")
                                linked: (root.info?.biographySource?.url ?? "").startsWith("https://")
                                font.pixelSize: Theme.fontSizeSmall
                                color: Theme.surfaceVariantText
                                onActivated: Qt.openUrlExternally(root.info.biographySource.url)
                            }
                        }
                    }

                    SectionTitle {
                        visible: root.settled && root.playlists.length > 0 && !root.editing
                        text: I18n.tr("Playlists with this artist", "artist page section")
                    }

                    DHorizontalList {
                        width: parent.width
                        visible: root.settled && root.playlists.length > 0 && !root.editing
                        height: visible ? PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight : 0
                        spacing: Theme.spacingXS
                        model: root.playlists

                        delegate: MediaTile {
                            required property var modelData
                            width: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2
                            kind: "playlist"
                            item: modelData
                            lines: UiConfig.pageOptions("playlists", "").lines
                        }
                    }

                    DButtonGroup {
                        visible: root.shownSections.length > 1 && !root.notFound && !root.liveOnly
                        size: "small"
                        model: root.shownSections.map(t => UiConfig.typeLabel(t))
                        currentIndex: root.shownSections.indexOf(root.view)
                        onSelectionChanged: (index, selected) => {
                            if (selected)
                                root.setView(root.shownSections[index]);
                        }
                    }

                    StyledText {
                        width: parent.width
                        visible: root.filtering && (root.liveOnly ? root.liveEmpty : (root.view === "albums" ? root.shownAlbums.length : root.shownTracks.length) === 0)
                        text: I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.filterText.trim())
                        font.pixelSize: Theme.fontSizeMedium
                        color: Theme.surfaceVariantText
                        horizontalAlignment: Text.AlignLeft
                    }

                    Column {
                        id: albumSections
                        readonly property bool grid: root.options.layout === "grid"
                        readonly property CountWidth countWidth: CountWidth {
                            item: albumSections
                        }
                        readonly property int columnCount: Math.max(1, Math.floor(countWidth.width / root.tileWidth))
                        readonly property var sections: visible ? Catalog.releaseSections(root.shownAlbums) : []
                        width: parent.width
                        visible: root.view === "albums" && !root.liveOnly
                        spacing: PlayerMetrics.sectionSpacing

                        Repeater {
                            model: albumSections.sections

                            Column {
                                id: section
                                required property var modelData
                                width: albumSections.width
                                spacing: Theme.spacingS

                                SectionTitle {
                                    // albums alone need no title under the Albums switch
                                    visible: albumSections.sections.length > 1 || section.modelData.id !== "albums"
                                    text: root.releaseTitle(section.modelData.id)
                                }

                                Flow {
                                    id: albumFlow
                                    width: parent.width
                                    spacing: albumSections.grid ? 0 : Theme.groupedListGap

                                    Repeater {
                                        model: albumSections.grid ? section.modelData.albums : []

                                        MediaTile {
                                            required property var modelData
                                            width: Math.floor(albumFlow.width / albumSections.columnCount)
                                            tileSize: root.options.tileSize ?? "m"
                                            kind: "album"
                                            item: modelData
                                            lines: root.options.lines
                                        }
                                    }

                                    Repeater {
                                        model: albumSections.grid ? [] : section.modelData.albums

                                        MediaRow {
                                            required property var modelData
                                            required property int index
                                            width: albumFlow.width
                                            kind: "album"
                                            item: modelData
                                            lines: root.options.lines
                                            compact: root.options.layout === "compact"
                                            firstInGroup: index === 0
                                            lastInGroup: index === section.modelData.albums.length - 1
                                        }
                                    }
                                }
                            }
                        }
                    }

                    ShelfHeader {
                        visible: root.liveOnly && root.shownTracks.length > 0
                        title: I18n.tr("Top songs", "artist page section: the artist's most played songs")
                    }
                }
            }
        }
    }

    // layout and lines are the albums'; the tracks follow the Tracks page
    PageEditor {
        shown: root.editing
        kind: "artist"
        itemId: root.artistId
        type: "albums"
        layouts: root.view === "albums" ? ["grid", "list", "compact"] : []
        linesEditable: root.view === "albums"
        sectionsKind: "artist"
        sectionsItemId: root.artistId
        sectionsTitle: I18n.tr("Sections", "page options: the artist page's sections that can be shown")
    }

    MediaMenu {
        id: artistMenu
        kind: "artist"
        item: root.artist
        shelfId: root.context.shelf
        ownPage: true
    }
}
