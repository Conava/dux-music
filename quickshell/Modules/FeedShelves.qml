pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "../Services/Catalog.js" as Catalog

// The shelves of an online library's own start page, which change with the listening.
Column {
    id: root

    required property string library
    // the page whose refresh button these shelves follow: a library, "" for Home
    property string page: library
    property var feeds: []
    property bool waiting: false
    readonly property bool hasContent: waiting || feeds.length > 0
    readonly property int placeholders: 3
    readonly property int account: OnlineCatalogService.accountRevision(library)
    property int askedAccount: -1

    width: parent?.width ?? 0
    spacing: PlayerMetrics.shelfSpacing

    function show(shelves) {
        const next = Catalog.pageFeeds(shelves);
        SettingsData.setShelfEmpty(library, "feed", next.length === 0);
        const fade = waiting && next.length > 0 && Theme.animationsEnabled;
        waiting = false;
        feeds = next;
        if (fade)
            revealIn.restart();
    }

    function load() {
        askedAccount = account;
        const wanted = library;
        const known = OnlineCatalogService.knownRecommendations(wanted);
        if (known)
            show(known);
        else
            waiting = !SettingsData.shelfKnownEmpty(wanted, "feed");
        OnlineCatalogService.recommendations(wanted, shelves => {
            if (root?.library !== wanted)
                return;
            if (shelves.error === undefined)
                root.show(shelves);
            else
                root.waiting = false;
        });
    }

    function refresh(seed) {
        const wanted = library;
        const done = RefreshService.hold();
        OnlineCatalogService.recommendations(wanted, shelves => {
            done(shelves.error === undefined);
            if (shelves.error === undefined && root?.library === wanted)
                root.show(shelves);
        }, seed);
    }

    onLibraryChanged: {
        feeds = [];
        load();
    }
    onAccountChanged: {
        if (askedAccount < 0 || askedAccount === account)
            return;
        feeds = [];
        load();
    }
    Component.onCompleted: {
        if (askedAccount < 0)
            load();
    }

    Connections {
        target: RefreshService

        function onStarted(library, seed) {
            if (library === root.page)
                root.refresh(seed);
        }
    }

    NumberAnimation {
        id: revealIn
        target: root
        property: "opacity"
        from: 0
        to: 1
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }

    Repeater {
        model: root.waiting ? root.placeholders : 0

        SkeletonShelf {
            tileSize: PlayerMetrics.shelfArtSize
        }
    }

    Repeater {
        model: ScriptModel {
            values: root.feeds.map(f => f.id)
        }

        Shelf {
            id: feedShelf
            required property string modelData
            readonly property bool songs: root.feeds.find(f => f.id === modelData)?.songs ?? false
            shelf: ({
                    "type": "recommendation",
                    "options": {
                        "source": root.library,
                        "feed": feedShelf.modelData,
                        "layout": feedShelf.songs ? "list" : "carousel",
                        "columns": "auto",
                        "size": "m"
                    }
                })
            title: OnlineCatalogService.recommendationTitle(root.library, modelData)
            library: root.library
            page: root.page
            whole: true
        }
    }
}
