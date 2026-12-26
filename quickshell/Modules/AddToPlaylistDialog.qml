pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

WindowDialog {
    id: root

    readonly property var tracks: Router.playlistPick

    function close() {
        Router.pickPlaylist([]);
    }

    opened: tracks.length > 0
    title: tracks.length === 1 ? I18n.tr("Playlists with “%1”", "add to playlist dialog title for one track").arg(tracks[0].title) : I18n.tr("Playlists with these %1 tracks", "add to playlist dialog title for several tracks").arg(tracks.length)
    acceptEnabled: false
    onRejected: close()
    onOpenedChanged: {
        if (opened)
            list.refresh();
    }

    PlaylistPickList {
        id: list
        width: parent.width
        tracks: root.tracks
        reason: Router.playlistPickReason
        onNewRequested: {
            const picked = root.tracks;
            const reason = Router.playlistPickReason;
            root.close();
            newPlaylist.show(picked, reason);
        }
    }

    NewPlaylistDialog {
        id: newPlaylist
        host: root
    }

    actions: [
        DButton {
            text: I18n.tr("Done", "edit mode finish button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.close()
        }
    ]
}
