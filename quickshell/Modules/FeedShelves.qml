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
    // the style chosen for Home's shelf {layout, size, columns, entries}; null on the library's page
    property var look: null
    // feeds that show elsewhere
    property var skipped: []
    property var answer: []
    readonly property var feeds: Catalog.pageFeeds(answer, skipped)
    property bool waiting: false
    readonly property bool hasContent: waiting || feeds.length > 0
    readonly property int placeholders: 3
    readonly property int account: OnlineCatalogService.accountRevision(library)
    property int askedAccount: -1

    width: parent?.width ?? 0
    spacing: PlayerMetrics.shelfSpacing

    function show(shelves) {
        const count = Catalog.pageFeeds(shelves).length;
        SettingsData.setShelfEmpty(library, "feed", count === 0);
        const fade = waiting && count > 0 && Theme.animationsEnabled;
        waiting = false;
        answer = shelves;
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
        answer = [];
        load();
    }
    onAccountChanged: {
        if (askedAccount < 0 || askedAccount === account)
            return;
        answer = [];
        load();
    }
    Component.onCompleted: {
        if (askedAccount < 0)
            load();
    }

    Connections {
        target: OnlineCatalogService

        function onRecommendationsAnswered(library, shelves) {
            if (library === root.library)
                root.show(shelves);
        }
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
                    "options": Object.assign({
                        "source": root.library,
                        "feed": feedShelf.modelData
                    }, Catalog.sectionLook(root.look, feedShelf.songs ? "list" : "carousel"))
                })
            title: OnlineCatalogService.recommendationTitle(root.library, modelData)
            library: root.library
            page: root.page
            whole: !root.look || root.look.entries === "all"
        }
    }
}
