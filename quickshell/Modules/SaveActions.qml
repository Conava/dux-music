pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import "../Services/Transfer.js" as Transfer

// The Download to folder entries of an album, playlist, artist or track menu and what they do. A menu holds one,
// asks entries() for its rows and passes the picked id to run(). The folder picker is the window's.
Item {
    id: root

    // the item to save, {library, kind, id}; null for tracks that belong to no item (a selection, a playlist of
    // this device)
    property var ref: null
    // for a null ref: () => [{library, id}] of the tracks to save
    property var trackRefs: () => []
    // why nothing can be saved, "" when something can
    property string blocker: ""
    // the menu is open or opening: the item's state is followed meanwhile (the menu watches its tracks itself)
    property bool watching: false

    readonly property var saved: ref ? TransferService.saveItem(ref) : undefined
    readonly property var location: SaveService.location
    readonly property string limitedText: I18n.tr("Only some songs listed", "menu line: the service lists part of an artist's songs")

    TransferWatch {
        items: root.ref && root.watching ? [root.ref] : []
        active: root.watching
    }

    // menu rows: [{id, text, icon, enabled, description}]
    function entries() {
        const item = ref ? saved : null;
        const rows = Transfer.saveRows({
            "item": item,
            "mode": location.mode,
            "folder": location.folder,
            "blocker": blocker
        });
        return rows.map(r => row(r, item));
    }

    function row(r, item) {
        const entry = {
            "id": r.id,
            "enabled": r.enabled,
            "description": r.enabled ? "" : blocker
        };
        switch (r.id) {
        case "saveProgress":
            entry.icon = "folder_open";
            entry.text = Transfer.phase(item) === "waiting" ? I18n.tr("Downloading paused", "state of downloading tracks to a folder") : (item.total > 0 ? I18n.tr("Downloading %1 of %2", "menu line while an item is downloaded to a folder, %1 tracks done of %2").arg(item.done).arg(item.total) : I18n.tr("Downloading", "menu line while the tracks of an item are being listed for downloading"));
            entry.description = Transfer.phase(item) === "waiting" ? Phrases.waiting(item.code ?? "") : Transfer.baseName(item.folder ?? "");
            if (Transfer.limited(item))
                entry.description = Phrases.join(entry.description, limitedText);
            break;
        case "saveStop":
            entry.icon = "stop";
            entry.text = I18n.tr("Stop downloading", "menu action that stops downloading an item to a folder");
            break;
        case "saveHere":
            entry.icon = "folder_open";
            entry.text = I18n.tr("Download to %1", "menu action that downloads into the fixed folder, %1 is its name").arg(Transfer.baseName(location.folder));
            break;
        case "saveAsk":
            entry.icon = "folder_open";
            entry.text = r.another ? I18n.tr("Download to another folder…", "menu action that asks for a folder to download to, after one was used") : I18n.tr("Download to folder…", "menu action that asks for a folder to download to");
            break;
        case "openFolder":
            entry.icon = "folder";
            entry.text = I18n.tr("Open folder", "button that shows a folder in the file manager");
            if (!r.enabled)
                entry.description = Phrases.reason(item.code, "");
            else if (Transfer.limited(item))
                entry.description = limitedText;
            break;
        }
        return entry;
    }

    // what an entry acts on, taken when it is clicked: the row or page may be gone by the time a pick comes
    function target() {
        return {
            "ref": ref,
            "tracks": ref ? [] : trackRefs()
        };
    }

    function run(id) {
        switch (id) {
        case "saveHere":
            {
                const t = target();
                SaveService.saveTarget(t, "", r => {
                    if (r.code === "saveNeedsFolder")
                        Router.pickSaveFolder(t);
                });
                return;
            }
        case "saveAsk":
            Router.pickSaveFolder(target());
            return;
        case "saveStop":
            SaveService.stopItem(ref);
            return;
        case "openFolder":
            SaveService.openFolder(ref);
            return;
        }
    }
}
