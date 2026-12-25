pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// Which tracks and artists of a library with Hide AI-generated music off are known as AI-generated, for the
// badge. A badge asks about what it shows; the daemon answers from what it knows at once and sends the rest
// as a catalog.ai event once its check is in. Nothing is asked while the switch is on.
Singleton {
    id: root

    // "t\nlibrary\nid" and "a\nlibrary\nid" of what is known as AI
    property var marked: ({})
    // keys already asked about, so a row built again asks nothing
    property var _asked: ({})
    property int _askedCount: 0
    // library -> {tracks: {id: {id, artist, album}}, artists: {id: true}}
    property var _queue: ({})
    readonly property int batch: 100
    readonly property int keepAsked: 5000

    // the libraries whose switch is off: the only ones with badges
    readonly property string markingLibraries: CatalogService.libraries.filter(l => l.enabled && l.hideAI === false).map(l => l.id).join("\n")
    onMarkingLibrariesChanged: {
        marked = ({});
        _asked = ({});
        _askedCount = 0;
        _queue = ({});
    }

    function marking(libraryId: string): bool {
        return libraryId !== "" && CatalogService.library(libraryId)?.hideAI === false;
    }

    // Whether a track or artist ("track", "artist") is known as AI. A track also counts through its artist.
    function shows(libraryId: string, kind: string, id: string, artistId: string): bool {
        if (id === "" || !marking(libraryId))
            return false;
        if (kind === "artist")
            return marked["a\n" + libraryId + "\n" + id] === true;
        return marked["t\n" + libraryId + "\n" + id] === true || (artistId !== "" && marked["a\n" + libraryId + "\n" + artistId] === true);
    }

    // A badge shows this item: ask about it once.
    function want(libraryId: string, kind: string, id: string, artistId: string, albumId: string) {
        if (id === "" || !marking(libraryId))
            return;
        const key = (kind === "artist" ? "a\n" : "t\n") + libraryId + "\n" + id;
        if (_asked[key])
            return;
        if (_askedCount >= keepAsked) {
            _asked = ({});
            _askedCount = 0;
        }
        _asked[key] = true;
        _askedCount++;
        const q = _queue[libraryId] ?? {
            "tracks": {},
            "artists": {}
        };
        if (kind === "artist") {
            q.artists[id] = true;
        } else {
            q.tracks[id] = {
                "id": id,
                "artist": artistId,
                "album": albumId
            };
            if (artistId !== "")
                q.artists[artistId] = true;
        }
        _queue[libraryId] = q;
        flush.restart();
    }

    function _mark(libraryId: string, tracks: var, artists: var) {
        const next = Object.assign({}, marked);
        for (const id of tracks ?? [])
            next["t\n" + libraryId + "\n" + id] = true;
        for (const id of artists ?? [])
            next["a\n" + libraryId + "\n" + id] = true;
        marked = next;
    }

    function _send() {
        const queue = _queue;
        _queue = ({});
        for (const libraryId in queue) {
            const tracks = Object.values(queue[libraryId].tracks);
            const artists = Object.keys(queue[libraryId].artists);
            for (let i = 0; i < Math.max(tracks.length, artists.length, 1); i += batch) {
                DaemonBridge.call("catalog.aiMarks", {
                    "library": libraryId,
                    "tracks": tracks.slice(i, i + batch),
                    "artists": artists.slice(i, i + batch)
                }, reply => {
                    if (!reply.error && root.marking(libraryId))
                        root._mark(libraryId, reply.tracks, reply.artists);
                }, 0, true);
            }
        }
    }

    // a row scrolled in with its neighbours asks once for all of them
    Timer {
        id: flush
        interval: 80
        onTriggered: root._send()
    }

    Component.onCompleted: DaemonBridge.subscribeTopic("catalog.ai", e => {
        if (root.marking(e.library ?? ""))
            root._mark(e.library, e.tracks, e.artists);
    })
}
