pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services

// The pane the pages show in: builds the route's page, keeps the recent ones and plays the enter.
Rectangle {
    id: contentPane

    required property bool appShown
    radius: PlayerMetrics.paneRadius
    color: SettingsMetrics.paneColor
    clip: true
    objectName: "pagePane"

    // Home, library pages and the browse pages (albums, artists, tracks, playlists, favorites, custom pages, …)
    // stay built while hidden, the last keptMax of them, so going back to one only shows it; other pages are
    // rebuilt on each visit. A page built ahead is asynchronous, so the window keeps drawing while it builds.
    readonly property int keptMax: 8
    // route -> its kept Loader, and the kept routes from the least recently shown on
    property var kept: ({})
    property var keptOrder: []
    // the other pages' Loader source and the id it was built for, "" for a page without one
    property string transientSource: ""
    property string transientId: ""
    // the transient pages that take the route's id
    readonly property var idPages: ["AlbumPage.qml", "ArtistPage.qml", "PlaylistPage.qml", "ArtistSongsPage.qml", "ArtistReleasesPage.qml", "ServiceShelfPage.qml", "ExplorePage.qml"]
    // the loader for the route, the one showing and the one entering
    property Loader wanted: null
    property Loader shown: null
    property Loader entering: null
    property string enteredRoute: ""
    // how many page enter animations ran, for the headless checks
    property int enterCount: 0
    // Back and Forward settle in from slightly larger, a new visit from slightly smaller
    property real enterScale: PlayerMetrics.pageEnterScale
    // the page follows the pane's width while the rail or the side panel moves; finalWidth is where it lands
    required property real finalWidth
    readonly property real pageWidth: Math.max(0, width)
    required property real pageHeight
    readonly property string route: Router.route
    readonly property bool switching: Router.switching
    required property bool appBuilt
    onAppBuiltChanged: follow()
    onRouteChanged: {
        if (!Router.switching)
            follow();
    }
    onSwitchingChanged: {
        if (!Router.switching)
            follow();
    }
    Component.onCompleted: follow()

    function sourceOf(page: string, itemId: string): string {
        // Recently added mixes albums and songs, as a service's shelf page does
        if (page === "albums" && itemId === "recent")
            return "ServiceShelfPage.qml";
        switch (page) {
        case "home":
            return "HomePage.qml";
        case "library":
            return "LibraryHomePage.qml";
        case "album":
            return "AlbumPage.qml";
        case "artist":
            return "ArtistPage.qml";
        case "playlist":
            return "PlaylistPage.qml";
        case "search":
            return "SearchPage.qml";
        case "history":
            return "HistoryPage.qml";
        case "import":
            return "ImportPage.qml";
        case "stats":
            return "StatisticsPage.qml";
        case "explore":
            return "ExplorePage.qml";
        case "catalogSearch":
            return "CatalogSearchPage.qml";
        case "artistSongs":
            return "ArtistSongsPage.qml";
        case "artistReleases":
            return "ArtistReleasesPage.qml";
        case "serviceShelf":
            return "ServiceShelfPage.qml";
        }
        return "BrowsePage.qml";
    }

    // the loader for the route, built or found
    function follow() {
        wanted = null;
        // no page is built while the setup stands in for the app, until its last step
        if (!contentPane.appBuilt)
            return;
        const page = Router.page;
        const source = sourceOf(page, Router.itemId);
        if (keeps(source)) {
            const route = Router.route;
            // a page still building ahead is replaced by one built whole in this frame, so the click
            // never shows the old page; the page itself opens on the click, with one enter
            if (kept[route]?.status === Loader.Loading) {
                kept[route].destroy();
                delete kept[route];
            }
            const loader = (kept[route] as Loader) ?? build(route, page, Router.itemId, source, false);
            keptOrder = keptOrder.filter(r => r !== route).concat([route]);
            wanted = loader;
            evict();
        } else {
            showTransient(source);
            wanted = pageLoader;
        }
        settle();
    }

    // A page with an id gets it at creation: bound to Router.itemId, the page being replaced would load
    // the next route's id as its own kind while the route changes, before this runs.
    function showTransient(source: string): void {
        const id = idPages.indexOf(source) >= 0 ? Router.itemId : "";
        if (source === transientSource && id === transientId && pageLoader.item)
            return;
        transientSource = source;
        transientId = id;
        // setSource keeps the item when the source is the same
        pageLoader.source = "";
        pageLoader.setSource(source, id === "" ? {} : {
            "itemId": id
        });
    }

    function keeps(source: string): bool {
        return source === "HomePage.qml" || source === "LibraryHomePage.qml" || source === "BrowsePage.qml";
    }

    function build(route: string, page: string, itemId: string, source: string, async: bool): Loader {
        const loader = keptPage.createObject(contentPane, {
            "route": route,
            "asynchronous": async,
            "width": pageWidth,
            "height": pageHeight
        }) as Loader;
        loader.setSource(source, source === "HomePage.qml" ? {} : {
            "page": page,
            "itemId": itemId
        });
        kept[route] = loader;
        return loader;
    }

    // the navigation entries' pages are built ahead, one at a time once the window shows a page, so a first
    // visit only shows its page too
    readonly property var navEntries: Router.navEntries
    onNavEntriesChanged: prebuildTimer.restart()
    function prebuild() {
        if (!contentPane.appShown || !shown || !CatalogService.librariesLoaded || Object.keys(kept).some(r => kept[r].status === Loader.Loading))
            return;
        for (const entry of navEntries) {
            const to = UiConfig.entryRoute(entry);
            const route = to.page + "/" + to.itemId;
            const source = sourceOf(to.page, to.itemId);
            if (!keeps(source) || kept[route])
                continue;
            if (keptOrder.length >= keptMax)
                return;
            build(route, to.page, to.itemId, source, true);
            // the first to go when a visited page needs the room
            keptOrder = [route].concat(keptOrder);
            return;
        }
    }

    Timer {
        id: prebuildTimer
        interval: PlayerMetrics.prebuildDelay
        running: contentPane.appShown && contentPane.shown !== null && CatalogService.librariesLoaded
        onTriggered: contentPane.prebuild()
    }

    // drops the least recently shown kept pages beyond keptMax, never one in use
    function evict() {
        const busy = [wanted, shown];
        let order = keptOrder;
        while (order.length > keptMax) {
            const route = order.find(r => busy.indexOf(kept[r]) < 0);
            if (route === undefined)
                break;
            kept[route].destroy();
            delete kept[route];
            order = order.filter(r => r !== route);
        }
        keptOrder = order;
    }

    // shows the wanted page once it is built and starts its enter; a kept page left fades out under it
    function settle() {
        const loader = wanted;
        if (!loader || loader.status !== Loader.Ready || enteredRoute === Router.route)
            return;
        const first = enteredRoute === "";
        enteredRoute = Router.route;
        const previous = shown;
        shown = loader;
        const animate = !first && Theme.animationsEnabled;
        if (previous && previous !== loader) {
            if (previous === pageLoader) {
                transientSource = "";
                transientId = "";
                pageLoader.source = "";
            } else if (animate) {
                if (entering === previous) {
                    pageEnter.stop();
                    previous.scale = 1;
                }
                // the old page goes in the frame the new one starts, so their texts never share a frame
                previous.opacity = 1;
            }
        }
        if (!animate)
            return;
        if (entering && entering !== loader) {
            entering.opacity = 1;
            entering.scale = 1;
        }
        entering = loader;
        enterScale = Router.historyStep ? PlayerMetrics.pageBackScale : PlayerMetrics.pageEnterScale;
        enterCount++;
        pageEnter.restart();
    }

    Component {
        id: keptPage

        Loader {
            id: keptLoader
            required property string route
            // PageScroll finds a kept page and its route by it
            objectName: "kept:" + route
            visible: contentPane.shown === keptLoader
            enabled: contentPane.shown === keptLoader
            anchors.left: parent?.left
            anchors.top: parent?.top
            onStatusChanged: {
                contentPane.settle();
                if (status === Loader.Ready)
                    Qt.callLater(contentPane.prebuild);
            }

            // a hidden page still lays out on every resize, which stalls a docking panel on any page
            Binding on width {
                when: keptLoader.visible
                value: contentPane.pageWidth
                restoreMode: Binding.RestoreNone
            }
            Binding on height {
                when: keptLoader.visible
                value: contentPane.pageHeight
                restoreMode: Binding.RestoreNone
            }
        }
    }

    Loader {
        id: pageLoader
        anchors.left: parent.left
        anchors.top: parent.top
        width: contentPane.pageWidth
        height: contentPane.pageHeight
        onStatusChanged: contentPane.settle()
    }

    SequentialAnimation {
        id: pageEnter
        PropertyAction {
            target: contentPane.entering
            property: "opacity"
            value: 0
        }
        PropertyAction {
            target: contentPane.entering
            property: "scale"
            value: contentPane.enterScale
        }
        ParallelAnimation {
            NumberAnimation {
                target: contentPane.entering
                property: "opacity"
                from: 0
                to: 1
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
            NumberAnimation {
                target: contentPane.entering
                property: "scale"
                from: contentPane.enterScale
                to: 1
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
        }
    }
}
