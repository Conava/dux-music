import QtQuick
import qs.Common
import qs.Services
import "../Services/Catalog.js" as Catalog

// Emits a new home shelf instance; the id is left to the layout model.
PinTargetSheet {
    id: root

    required property var shelves

    signal add(var shelf)

    function has(type, id) {
        return shelves.some(s => s.type === type && (s.options.source ?? "") === (id ?? ""));
    }

    // the feeds of each library with recommendations, by library id: [{id, title}]
    property var feeds: ({})

    function hasFeed(library, feed) {
        return shelves.some(s => s.type === "recommendation" && s.options.source === library && s.options.feed === feed);
    }

    // Each library's feeds are read once per opening: a later answer would reshuffle the list under the pointer.
    function loadFeeds() {
        feeds = ({});
        for (const library of OnlineCatalogService.recommendationLibraries) {
            const id = library.id;
            OnlineCatalogService.recommendations(id, list => {
                if (!root || list.error !== undefined || root.feeds[id] !== undefined)
                    return;
                const next = Object.assign({}, root.feeds);
                next[id] = list.filter(Catalog.suggestedFeed).map(s => ({
                            "id": s.id,
                            "title": s.title
                        }));
                root.feeds = next;
            });
        }
    }

    function hasService(which) {
        return shelves.some(s => s.type === "serviceShelf" && s.options.shelf === which);
    }

    function hasSuggested(which) {
        return shelves.some(s => s.type === "suggested" && s.options.shelf === which);
    }

    // an online library's section: its service shelves, then one row per feed shelf valued "library:feed"
    function librarySection(id) {
        const service = OnlineCatalogService.homeShelfLibraries.some(l => l.id === id) ? UiConfig.serviceShelfIds.map(which => ({
                    "label": UiConfig.shelfSourceLabel(which),
                    "icon": UiConfig.shelfIcon({
                        "type": "serviceShelf",
                        "options": {
                            "shelf": which
                        }
                    }),
                    "value": ["serviceShelf", which],
                    "badge": UiConfig.shelfService({
                        "type": "serviceShelf",
                        "options": {}
                    }),
                    "done": root.hasService(which)
                })) : [];
        return {
            "title": CatalogService.libraryName(id),
            "items": service.concat((feeds[id] ?? []).filter(f => f.title !== "").map(f => ({
                        "label": f.title,
                        "icon": UiConfig.shelfIcon({
                            "type": "recommendation"
                        }),
                        "value": ["recommendation", id + ":" + f.id],
                        "badge": UiConfig.shelfService({
                            "type": "recommendation"
                        }),
                        "done": root.hasFeed(id, f.id)
                    })))
        };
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
            "items": UiConfig.shelfSourceTypes.map(type => ({
                        "label": UiConfig.shelfSourceLabel(type),
                        "icon": UiConfig.shelfIcon({
                            "type": type
                        }),
                        "value": [type, ""],
                        "done": root.has(type, "")
                    }))
        },
        {
            "title": I18n.tr("Recommendations", "home shelf kind: the app's own suggestions"),
            "items": UiConfig.suggestedShelfIds.map(which => ({
                        "label": UiConfig.shelfSourceLabel(which),
                        "icon": UiConfig.shelfIcon({
                            "type": "suggested",
                            "options": {
                                "shelf": which
                            }
                        }),
                        "value": ["suggested", which],
                        "badge": UiConfig.shelfService({
                            "type": "suggested",
                            "options": {
                                "shelf": which
                            }
                        }),
                        "done": root.hasSuggested(which)
                    }))
        }
    ].concat(root.onlineLibraries.map(id => root.librarySection(id)))
    onOpenedChanged: {
        if (opened)
            loadFeeds();
    }
    onPicked: value => {
        const options = root.newOptions(value[0], value[1]);
        if (value[0] === "serviceShelf") {
            // "" follows whichever library offers the shelves, so the shelf survives the library being added again
            options.source = "";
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
