import QtQuick
import qs.Common
import qs.Services
import "../../Common/ServiceOffer.js" as ServiceOffer

// The switches for an online library's Home shelves and page, as the step after adding it shows them.
QtObject {
    id: root

    property string libraryId: ""
    // what the user chose, replaced on every change
    property var choice: blank()

    readonly property var library: CatalogService.library(libraryId)
    readonly property bool account: CatalogService.hasCapability(libraryId, "homeShelves")
    readonly property bool shelvesOffered: account || library?.anonymous === true && CatalogService.hasCapability(libraryId, "explore")
    readonly property var feedShelf: UiConfig.homeShelves().find(s => s.type === "serviceShelf" && s.options.shelf === "feed") ?? null
    readonly property string feedState: !feedShelf ? "absent" : feedShelf.hidden ? "hidden" : "shown"
    readonly property var rows: !shelvesOffered ? [] : ServiceOffer.rows({
        "account": account,
        "feedOffered": OnlineCatalogService.curatedLibraries.some(l => l.id === libraryId),
        "mainly": ServiceOffer.mainly(CatalogService.libraries, library?.kind ?? ""),
        "feed": choice.feed,
        "before": feedState,
        "picks": choice.picks,
        "off": choice.off
    })
    readonly property bool feedOn: rows.some(r => r.key === "feed" && r.on)
    readonly property var entry: ServiceOffer.entry(feedOn, choice.entryOn, choice.entryOnFeed)

    function blank() {
        return {
            "feed": null,
            "picks": null,
            "off": {},
            "entryOn": true,
            "entryOnFeed": null
        };
    }

    function change(patch) {
        choice = Object.assign({}, choice, patch);
    }

    function setShelf(key, on) {
        change(ServiceOffer.touch(rows, choice, key, on));
    }

    // a choice for the page also stops the shelves following how much other music there is
    function setEntry(on) {
        change(Object.assign({
            "feed": feedOn,
            "picks": ServiceOffer.pick(rows, choice.picks, "feed", feedOn)
        }, feedOn ? {
            "entryOnFeed": on
        } : {
            "entryOn": on,
            "entryOnFeed": null
        }));
    }

    function label(row) {
        if (row.type === "recommendation")
            return UiConfig.feedKindName(row.which);
        return UiConfig.shelfSourceLabel(row.which);
    }

    function note(row) {
        if (row.key === "feed")
            return UiConfig.feedNote;
        return row.included ? UiConfig.includedNote : "";
    }
}
