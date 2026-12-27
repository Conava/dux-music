pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Refresh.js" as Refresh

// The refresh button of Home, of an online library's page and of a suggestion shelf's page. The shelves of the page
// hear started() and keep its button busy, through hold(), until their answers are in.
Singleton {
    id: root

    // what Home's favorite shelves show a sample of, drawn with each window and each refresh of Home: {seed, at in ms}
    property var favorites: _draw()
    readonly property var _runs: Refresh.newRuns()
    // the pages whose button waits
    property var _waiting: []
    // the run hold() belongs to, the page last pressed
    property string _page: ""

    // library: the page's online library, "" is Home; seed varies what the services list
    signal started(string library, int seed)

    function _draw() {
        return {
            "seed": 1 + Math.floor(Math.random() * 2147483646),
            "at": Date.now()
        };
    }

    function _key(library, shelf) {
        return shelf ? "shelf:" + shelf : library;
    }

    function busy(library, shelf) {
        return _waiting.includes(_key(library, shelf));
    }

    // shelf: only this one of the app's own, on its page
    function start(library, shelf) {
        if (busy(library, shelf))
            return;
        _page = _key(library, shelf);
        Refresh.begin(_runs, _page, Date.now());
        const done = hold();
        const draw = _draw();
        SuggestionService.renewed();
        if (shelf) {
            RecommendationService.redraw(hold(), shelf);
        } else if (library === "") {
            favorites = draw;
            if (RecommendationService.active)
                RecommendationService.redraw(hold());
        }
        if (!shelf)
            started(library, draw.seed);
        done(true);
    }

    // done(ok), to be called once for each hold; only while start() runs
    function hold() {
        const release = Refresh.hold(_runs, _page, _runs[_page]);
        return ok => {
            const failed = release(ok);
            root._sync();
            if (failed)
                root._tell();
        };
    }

    function _tell() {
        DaemonBridge.notice(I18n.tr("Couldn't refresh", "toast when new suggestions can't be loaded"));
    }

    function _sync() {
        _waiting = Object.keys(_runs);
        const next = Refresh.deadline(_runs);
        if (next === 0)
            return limit.stop();
        limit.interval = Math.max(1, next - Date.now());
        limit.restart();
    }

    // another account's answers are dropped, and nothing is left to wait for
    Connections {
        target: OnlineCatalogService

        function onForgetting() {
            for (const page in root._runs)
                delete root._runs[page];
            root._sync();
        }
    }

    // a slow or lost answer doesn't keep the button; a late one still lands in its shelf
    Timer {
        id: limit
        onTriggered: {
            if (Refresh.expire(root._runs, Date.now()))
                root._tell();
            root._sync();
        }
    }
}
