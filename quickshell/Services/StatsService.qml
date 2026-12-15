pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog

// This device's play history: the History page, recently played and most played shelves.
Singleton {
    id: root

    readonly property var log: Log.scoped("StatsService")

    // [track + {playedAt}], newest first; loaded while the History page asks for it
    property var history: []
    property bool historyEnd: false
    property var recentTracks: []
    // recentTracks has been read once, so an empty list is the history's
    property bool recentLoaded: false
    property var recentAlbums: []
    // most played tracks over every library, all time; null until first used
    property var topTracks: null
    // the Statistics page's range in days while it shows, 0 otherwise; statistics keeps the last reply
    property int statsDays: 0
    property var statistics: null
    property bool statsLoading: false

    onStatsDaysChanged: _loadStatistics(false)

    // more: the next page after what is loaded
    function loadHistory(more) {
        if (_historyBusy || (more && historyEnd))
            return;
        _historyBusy = true;
        const params = {
            "limit": PlayerMetrics.historyPage
        };
        // the daemon pages with played_at < before: ask one second later and drop what is already here, so
        // plays sharing the edge second aren't skipped
        const last = more && history.length > 0 ? history[history.length - 1].playedAt : 0;
        if (last > 0)
            params.before = last + 1;
        DaemonBridge.call("history.list", params, result => {
            root._historyBusy = false;
            if (result.error) {
                root.log.warn("history.list", result.error);
                DaemonBridge.notice(I18n.tr("Couldn't load the history", "toast when the play history can't be loaded"));
                return;
            }
            const seen = {};
            for (const h of last > 0 ? root.history : []) {
                if (h.playedAt >= last)
                    seen[h.playedAt + "|" + Catalog.key(h)] = true;
            }
            const page = result.map(h => Object.assign(Catalog.track(h.track), {
                    "playedAt": h.playedAt
                })).filter(h => !seen[h.playedAt + "|" + Catalog.key(h)]);
            root.history = last > 0 ? root.history.concat(page) : page;
            root.historyEnd = result.length < PlayerMetrics.historyPage;
            root._historyLoaded = true;
        });
    }

    function clearHistory() {
        DaemonBridge.request("history.clear", null, I18n.tr("Couldn't clear the history", "toast when clearing the play history fails"));
    }

    // fetched on first use and after each counted play
    function mostPlayed() {
        if (topTracks === null) {
            // later, so the asking binding doesn't depend on the state this sets
            Qt.callLater(root._wantTop);
            return [];
        }
        return topTracks.map(t => Object.assign({}, CatalogService.track(t) ?? t, {
                "playCount": t.playCount
            })).filter(t => CatalogService.enabledLibrary(t.library));
    }

    property bool _historyBusy: false
    property int _statsRequest: 0
    property bool _historyLoaded: false
    // "" (not used yet) | "wanted" | "pending" | "done"
    property string _topState: ""

    // A play doesn't bump counts in the loaded catalog (that would re-sort every list showing it);
    // the shelves refetch, the catalog shows new counts on its next load
    function _onHistoryEvent(e) {
        if (e.type === "cleared") {
            history = [];
            historyEnd = true;
            // local play counts are this device's history
            CatalogService.refreshLibraries(true);
        } else if (e.track && _historyLoaded)
            history = [Object.assign(Catalog.track(e.track), {
                    "playedAt": e.playedAt
                })].concat(history);
        statsRefresh.restart();
    }

    function _refreshStats() {
        DaemonBridge.request("history.recent", {
            "kind": "track",
            "limit": PlayerMetrics.shelfFetchLimit
        }, null, list => {
            root.recentTracks = list.map(h => Catalog.track(h.track));
            root.recentLoaded = true;
        });
        DaemonBridge.request("history.recent", {
            "kind": "album",
            "limit": PlayerMetrics.shelfFetchLimit
        }, null, list => root.recentAlbums = list.map(h => Catalog.album(h.album)));
        if (_topState !== "")
            _topState = "wanted";
        _refreshTop();
        _loadStatistics(true);
    }

    // background refreshes fail quietly; only a range the user picked says so
    function _loadStatistics(background) {
        // a reply to an older request (another range, or the page gone) is dropped
        const request = ++_statsRequest;
        const days = statsDays;
        statsLoading = days > 0;
        if (days <= 0)
            return;
        DaemonBridge.request("history.stats", {
            "days": days
        }, background ? null : I18n.tr("Couldn't load the statistics", "toast when the statistics can't be loaded"), result => {
            if (request !== root._statsRequest)
                return;
            root.statsLoading = false;
            root.statistics = root._shapeStatistics(result);
        }, () => {
            if (request === root._statsRequest)
                root.statsLoading = false;
        });
    }

    function _shapeStatistics(s) {
        return {
            "days": s.days ?? 0,
            "plays": s.plays ?? 0,
            "artists": s.artists ?? 0,
            "perDay": s.perDay ?? [],
            "topArtists": (s.topArtists ?? []).map(a => ({
                        "library": a.artist?.library ?? "",
                        "id": a.artist?.id ? a.artist.library + ":" + a.artist.id : "",
                        "name": a.artist?.name ?? "",
                        "count": a.count ?? 0,
                        "lastPlayed": a.lastPlayed ?? 0
                    })),
            "genres": s.genres ?? [],
            "otherGenres": s.otherGenres ?? 0
        };
    }

    function _wantTop() {
        if (_topState !== "")
            return;
        _topState = "wanted";
        _refreshTop();
    }

    function _refreshTop() {
        if (_topState !== "wanted")
            return;
        _topState = "pending";
        DaemonBridge.call("history.top", {
            "kind": "track",
            "limit": PlayerMetrics.mostPlayedLimit
        }, list => {
            // a failed fetch is asked again with the next refresh
            root._topState = list.error ? "wanted" : "done";
            if (list.error) {
                root.log.warn("history.top", list.error);
                DaemonBridge.notice(I18n.tr("Couldn't load the most played tracks", "toast when the most played tracks can't be loaded"));
                return;
            }
            root.topTracks = list.map(h => Object.assign(Catalog.track(h.track), {
                    "playCount": h.count
                }));
        });
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("history", e => root._onHistoryEvent(e));
        if (DaemonBridge.subscribed)
            _refreshStats();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refreshStats();
        }
    }

    // plays come one at a time; shelves refetch once after a burst
    Timer {
        id: statsRefresh
        interval: PlayerMetrics.statsRefreshDelay
        onTriggered: root._refreshStats()
    }
}
