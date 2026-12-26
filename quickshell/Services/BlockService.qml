pragma Singleton

import QtQuick
import Quickshell
import qs.Common
import "Blocked.js" as Blocked
import "Recommend.js" as Recommend

// The songs and artists the user blocked, kept by the daemon.
Singleton {
    id: root

    // [{library, id, title, artist}], the latest first
    property var songs: []
    // [{library, artistId, artist}]
    property var artists: []
    readonly property var index: Blocked.index(songs, artists)
    property bool _moving: false

    function songBlocked(track) {
        return Blocked.hasSong(index, track);
    }

    // whether a suggestion of this item is left out
    function hides(kind, item) {
        return Blocked.hides(index, kind, item);
    }

    // artist: {library, artistId, artist} of Suggestions.artistOf
    function artistBlocked(artist) {
        return Recommend.hides(index.artists, artist);
    }

    // lists change at once; the daemon's answer replaces them
    function blockSong(track) {
        const entry = {
            "library": track.library,
            "id": track.id,
            "title": track.title ?? "",
            "artist": track.artist ?? ""
        };
        songs = [entry].concat(songs);
        _change("blocked.addSong", Object.assign({
            "favorite": CatalogService.withMarks(track).favorite === true
        }, entry));
    }

    function unblockSong(song) {
        songs = songs.filter(s => !(s.library === song.library && s.id === song.id));
        _change("blocked.removeSong", {
            "library": song.library,
            "id": song.id
        });
    }

    function blockArtist(artist) {
        artists = artists.concat([artist]);
        _change("blocked.addArtist", artist);
    }

    function unblockArtist(artist) {
        const gone = Recommend.hiddenIndex([artist]);
        artists = artists.filter(a => !Recommend.hides(gone, a));
        _change("blocked.removeArtist", artist);
    }

    function _change(method, params) {
        DaemonBridge.request(method, params, I18n.tr("Couldn't save the choice", "toast when suggesting less of an artist or blocking one fails"), () => root._load(), () => root._load());
    }

    function _load() {
        DaemonBridge.call("blocked.list", null, reply => {
            if (reply.error)
                return;
            // suggestions are cut anew by every assignment
            if (!Blocked.sameSongs(root.songs, reply.songs ?? []))
                root.songs = reply.songs ?? [];
            if (!Blocked.sameArtists(root.artists, reply.artists ?? []))
                root.artists = reply.artists ?? [];
        }, undefined, true);
    }

    function _moveHidden() {
        if (_moving || !DaemonBridge.subscribed || (SettingsData.hiddenItems?.length ?? 0) === 0)
            return;
        _moving = true;
        Blocked.move(SettingsData.hiddenItems, (songs, done) => DaemonBridge.call("blocked.import", {
                "songs": songs
            }, reply => done(!reply.error)), () => SettingsData.hiddenItems = [], () => root._moving = false);
    }

    function _start() {
        _load();
        _moveHidden();
    }

    function _dislikeFailed(event) {
        const name = CatalogService.libraryName(event.library);
        DaemonBridge.notice(event.disliked ? I18n.tr("Couldn't send the dislike to %1", "toast, %1 is a library").arg(name) : I18n.tr("Couldn't remove the dislike in %1", "toast, %1 is a library").arg(name));
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("blocked", event => {
            if (event?.type === "dislikeFailed")
                root._dislikeFailed(event);
            else
                root._load();
        });
        if (DaemonBridge.subscribed)
            _start();
    }

    // a restored backup of an earlier version brings the list back
    Connections {
        target: SettingsData

        function onHiddenItemsChanged() {
            root._moveHidden();
        }
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._start();
        }
    }
}
