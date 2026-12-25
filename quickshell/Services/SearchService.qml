pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "SearchPopup.js" as SearchPopup

// What a link pasted into the search field names, and the web links of items.
Singleton {
    id: root

    // the daemon's answer about the pasted link, null while it is out
    property var link: null

    // the text the answer is for
    property string _text: ""
    // a reply for text typed since is dropped
    property int _ticket: 0

    // the window is asked to show what a link names
    signal linkRequested(var reply)

    function update(text) {
        const query = (text ?? "").trim();
        if (query === _text && query !== "")
            return;
        _text = query;
        _ticket++;
        link = null;
        if (SearchPopup.isLink(query))
            _ask("links.resolve", {
                "link": query
            }, reply => root.link = reply);
    }

    function _ask(method, params, then) {
        const ticket = _ticket;
        DaemonBridge.call(method, params, reply => {
            if (ticket === root._ticket)
                then(reply);
        });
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
