pragma Singleton

import QtQuick
import Quickshell
import qs.Common
import "Recommend.js" as Recommend

// The app's own suggestions for Home, prepared by the daemon, and the artists the user wants less of.
Singleton {
    id: root

    // [{id, seed, first, items: [{type, item}]}]; a shelf with too little to go by isn't there
    property var shelves: []
    // the daemon has answered in full, so a missing shelf is empty rather than on its way
    property bool loaded: false
    // an answer that never gets complete must not hold the room of its shelves for good
    readonly property int waitMax: 10000
    property string timeOfDayTitle: _partOfDay()
    // Home or a shelf's own page shows these shelves; without either nothing is asked for
    property bool onHome: false
    property bool onPage: false
    readonly property bool active: onHome || onPage
    // the last answer was an error
    property bool failed: false
    property real _asked: 0
    property bool _asking: false
    property bool _again: false
    // a refresh is being answered
    property bool redrawing: false
    // putting every shelf together anew takes a while
    readonly property int redrawTimeout: 90000
    // the daemon says when a shelf changed; this only follows the time of day
    readonly property int maxAge: 1800000

    property var _answer: null
    // an item is the catalog's own copy once its library is loaded, a playlist once it is listed
    readonly property string _catalog: JSON.stringify([CatalogService.libraries.map(l => [l.id, l.enabled]), CatalogService.albumLibraries, PlaylistService.playlists.map(p => p.id)])
    on_CatalogChanged: if (_answer)
        _apply()

    onActiveChanged: if (active && Date.now() - _asked > maxAge)
        refresh()

    function refresh() {
        if (_asking) {
            _again = true;
            return;
        }
        _asking = true;
        _again = false;
        DaemonBridge.call("recs.home", null, reply => {
            root._asking = false;
            root.failed = reply.error !== undefined;
            root.loaded = root.loaded || reply.preparing !== true && reply.code !== "daemonOffline";
            if (!reply.error) {
                root._asked = Date.now();
                root._answer = reply;
                root._apply();
            }
            if (root._again)
                root.refresh();
        }, undefined, true);
    }

    // draws every shelf anew, or the one named; done(ok)
    function redraw(done, shelf) {
        redrawing = true;
        DaemonBridge.call("recs.refresh", shelf ? {
            "shelf": shelf
        } : null, reply => {
            if (!reply.error) {
                root._asked = Date.now();
                root._answer = reply;
                root._apply();
            }
            root.redrawing = false;
            done(!reply.error);
        }, redrawTimeout, true);
    }

    function _apply() {
        const next = Recommend.shelves(_answer, {
            "online": library => CatalogService.hasCapability(library, "onlineCatalog"),
            "track": (id, library) => CatalogService.track({
                    "library": library,
                    "id": id
                }),
            "album": id => CatalogService.album(id),
            "artist": id => CatalogService.artist(id),
            "playlist": id => PlaylistService.playlist(id)
        }, library => CatalogService.enabledLibrary(library));
        // the same answer again rebuilds no tile
        if (JSON.stringify(next) !== JSON.stringify(shelves))
            shelves = next;
        timeOfDayTitle = _partOfDay();
        const ids = next.map(s => s.id);
        if (_answer.preparing !== true && JSON.stringify(ids) !== JSON.stringify(SettingsData.suggestedShelves))
            SettingsData.suggestedShelves = ids;
    }

    // the daemon divides the day at the same hours
    function _partOfDay() {
        const hour = new Date().getHours();
        if (hour < 5 || hour >= 21)
            return I18n.tr("Night", "home shelf title: suggestions for this time of day");
        if (hour < 12)
            return I18n.tr("Morning", "home shelf title: suggestions for this time of day");
        if (hour < 17)
            return I18n.tr("Afternoon", "home shelf title: suggestions for this time of day");
        return I18n.tr("Evening", "home shelf title: suggestions for this time of day");
    }

    // a shelf that had something last time keeps its room until the daemon answers
    function expects(id) {
        return !loaded && SettingsData.suggestedShelves.indexOf(id) >= 0;
    }

    function shelf(id) {
        return Recommend.shelfOf(shelves, id);
    }

    // artist: {library, artistId, artist} of Suggestions.artistOf
    function less(artist) {
        _change("recs.less", artist);
    }

    // takes the last less or block of this artist back
    function undo(artist) {
        _change("recs.undo", artist);
    }

    function _change(method, artist) {
        DaemonBridge.request(method, artist, I18n.tr("Couldn't save the choice", "toast when suggesting less of an artist or blocking one fails"));
    }

    function _start() {
        if (active || loaded)
            refresh();
    }

    Timer {
        interval: root.waitMax
        running: root.active && !root.loaded
        onTriggered: root.loaded = true
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("recs", () => {
            if (root.active)
                root.refresh();
            else
                root._asked = 0;
        });
        if (DaemonBridge.subscribed)
            _start();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._start();
        }
    }
}
