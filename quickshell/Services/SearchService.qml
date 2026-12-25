pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "SearchPopup.js" as SearchPopup

// What the search field's popup offers (recent searches, suggestions, what a pasted link names) and the web links of
// items.
Singleton {
    id: root

    property var recent: []
    property var own: []
    property var online: []
    // the daemon's answer about the pasted link, null while it is out
    property var link: null

    // the text the lists answer
    property string _text: ""
    // a reply for text typed since is dropped
    property int _ticket: 0
    property bool _asking: false

    // the window is asked to show what a link names
    signal linkRequested(var reply)

    function update(text) {
        const query = (text ?? "").trim();
        // a link that couldn't be read is asked again
        if (query === _text && query !== "" && !link?.error)
            return;
        _text = query;
        _ticket++;
        pause.stop();
        if (_asking) {
            _asking = false;
            DaemonBridge.call("search.cancel", null, null);
        }
        online = [];
        link = null;
        if (query === "") {
            own = [];
            loadRecent();
        } else if (SearchPopup.isLink(query)) {
            own = [];
            _ask("links.resolve", {
                "link": query
            }, reply => root.link = reply);
        } else if (query.length >= PlayerMetrics.searchMinLength) {
            _ask("search.suggest", {
                "query": query
            }, reply => root.own = reply.error ? [] : reply);
            pause.restart();
        } else {
            own = [];
        }
    }

    // drops the online suggestions still to be asked for; the same text asks again later
    function stop() {
        if (!pause.running && !_asking)
            return;
        pause.stop();
        if (_asking) {
            _asking = false;
            DaemonBridge.call("search.cancel", null, null);
        }
        _text = "";
    }

    // the search was accepted: its text asks for nothing more
    function settle(text) {
        stop();
        _text = (text ?? "").trim();
    }

    function _ask(method, params, then) {
        const ticket = _ticket;
        DaemonBridge.call(method, params, reply => {
            if (ticket === root._ticket)
                then(reply);
        });
    }

    function loadRecent() {
        DaemonBridge.call("search.recent", null, reply => {
            if (!reply.error)
                root.recent = reply;
        });
    }

    function remember(text) {
        if (SearchPopup.keeps(text))
            DaemonBridge.call("search.remember", {
                "query": text.trim()
            }, null);
    }

    function forget(text) {
        recent = recent.filter(q => q !== text);
        DaemonBridge.call("search.forget", {
            "query": text
        }, null);
    }

    function clearRecent() {
        recent = [];
        DaemonBridge.call("search.clear", null, null);
    }

    function copyLink(kind, libraryId, id) {
        DaemonBridge.request("links.share", {
            "library": libraryId,
            "kind": kind,
            "id": id
        }, I18n.tr("Couldn't copy the link", "toast when an item has no web link"), reply => {
            Quickshell.clipboardText = reply.link;
            DaemonBridge.notice(I18n.tr("Link copied", "toast after copying an item's web link"));
        });
    }

    // what `dmusic open` left for the window
    function takePending() {
        DaemonBridge.call("links.pending", null, reply => {
            if (!reply.error && (reply.kind ?? "") !== "")
                root.linkRequested(reply);
        });
    }

    Timer {
        id: pause
        interval: PlayerMetrics.suggestPause
        onTriggered: {
            root._asking = true;
            root._ask("search.online", {
                "query": root._text
            }, reply => {
                root._asking = false;
                root.online = reply.error ? [] : reply;
            });
        }
    }

    Connections {
        target: DaemonBridge

        function onConnectedChanged() {
            if (DaemonBridge.connected)
                root.takePending();
        }
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("ui", e => {
            if (e.action === "openLink")
                root.takePending();
        });
        if (DaemonBridge.connected)
            takePending();
    }
}
