import QtQuick
import qs.Common
import qs.Services
import "../Common/ServiceOffer.js" as ServiceOffer
import "../Services/Catalog.js" as Catalog

// Emits a new home shelf instance; the id is left to the layout model.
PinTargetSheet {
    id: root

    required property var shelves

    signal add(var shelf)

    function has(type, id) {
        return shelves.some(s => s.type === type && (s.options.source ?? "") === (id ?? ""));
    }

    // the shelf being replaced, which counts as gone; -1 when adding
    property int replaced: -1
    // "YouTube Music home" holds the single shelves of its library, so they aren't added beside it
    readonly property var feedShelf: Catalog.shownFeedShelf(shelves.filter((s, i) => i !== replaced))
    readonly property string feedHolder: feedShelf ? OnlineCatalogService.feedLibrary(feedShelf.options.source ?? "") : ""

    function includedReason(label) {
        return I18n.tr("%1 (included in %2)", "picker item that another home shelf already holds, %1 is the item, %2 that shelf").arg(label).arg(UiConfig.shelfSourceLabel("feed"));
    }

    function hasFeed(library, feed) {
        return shelves.some(s => s.type === "recommendation" && s.options.source === library && s.options.feed === feed);
    }

    // signed out, the start page sends only some kinds, and New releases and Trending come from the Explore page
    function signedOut(id) {
        return CatalogService.library(id)?.anonymous === true;
    }

    // the feed shelves Add shelf lists of a library, [{id, title}]
    function feedsOf(id) {
        const held = Catalog.heldFeeds(shelves, id).map(feed => ({
                    "id": feed,
                    "title": OnlineCatalogService.recommendationTitle(id, feed)
                }));
        return SettingsData.offeredFeeds(id, signedOut(id), held);
    }

    function feedItem(library, f, held) {
        const label = UiConfig.feedKindName(f.id) || f.title;
        const shelf = {
            "type": "recommendation",
            "options": {
                "feed": f.id
            }
        };
        return {
            "label": label,
            "icon": UiConfig.shelfIcon(shelf),
            "value": ["recommendation", library + ":" + f.id],
            "badge": UiConfig.shelfService(shelf),
            "done": root.hasFeed(library, f.id),
            "reason": held ? root.includedReason(label) : ""
        };
    }

    function exploreItem(library, which, held) {
        const item = serviceItem(which, held, library);
        item.value = ["serviceShelf", which, library];
        return item;
    }

    // library "": any that is there, or the account's
    function hasService(which, library) {
        return shelves.some(s => ServiceOffer.holdsService(s, which, library || (CatalogService.library(s.options?.source ?? "") ? s.options.source : ""), library !== "" && signedOut(library)));
    }

    function hasSuggested(which) {
        return shelves.some(s => s.type === "suggested" && s.options.shelf === which);
    }

    function serviceItem(which, included, library) {
        const label = UiConfig.shelfSourceLabel(which);
        const shelf = {
            "type": "serviceShelf",
            "options": {
                "shelf": which
            }
        };
        return {
            "label": label,
            "icon": UiConfig.shelfIcon(shelf),
            "value": ["serviceShelf", which],
            "badge": UiConfig.shelfService(shelf),
            "done": root.hasService(which, library),
            "reason": included ? root.includedReason(label) : ""
        };
    }

    function suggestedItem(which, included) {
        const label = UiConfig.shelfSourceLabel(which);
        const shelf = {
            "type": "suggested",
            "options": {
                "shelf": which
            }
        };
        return {
            "label": label,
            "icon": UiConfig.shelfIcon(shelf),
            "value": ["suggested", which],
            "badge": UiConfig.shelfService(shelf),
            "done": root.hasSuggested(which),
            "reason": included ? root.includedReason(label) : ""
        };
    }

    // the online service's library that lists the suggestions only it can make, "" without one
    readonly property string serviceSection: onlineLibraries.find(id => CatalogService.library(id)?.kind === OnlineCatalogService.sessionKinds[0]?.kind) ?? ""

    function fromService(which) {
        return serviceSection !== "" && UiConfig.shelfService({
            "type": "suggested",
            "options": {
                "shelf": which
            }
        }) !== "";
    }

    // an online library's section: its service shelves, then one row per kind of feed shelf
    function librarySection(id) {
        const held = id === feedHolder;
        const anonymous = signedOut(id);
        const service = OnlineCatalogService.homeShelfLibraries.some(l => l.id === id) ? UiConfig.serviceShelfIds.filter(which => which !== "feed").map(which => serviceItem(which, held, id)) : anonymous ? [exploreItem(id, "trending", held)] : [];
        const suggested = id === serviceSection ? UiConfig.suggestedShelfIds.filter(which => fromService(which)).map(which => suggestedItem(which, feedHolder !== "")) : [];
        const feeds = OnlineCatalogService.recommendationLibraries.some(l => l.id === id) ? feedsOf(id) : [];
        return {
            "title": CatalogService.libraryName(id),
            "items": service.concat(suggested, feeds.map(f => anonymous && f.id === "FEmusic_new_releases_albums" ? exploreItem(id, "new-releases", held) : feedItem(id, f, held)))
        };
    }

    // the sources of the music itself, "YouTube Music home" under Continue listening while a library offers it
    readonly property var sourceItems: {
        const items = UiConfig.shelfSourceTypes.map(type => ({
                    "label": UiConfig.shelfSourceLabel(type),
                    "icon": UiConfig.shelfIcon({
                        "type": type
                    }),
                    "value": [type, ""],
                    "done": root.has(type, "")
                }));
        if (OnlineCatalogService.feedLibrary("") !== "")
            items.splice(UiConfig.shelfSourceTypes.indexOf("continue") + 1, 0, serviceItem("feed", false, ""));
        return items;
    }

    // libraries with service shelves or recommendations, each once
    readonly property var onlineLibraries: OnlineCatalogService.homeShelfLibraries.concat(OnlineCatalogService.recommendationLibraries).map(l => l.id).filter((id, i, all) => all.indexOf(id) === i)

    function newOptions(type, which) {
        switch (type) {
        case "search":
        case "genreChips":
        case "statistics":
            return {};
        case "speedDial":
            return {
                "size": "m"
            };
        case "recentTracks":
            return {
                "layout": "list",
                "size": "s",
                "columns": "auto"
            };
        }
        const look = UiConfig.defaultShelfLook(type, which);
        if (look)
            return look;
        return {
            "layout": ["mostPlayed", "playlist", "favoriteTracks"].indexOf(type) >= 0 ? "list" : "carousel",
            "size": "m"
        };
    }

    title: I18n.tr("Add shelf", "home edit action")
    doneFormat: I18n.tr("%1 (already on home)", "picker item that is already a home shelf")
    enabledLibrariesOnly: true
    isDone: (kind, id) => root.has(kind, id)
    leading: [
        {
            "title": I18n.tr("Suggested", "add shelf section"),
            "items": root.sourceItems
        },
        {
            "title": I18n.tr("Recommendations", "home shelf kind: the app's own suggestions"),
            "items": UiConfig.suggestedShelfIds.filter(which => !root.fromService(which)).map(which => root.suggestedItem(which, false))
        }
    ].concat(root.onlineLibraries.map(id => root.librarySection(id)))
    // an answer brings the kinds this version doesn't know yet
    onOpenedChanged: {
        if (!opened)
            return;
        for (const library of OnlineCatalogService.recommendationLibraries)
            OnlineCatalogService.recommendations(library.id);
    }
    onPicked: value => {
        const options = root.newOptions(value[0], value[1]);
        if (value[0] === "serviceShelf") {
            // "" follows whichever library offers the shelves, so the shelf survives the library being added again;
            // a signed-out library's are named
            options.source = value[2] ?? "";
            options.shelf = value[1];
        } else if (value[0] === "suggested") {
            options.shelf = value[1];
        } else if (value[0] === "recommendation") {
            const split = value[1].indexOf(":");
            options.source = value[1].slice(0, split);
            options.feed = value[1].slice(split + 1);
        } else if (value[1]) {
            options.source = value[1];
        }
        root.add({
            "type": value[0],
            "hidden": false,
            "options": options
        });
    }
}
