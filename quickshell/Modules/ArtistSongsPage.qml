pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Every song of an online artist, loaded a page at a time as the list nears its end, to play in order or shuffled.
Item {
    id: root

    // the window sets it at creation
    property string itemId
    readonly property string artistId: itemId
    readonly property int idCut: artistId.indexOf(":")
    readonly property string libraryId: idCut > 0 ? artistId.slice(0, idCut) : ""
    readonly property string rawId: idCut > 0 ? artistId.slice(idCut + 1) : ""
    property string artistName: ""
    // "newest" or "plays"; runtime only
    property string sort: "newest"
    readonly property var sorts: [
        {
            "id": "newest",
            "text": I18n.tr("Newest first", "sort of an artist's songs or releases")
        },
        {
            "id": "plays",
            "text": I18n.tr("Most played", "sort of an artist's songs")
        }
    ]
    property var tracks: []
    // the next page's cursor
    property string cursor: ""
    // the last page came
    property bool ended: false
    property bool loading: false
    property bool failed: false
    // an artist without songs has nothing to play
    readonly property bool playable: libraryId !== "" && !(ended && tracks.length === 0)
    // "play" or "shuffle" once the remaining pages are in
    property string pendingPlay: ""
    readonly property int picks: PlayerService.picks
    onPicksChanged: pendingPlay = ""
    // a new list (artist or sort) drops the answers asked for the one before
    property int generation: 0
    readonly property var context: ({
            "type": "artist",
            "id": root.artistId,
            "name": root.artistName
        })

    // within a screen of the end; true while the rows don't fill the view
    readonly property bool nearEnd: list.rowsReady && list.view.contentY + list.view.height * 2 >= list.view.originY + list.view.contentHeight
    onNearEndChanged: {
        if (nearEnd && !failed)
            loadMore();
    }

    // also runs once at creation: the ids differ from the default then
    // an account change or the AI filter switched asks again
    readonly property string listKey: artistId + "\n" + sort + "\n" + OnlineCatalogService.accountRevision(libraryId)
    onListKeyChanged: restart()
    onArtistIdChanged: loadName()

    function restart() {
        generation++;
        tracks = [];
        cursor = "";
        ended = libraryId === "";
        loading = false;
        failed = false;
        pendingPlay = "";
        loadMore();
    }

    function loadName() {
        artistName = "";
        if (libraryId === "")
            return;
        const id = artistId;
        OnlineCatalogService.artist(libraryId, rawId, reply => {
            if (root?.artistId === id && !reply.error)
                root.artistName = reply.artist?.name ?? "";
        });
    }

    function loadMore() {
        if (loading || ended)
            return;
        loading = true;
        failed = false;
        const asked = generation;
        OnlineCatalogService.artistSongs(libraryId, rawId, sort, cursor, reply => {
            if (root?.generation !== asked)
                return;
            root.loading = false;
            if (reply.error) {
                root.failed = true;
                if (root.pendingPlay !== "")
                    PlayerService.notice(I18n.tr("Couldn't load the tracks", "toast when the tracks of an album or playlist can't be loaded"));
                root.pendingPlay = "";
                return;
            }
            root.tracks = root.tracks.concat(reply.items);
            root.cursor = reply.cursor;
            root.ended = reply.cursor === "";
            Qt.callLater(root.next);
        });
    }

    // after a page: play once the list is whole, else go on while a play waits or the view is near its end
    function next() {
        if (pendingPlay !== "" && ended)
            playNow();
        else if (pendingPlay !== "" || nearEnd)
            loadMore();
    }

    function play(shuffle) {
        pendingPlay = shuffle ? "shuffle" : "play";
        next();
    }

    function playNow() {
        const shuffle = pendingPlay === "shuffle";
        pendingPlay = "";
        if (tracks.length === 0)
            return;
        if (shuffle)
            PlayerService.shuffleTracks(tracks, context, true);
        else
            PlayerService.playTracks(tracks, undefined, context);
    }

    PageHeader {
        id: pageHeader
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: I18n.tr("All songs", "page and section of every song of an artist")
        subtitle: root.artistName

        ArtistSortButton {
            anchors.verticalCenter: parent.verticalCenter
            sorts: root.sorts
            sort: root.sort
            onPicked: id => root.sort = id
        }
    }

    TrackList {
        id: list
        anchors.top: pageHeader.bottom
        anchors.topMargin: PlayerMetrics.sectionSpacing
        anchors.bottom: parent.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        tracks: root.tracks
        context: root.context
        lines: ["album"]
        // the service's play count goes before the duration
        sortKey: "plays"

        header: Component {
            Column {
                width: list.width
                spacing: PlayerMetrics.sectionSpacing
                bottomPadding: PlayerMetrics.sectionSpacing

                Row {
                    spacing: Theme.spacingS
                    LayoutMirroring.enabled: I18n.isRtl

                    DButton {
                        text: I18n.tr("Play", "button that starts playback")
                        iconName: "play_arrow"
                        buttonHeight: Theme.buttonHeightM
                        busy: root.pendingPlay === "play"
                        enabled: root.playable
                        onClicked: root.play(false)
                    }

                    DButton {
                        text: I18n.tr("Shuffle", "button or mode that plays in random order")
                        iconName: "shuffle"
                        buttonHeight: Theme.buttonHeightM
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        busy: root.pendingPlay === "shuffle"
                        enabled: root.playable
                        onClicked: root.play(true)
                    }
                }
            }
        }

        footer: Component {
            Item {
                width: list.width
                implicitHeight: root.loading ? loadingRow.height + Theme.spacingL * 2 : root.failed ? failure.implicitHeight : 0

                Row {
                    id: loadingRow
                    anchors.centerIn: parent
                    visible: root.loading
                    spacing: Theme.spacingM

                    LoadingIndicator {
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

                EmptyState {
                    id: failure
                    width: parent.width
                    visible: root.failed && !root.loading
                    iconName: "cloud_off"
                    text: I18n.tr("Couldn't load the tracks", "toast when the tracks of an album or playlist can't be loaded")
                    actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                    actionIcon: "refresh"
                    onActionClicked: root.loadMore()
                }
            }
        }
    }
}
