import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.FileBrowser

// The folder picker of Save to folder. The window holds one, so a pick saves what was clicked even when the row or
// page of the menu is gone by then; asking again while it is open closes it first, as an open one sits behind the
// window once that is clicked.
Item {
    id: root

    // what the last entry was clicked on: {ref, tracks}
    property var target: null

    function ask(what) {
        target = what;
        if (!picker.visible) {
            picker.open();
            return;
        }
        picker.close();
        Qt.callLater(() => picker.open());
    }

    FileBrowserModal {
        id: picker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "save"
        folderMode: true
        onFileSelected: path => {
            if (root.target)
                SaveService.saveTarget(root.target, path);
            root.target = null;
        }
    }
}
