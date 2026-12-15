pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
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
    property bool liveFailed: false
    readonly property string libraryId: albumId.slice(0, Math.max(0, albumId.indexOf(":")))
    readonly property bool liveCapable: CatalogService.enabledLibrary(libraryId) && PlayerService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool missing: PlayerService.albumMissing(albumId)
    // the id to ask the library for: only once the catalog is known not to hold it
    readonly property string liveKey: !catalogAlbum && liveCapable && missing ? albumId : ""
    readonly property var album: catalogAlbum ?? (liveAlbum?.id === albumId ? liveAlbum : null)
    readonly property bool live: !catalogAlbum && album !== null
    readonly property var tracks: catalogAlbum ? PlayerService.albumTracks(catalogAlbum.id) : album?.tracks ?? []
    readonly property var options: UiConfig.pageOptions("album", album?.id ?? "")
    readonly property bool editing: Router.editing
    readonly property bool notFound: missing && (!liveCapable || liveFailed)
    readonly property var context: ({
            "type": "album",
            "id": root.album?.id ?? "",
            "name": root.album?.title ?? ""
        })
    // a disc header per disc, when the album has more than one
    readonly property bool byDisc: options.group === "disc" && tracks.some(t => t.disc !== tracks[0].disc)
    readonly property var shownTracks: byDisc ? tracks.map(t => Object.assign({}, t, {
            "discLabel": I18n.tr("Disc %1", "album page section header, %1 is the disc number").arg(t.disc)
        })) : tracks
    // the album may load after the page opens (catalog still coming in)
    readonly property string loadKey: catalogAlbum?.id ?? ""
    // the cover card beside the tracks; narrow windows and edit mode stack
    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool sideBySide: UiConfig.albumSideBySide && countWidth.width >= PlayerMetrics.albumSideBySideMinWidth && !editing && !notFound
    readonly property real cardWidth: Math.min(PlayerMetrics.albumPaneMaxWidth, Math.round((width - PlayerMetrics.pagePadding * 2) * PlayerMetrics.albumPaneRatio))

    onLoadKeyChanged: PlayerService.loadAlbum(loadKey)
    // also runs once at creation: the key differs from the default then
    onLiveKeyChanged: loadLive()

    function loadLive() {
        const key = liveKey;
        liveAlbum = null;
        liveFailed = false;
        if (key === "")
            return;
        const cut = key.indexOf(":");
        OnlineCatalogService.album(key.slice(0, cut), key.slice(cut + 1), reply => {
            if (root?.liveKey !== key)
                return;
            if (reply.error)
                root.liveFailed = true;
            else if (reply.live)
                root.liveAlbum = reply;
        });
    }

    PageTint {
        seed: root.editing || root.notFound ? "" : PlayerService.coverColor(root.album)
        // fixed side by side, where the header row and the card don't scroll
        scroll: root.sideBySide ? 0 : list.view.contentY - list.view.originY
    }

    TrackList {
        id: list
        anchors.fill: parent
        anchors.topMargin: root.sideBySide ? fixedHeader.height : 0
        anchors.leftMargin: PlayerMetrics.pagePadding + (root.sideBySide && !I18n.isRtl ? root.cardWidth + Theme.spacingL : 0)
        anchors.rightMargin: PlayerMetrics.pagePadding + (root.sideBySide && I18n.isRtl ? root.cardWidth + Theme.spacingL : 0)
        tracks: root.shownTracks
        sectionProperty: root.byDisc ? "discLabel" : ""
        layout: root.options.layout
        context: root.context
        showArt: false
        numbered: true
        lines: root.options.lines
        lineOptions: root.options.lineOptions ?? ({})

        header: Component {
            Column {
                width: list.width
                spacing: PlayerMetrics.sectionSpacing
                bottomPadding: root.sideBySide ? 0 : PlayerMetrics.sectionSpacing

                Loader {
                    width: parent.width
                    active: !root.sideBySide
                    visible: active
                    sourceComponent: headerRow
                    // Reset only shows while editing, which always stacks
                    onLoaded: (item as PageHeader).resetRequested.connect(() => (editorLoader.item as PageEditor)?.reset())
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
                        kind: "album"
                        itemId: root.album?.id ?? ""
                        type: "tracks"
                        scopeThis: I18n.tr("This album", "page edit scope")
                        scopeAll: I18n.tr("All albums", "page edit scope")
                        layouts: ["list", "compact"]
                        itemType: "track"

                        SettingsToggleRow {
                            text: I18n.tr("Group by disc", "page edit mode: a header per disc on an album page")
                            checked: editor.options.group === "disc"
                            onToggled: value => editor.apply({
                                    "group": value ? "disc" : ""
                                })
                        }
                    }
                }

                EmptyState {
                    width: parent.width
                    visible: root.notFound
                    iconName: "search_off"
                    title: I18n.tr("Not found", "page title when an album, artist or playlist doesn't exist")
                }

                Loader {
                    width: parent.width
                    active: !root.sideBySide && !root.editing && !root.notFound
                    visible: active
                    sourceComponent: hero
                }
            }
        }
    }

    // side by side: the header row stays put above the card and the tracks
    Loader {
        id: fixedHeader
        x: PlayerMetrics.pagePadding
        width: root.width - PlayerMetrics.pagePadding * 2
        active: root.sideBySide
        visible: active
        sourceComponent: headerRow
    }

    // built only side by side
    Loader {
        x: I18n.isRtl ? root.width - PlayerMetrics.pagePadding - width : PlayerMetrics.pagePadding
        y: fixedHeader.height
        width: root.cardWidth
        active: root.sideBySide
        visible: active

        sourceComponent: Rectangle {
            readonly property real paneHeight: root.height - fixedHeader.height - PlayerMetrics.pagePadding - Router.pageEndInset
            height: Math.min(cardHero.height + Theme.spacingXL * 2, paneHeight)
            color: Theme.surfaceContainerHigh
            radius: Theme.cornerRadiusXL

            DFlickable {
                anchors.fill: parent
                anchors.margins: Theme.spacingXL
                clip: true
                contentHeight: cardHero.height
                interactive: contentHeight > height
                showScrollBar: interactive

                Loader {
                    id: cardHero
                    width: parent.width
                    sourceComponent: hero
                }
            }
        }
    }

    Component {
        id: headerRow

        PageHeader {
            title: root.editing ? root.album?.title ?? "" : ""
            editable: true
            editing: root.editing
            onEditRequested: Router.editing = true
            onDone: Router.editing = false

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
    }

    Component {
        id: hero

        DetailHero {
            card: root.sideBySide
            maxHeight: root.sideBySide ? root.height - fixedHeader.height - PlayerMetrics.pagePadding - Theme.spacingXL * 2 : 0
            eyebrow: I18n.tr("Album", "an album: page label, list column, ReplayGain mode")
            title: root.album?.title ?? ""
            cover: AlbumArt {
                anchors.fill: parent
                radius: Theme.cornerRadiusXL
                item: root.album
            }

            ArtistLinks {
                width: Math.min(implicitWidth, parent.width)
                artists: root.album?.artists ?? []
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
                    anchors.verticalCenter: parent.verticalCenter
                    libraryId: root.album?.library ?? ""
                }

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, facts.width - (factsBadge.visible ? factsBadge.width + facts.spacing : 0))
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    text: Phrases.joinAll([root.album?.year || "", root.album?.genre ?? "", Phrases.tracks(root.tracks.length), Format.duration(root.album?.duration ?? 0)])
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                }
            }

            Row {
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
                topPadding: Theme.spacingS
                note: download.blocker
                onPlay: shuffle => {
                    if (!root.live)
                        PlayerService.playAlbum(root.album.id, shuffle);
                    else if (shuffle)
                        PlayerService.shuffleTracks(root.tracks, root.context, true);
                    else
                        PlayerService.playTracks(root.tracks, 0, root.context);
                }

                DIconButton {
                    size: "m"
                    variant: "tonal"
                    iconName: "playlist_add"
                    tooltipText: I18n.tr("Add to playlist", "track row action")
                    Accessible.name: tooltipText
                    onClicked: Router.pickPlaylist(root.tracks)
                }

                DownloadButton {
                    id: download
                    kind: "album"
                    // nothing is stored before the album is saved
                    item: root.live ? null : root.album
                }
            }
        }
    }

    MediaMenu {
        id: albumMenu
        kind: "album"
        item: root.album
    }
}
