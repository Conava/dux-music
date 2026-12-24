pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog
import "StatRanges.js" as Ranges

// This device's play history: the History page, recently played and most played shelves, and the statistics of the
// ranges that views watch (StatsWatch).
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
    // the held statistics by range in days, {days: answer}; a range nobody watches keeps its last answer
    property var statsAnswers: ({})

    // a request for a range failed, loud or quiet
    signal statsFailed(int days)

    // more: the next page after what is loaded
    function loadHistory(more) {
        if (_historyBusy || (more && historyEnd))
            return;
        _historyBusy = true;
        const clears = _historyClears;
        const params = {
            "limit": PlayerMetrics.historyPage
        };
        // the daemon pages with played_at < before: ask one second later and drop what is already here, so
        // plays sharing the edge second aren't skipped
        const last = more && history.length > 0 ? history[history.length - 1].playedAt : 0;
        if (last > 0)
            params.before = last + 1;
        DaemonBridge.call("history.list", params, result => {
            // asked before the history was cleared
            if (clears !== root._historyClears)
                return;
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
    property int _historyClears: 0
    property int _statsToken: 0
    property var _ranges: Ranges.create()
    property bool _historyLoaded: false
    // "" (not used yet) | "wanted" | "pending" | "done"
    property string _topState: ""

    // A play doesn't bump counts in the loaded catalog (that would re-sort every list showing it);
    // the shelves refetch, the catalog shows new counts on its next load
    function _onHistoryEvent(e) {
        if (e.type === "cleared") {
            // a load on its way is dropped, so the empty list counts as loaded if one was asked for
            _historyClears++;
            _historyLoaded = _historyLoaded || _historyBusy;
            _historyBusy = false;
            history = [];
            historyEnd = true;
            // local play counts are this device's history
            CatalogService.refreshLibraries(true);
            Ranges.clear(_ranges, _emptyStatistics);
            statsAnswers = Object.assign({}, _ranges.answers);
        } else if (e.type === "imported" || e.type === "counts" && !e.library) {
            // listens of any age came in: the loaded list is read anew, one on its way is dropped
            if (_historyLoaded || _historyBusy) {
                _historyClears++;
                _historyBusy = false;
                loadHistory(false);
            }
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
        Ranges.invalidate(_ranges);
        _fetchStatistics();
    }

    // A view watches a range while it shows it. Only watched ranges are asked for, once each, and again after a play
    // or when the history is cleared. quiet: a failure says nothing.
    function watchStats(days, quiet) {
        Ranges.watch(_ranges, days);
        if (!quiet)
            _loud[days] = (_loud[days] ?? 0) + 1;
        _syncDayTimer();
        _fetchStatistics();
    }

    function unwatchStats(days, quiet) {
        Ranges.unwatch(_ranges, days);
        if (!quiet && _loud[days] > 0)
            _loud[days]--;
        _syncDayTimer();
    }

    // the watchers of a range that want a failure said, {days: count}; asked at the failure, so a quiet request
    // already on its way still says it when a page that wants to know has started to watch since
    property var _loud: ({})
    property string _day: ""

    function _today() {
        return new Date().toDateString();
    }

    function _untilMidnight() {
        const now = new Date();
        return Math.max(1000, new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1) - now + 1000);
    }

    // one timer to the next midnight, only while a range is watched
    function _syncDayTimer() {
        const watching = Ranges.wanted(_ranges).length > 0;
        if (watching === dayTimer.running)
            return;
        if (!watching) {
            dayTimer.stop();
            return;
        }
        _day = _today();
        dayTimer.interval = _untilMidnight();
        dayTimer.start();
    }

    // after a sleep the timer may fire early or late, so the date decides
    function _onDayTimer() {
        if (_today() !== _day) {
            _day = _today();
            Ranges.invalidate(_ranges);
            _fetchStatistics();
        }
        dayTimer.interval = _untilMidnight();
        dayTimer.restart();
    }

    function _fetchStatistics() {
        for (const days of Ranges.due(_ranges)) {
            const token = ++_statsToken;
            Ranges.ask(_ranges, days, token);
            DaemonBridge.request("history.stats", {
                "days": days
            }, null, result => {
                if (Ranges.accept(root._ranges, days, token, root._shapeStatistics(result)))
                    root.statsAnswers = Object.assign({}, root._ranges.answers);
            }, () => {
                Ranges.fail(root._ranges, days, token);
                if (root._loud[days] > 0)
                    DaemonBridge.notice(I18n.tr("Couldn't load the statistics", "toast when the statistics can't be loaded"));
                // last: a listener may stop watching the range, which would silence the toast
                root.statsFailed(days);
            });
        }
    }

    function _emptyStatistics(days) {
        return _shapeStatistics({
            "days": days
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

    Timer {
        id: dayTimer
        onTriggered: root._onDayTimer()
    }
}
