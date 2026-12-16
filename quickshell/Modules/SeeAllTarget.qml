import QtQuick
import qs.Common

// Where a "see all" link goes: [page, id] or [page, id, Library tab to show first].
QtObject {
    function open(target) {
        if (target[2] !== undefined)
            SettingsData.libraryTab = target[2];
        Router.go(target[0], target[1]);
    }
}
