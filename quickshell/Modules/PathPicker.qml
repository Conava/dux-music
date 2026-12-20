pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Services
import qs.DCommon.FileBrowser

// A file or folder picker: DCommon's in-app browser, or the desktop portal's dialog inside Flatpak, where the
// in-app browser would only see the sandbox.
QtObject {
    id: root

    property string browserTitle: ""
    property string bucket: "generic"
    property bool folderMode: false
    property bool saveMode: false
    property var filters: []
    property string defaultFileName: ""
    property var parentModal: null
    readonly property bool visible: (loader.item as FileBrowserModal)?.visible ?? false

    signal fileSelected(string path)

    function open() {
        if (!FilesService.sandboxed) {
            (loader.item as FileBrowserModal)?.open();
            return;
        }
        const picked = path => root.fileSelected(path);
        if (root.folderMode)
            FilesService.pickFolder(root.browserTitle, picked);
        else if (root.saveMode)
            FilesService.saveFile(root.browserTitle, root.defaultFileName, picked);
        else
            FilesService.pickFile(root.browserTitle, root.filters, picked);
    }

    function close() {
        (loader.item as FileBrowserModal)?.close();
    }

    readonly property LazyLoader loader: LazyLoader {
        active: !FilesService.sandboxed

        FileBrowserModal {
            parentModal: root.parentModal
            browserTitle: root.browserTitle
            bucket: root.bucket
            folderMode: root.folderMode
            saveMode: root.saveMode
            filters: root.filters
            defaultFileName: root.defaultFileName
            onFileSelected: path => root.fileSelected(path)
        }
    }
}
