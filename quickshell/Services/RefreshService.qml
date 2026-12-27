pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Refresh.js" as Refresh

// The refresh button of Home and of an online library's page. The shelves of the page hear started() and keep it
// busy, through hold(), until their answers are in.
Singleton {
    id: root

    // what Home's favorite shelves show a sample of, drawn with each window and each refresh of Home: {seed, at in ms}
    property var favorites: _draw()
    readonly property bool busy: _pending > 0
    property int _pending: 0
    readonly property var _run: Refresh.newRun()

    // library: the page's online library, "" is Home; seed varies what the services list
    signal started(string library, int seed)

    function _draw() {
        return {
            "seed": 1 + Math.floor(Math.random() * 2147483646),
            "at": Date.now()
        };
    }

    // shelf: only this one of the app's own, on its page
    function start(library, shelf) {
        if (busy)
            return;
        _drop();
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

    // done(ok), to be called once for each hold
    function hold() {
        const release = Refresh.hold(_run);
        _pending = _run.pending;
        return ok => {
            const failed = release(ok);
            root._pending = root._run.pending;
            if (failed)
                DaemonBridge.notice(I18n.tr("Couldn't refresh", "toast when new suggestions can't be loaded"));
        };
    }

    function _drop() {
        Refresh.drop(_run);
        _pending = 0;
    }

    // another account's answers are dropped, and nothing is left to wait for
    Connections {
        target: OnlineCatalogService

        function onForgetting() {
            root._drop();
        }
    }

    // a lost answer doesn't keep the button for good
    Timer {
        interval: OnlineCatalogService.homeShelfTimeout + 1000
        running: root.busy
        onTriggered: root._drop()
    }
}
