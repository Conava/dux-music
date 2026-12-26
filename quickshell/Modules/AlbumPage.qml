pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings
import "../Common/Format.js" as Format

Item {
    id: root

    // the window sets it at creation
    property string itemId
    readonly property string albumId: itemId
    readonly property var catalogAlbum: PlayerService.album(albumId)
    // the answer of catalog.album for an album outside the library; null until it arrives or when it fails
    property var liveAlbum: null
    // the failed answer ({error, code}) of the library, null while it is fine
    property var liveFailure: null
    readonly property bool liveFailed: liveFailure !== null
    readonly property string libraryId: albumId.slice(0, Math.max(0, albumId.indexOf(":")))
    readonly property bool liveCapable: CatalogService.enabledLibrary(libraryId) && PlayerService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool missing: PlayerService.albumMissing(albumId)
    // the id to ask the library for: only once the catalog is known not to hold it
    readonly property string liveKey: !catalogAlbum && liveCapable && missing ? albumId : ""
    readonly property var album: catalogAlbum ?? (liveAlbum?.id === albumId ? liveAlbum : null)
    // what the click knew of the album: its header until the answer arrives
    readonly property var seed: Router.seedOf("album", albumId)
    readonly property var shown: album ?? seed
    // the answer is on its way: the rows are stand-ins
    readonly property bool loading: album === null && !notFound && !failed
    readonly property bool live: !catalogAlbum && album !== null
    readonly property var tracks: catalogAlbum ? PlayerService.albumTracks(catalogAlbum.id) : album?.tracks ?? []
    readonly property var options: UiConfig.pageOptions("album", albumId)
    readonly property bool editing: Router.editing
    readonly property bool notFound: missing && (!liveCapable || liveFailure?.code === "notFound")
    // the library couldn't answer: offline, unreachable, limited
    readonly property bool failed: missing && liveCapable && liveFailed && !notFound
    readonly property var context: ({
            "type": "album",
            "id": root.album?.id ?? "",
            "name": root.album?.title ?? "",
            "shelf": Router.fromShelf
        })
    // a disc header per disc, when the album has more than one
    readonly property bool byDisc: options.group === "disc" && tracks.some(t => t.disc !== tracks[0].disc)
    // one title per disc, whichever of its tracks carries it
    readonly property var discTitles: tracks.reduce((all, t) => {
        if (t.discTitle)
            all[t.disc] = t.discTitle;
        return all;
    }, {})
    readonly property var shownTracks: byDisc ? tracks.map(t => {
        const title = discTitles[t.disc];
        return Object.assign({}, t, {
            "discLabel": title ? I18n.tr("Disc %1: %2", "album page section header, %1 is the disc number and %2 its title").arg(t.disc).arg(title) : I18n.tr("Disc %1", "album page section header, %1 is the disc number").arg(t.disc)
        });
    }) : tracks
    // the album may load after the page opens (catalog still coming in)
    readonly property string loadKey: catalogAlbum?.id ?? ""
    readonly property bool sideBySide: options.detailLayout === "sideBySide" && !notFound

    onLoadKeyChanged: PlayerService.loadAlbum(loadKey)
    // also runs once at creation: the key differs from the default then
    onLiveKeyChanged: loadLive()

    function loadLive() {
        const key = liveKey;
        liveAlbum = null;
        liveFailure = null;
        if (key === "")
            return;
        const cut = key.indexOf(":");
        OnlineCatalogService.album(key.slice(0, cut), key.slice(cut + 1), reply => {
            if (root?.liveKey !== key)
                return;
            if (reply.error)
                root.liveFailure = reply;
            else if (reply.live)
                root.liveAlbum = reply;
        });
    }

    DetailLayout {
        id: detail
        anchors.fill: parent
        view: list.view
        sideBySide: root.sideBySide
        heroShown: !root.notFound
        tint: root.notFound ? "" : PlayerService.coverColor(root.shown)

        pageTop: PageHeader {
            editable: true
            onEditRequested: Router.editing = true

            DIconButton {
                id: moreButton
                visible: !root.notFound
                anchors.verticalCenter: parent.verticalCenter
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: albumMenu.open(moreButton)
            }
        }

        hero: DetailHero {
            eyebrow: I18n.tr("Album", "an album: page label, list column, ReplayGain mode")
            title: root.shown?.title ?? ""
            waiting: root.loading
            cover: AlbumArt {
                anchors.fill: parent
                radius: Theme.cornerRadiusXL
                item: root.shown
            }

            ArtistLinks {
                anchors.left: parent.left
                width: Math.min(implicitWidth, parent.width)
                artists: root.shown?.artists ?? []
                fontSize: Theme.fontSizeLarge
                fontWeight: Theme.fontWeightMedium
                color: Theme.primary
            }

            Row {
                id: facts
                width: parent.width
                spacing: Theme.spacingS

                LibraryBadge {
                    id: factsBadge
                    named: true
                    anchors.verticalCenter: parent.verticalCenter
                    libraryId: root.shown?.library ?? ""
                }

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, facts.width - (factsBadge.visible ? factsBadge.width + facts.spacing : 0))
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    text: Phrases.joinAll([root.shown?.year || "", root.album?.genre ?? "", root.loading ? "" : Phrases.tracks(root.tracks.length), (root.album?.duration ?? 0) > 0 ? Format.duration(root.album.duration) : ""])
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                }
            }

            Row {
                anchors.left: parent.left
                spacing: Theme.spacingS

                FavoriteButton {
                    anchors.verticalCenter: parent.verticalCenter
                    kind: "album"
                    item: root.album
                }

                RatingStars {
                    anchors.verticalCenter: parent.verticalCenter
                    kind: "album"
                    item: root.album
                }
            }

            PlayButtons {
                anchors.left: parent.left
                topPadding: Theme.spacingS
                note: keep.blocker
                enabled: root.album !== null
                onPlay: shuffle => {
                    if (!root.live)
                        PlayerService.playAlbum(root.album.id, shuffle, undefined, null, root.context.shelf);
                    else if (shuffle)
                        PlayerService.shuffleTracks(root.tracks, root.context, true);
                    else
                        PlayerService.playTracks(root.tracks, undefined, root.context);
                }

                DIconButton {
                    size: "m"
                    variant: "tonal"
                    iconName: "playlist_add"
                    tooltipText: I18n.tr("Add to playlist", "track row action")
                    Accessible.name: tooltipText
                    onClicked: Router.pickPlaylist(root.tracks)
                }

                KeepButton {
                    id: keep
                    kind: "album"
                    item: root.album
                }
            }
        }

        TrackList {
            id: list
            anchors.fill: parent
            tracks: root.shownTracks
            sectionProperty: root.byDisc ? "discLabel" : ""
            layout: root.options.layout
            context: root.context
            showArt: false
            numbered: true
            lines: root.options.lines
            lineOptions: root.options.lineOptions ?? ({})

            header: Component {
                DetailTop {
                    layout: detail
                    view: list.view

                    SkeletonRows {
                        visible: root.loading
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
                            title: I18n.tr("Couldn't load the album", "page title when an album of an online library can't load")
                            text: Phrases.reason(root.liveFailure?.code, root.liveFailure?.error)
                            actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                            actionIcon: "refresh"
                            onActionClicked: root.loadLive()
                        }
                    }
                }
            }
        }
    }

    PageEditor {
        id: editor
        shown: root.editing
        kind: "album"
        itemId: root.album?.id ?? ""
        type: "tracks"
        layouts: ["list", "compact"]
        coverChoice: true
        coverRoom: detail.wide

        SettingsToggleRow {
            text: I18n.tr("Group by disc", "page edit mode: a header per disc on an album page")
            checked: editor.options.group === "disc"
            onToggled: value => editor.apply({
                    "group": value ? "disc" : ""
                })
        }
    }

    MediaMenu {
        id: albumMenu
        kind: "album"
        item: root.album
        shelfId: root.context.shelf
        ownPage: true
    }
}
