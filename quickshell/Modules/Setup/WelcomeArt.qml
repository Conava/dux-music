import QtQuick
import qs.Common
import qs.Services

// The covers the welcome page shows, chosen and decoded while the setup is still running so they are in place when
// the page opens: synced albums with art first, then the first recommendations of an online library whose albums
// aren't synced. The hidden images fill the pixmap cache at the size the page's covers decode at.
Item {
    id: root

    readonly property int count: PlayerMetrics.welcomeCoverCount
    readonly property var arts: {
        const synced = CatalogService.albums.filter(a => !!a.coverId).slice(0, count);
        return synced.length >= count ? synced : synced.concat(onlineArts).slice(0, count);
    }
    property var onlineArts: []
    // the online library to ask, when the synced albums don't make enough covers
    readonly property string onlineLibrary: CatalogService.albums.filter(a => !!a.coverId).length >= count ? "" : OnlineCatalogService.recommendationLibraries.find(l => l.enabled && CatalogService.hasCapability(l.id, "cover"))?.id ?? ""
    // the page's covers decode at the same size, so these hit the cache
    readonly property real dpr: Window.window?.devicePixelRatio ?? Screen.devicePixelRatio
    readonly property int decodeSize: Math.pow(2, Math.ceil(Math.log2(PlayerMetrics.welcomeCoverSize * dpr)))

    visible: false

    // One bounded request: the library's first recommendations with a cover.
    function loadOnlineArts(): void {
        if (onlineLibrary === "")
            return;
        const wanted = onlineLibrary;
        OnlineCatalogService.recommendations(wanted, shelves => {
            if (!root || wanted !== root.onlineLibrary || shelves.error !== undefined)
                return;
            const seen = {};
            const found = [];
            for (const shelf of shelves)
                for (const entry of shelf.items) {
                    const item = entry[entry.type];
                    if (entry.type === "artist" || !item?.coverId || seen[item.coverId])
                        continue;
                    seen[item.coverId] = true;
                    found.push(item);
                }
            root.onlineArts = found.slice(0, root.count);
        });
    }

    onOnlineLibraryChanged: loadOnlineArts()
    Component.onCompleted: loadOnlineArts()

    Repeater {
        model: root.arts

        Image {
            required property var modelData
            source: PlayerService.coverUrl(modelData)
            sourceSize.width: root.decodeSize
            sourceSize.height: root.decodeSize
            asynchronous: true
            mipmap: true
        }
    }
}
