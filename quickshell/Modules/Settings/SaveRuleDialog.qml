pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// Adds a save rule: which tracks of a library are written to a folder as files after every sync.
WindowDialog {
    id: root

    // "favorites" | "playlist" | "album" | "artist" | "everything"
    property string kind: "favorites"
    property string library: ""
    // {id, name} of the picked playlist, album or artist, or null
    property var picked: null
    property string filterText: ""
    // the daemon's answer to Add is pending
    property bool adding: false

    readonly property var libraries: CatalogService.libraries.filter(l => l.enabled && OnlineCatalogService.saveCapable(l.id))
    readonly property bool needsItem: kind === "playlist" || kind === "album" || kind === "artist"
    readonly property string folder: Paths.expandTilde(folderField.text.trim()).replace(/(.)\/+$/, "$1")
    readonly property var matches: {
        if (!opened || !needsItem || picked)
            return [];
        const all = kind === "playlist" ? PlaylistService.playlists.filter(p => p.kind === "server") : kind === "album" ? CatalogService.albums : CatalogService.artists;
        const needle = filterText.trim().toLowerCase();
        return all.filter(i => i.library === library && (needle === "" || label(i).toLowerCase().indexOf(needle) >= 0));
    }
    readonly property var items: matches.slice(0, PlayerMetrics.offlinePickerLimit)
    readonly property string blocker: {
        if (needsItem && !picked)
            return kind === "playlist" ? I18n.tr("Choose a playlist.", "download rule dialog, why add is disabled") : kind === "album" ? I18n.tr("Choose an album.", "download rule dialog, why add is disabled") : I18n.tr("Choose an artist.", "download rule dialog, why add is disabled");
        if (folder === "")
            return I18n.tr("Choose a folder.", "download rule dialog, why add is disabled");
        if (SaveService.rules.some(r => r.library === library && r.kind === kind && (r.itemId ?? "") === (picked?.id ?? "") && r.folder === folder))
            return I18n.tr("This rule already exists.", "download rule dialog, why add is disabled");
        return "";
    }

    function label(i) {
        return kind === "album" ? Phrases.join(i.title, i.artist) : i.name;
    }

    function add() {
        kind = "favorites";
        library = libraries[0]?.id ?? "";
        picked = null;
        filterText = "";
        search.text = "";
        folderField.text = SaveService.location.folder;
        adding = false;
        opened = true;
    }

    function pick(item) {
        picked = {
            "id": item.rawId,
            "name": label(item)
        };
    }

    function save() {
        if (blocker !== "" || adding)
            return;
        adding = true;
        SaveService.addRule(library, kind, picked?.id ?? "", folder, r => {
            adding = false;
            if (!r.error)
                opened = false;
        });
    }

    title: I18n.tr("Download automatically", "download rule dialog title")
    maximumHeight: parent ? parent.height - Theme.spacingXL * 2 : Infinity
    acceptEnabled: blocker === "" && !adding
    onAccepted: save()
    onRejected: opened = false

    DDropdown {
        id: libraryDropdown
        visible: root.libraries.length > 1
        width: parent.width
        dropdownWidth: SettingsMetrics.dropdownWidth
        text: I18n.tr("Library", "download rule dialog: which library the rule covers")
        options: root.libraries.map(l => l.name)
        optionValues: root.libraries.map(l => l.id)
        onValueChanged: value => {
            root.library = value;
            root.picked = null;
        }
    }

    Binding {
        target: libraryDropdown
        property: "currentValue"
        value: root.library
    }

    DDropdown {
        id: kindDropdown
        width: parent.width
        dropdownWidth: SettingsMetrics.dropdownWidth
        text: I18n.tr("Download", "download rule dialog: which tracks the rule writes")
        options: [I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature"), I18n.tr("Playlist", "home shelf source kind"), I18n.tr("Album", "an album: page label, list column, ReplayGain mode"), I18n.tr("Artist", "track list column"), I18n.tr("Whole library", "download rule: every track of a library")]
        optionValues: ["favorites", "playlist", "album", "artist", "everything"]
        onValueChanged: value => {
            root.kind = value;
            root.picked = null;
            root.filterText = "";
            search.text = "";
        }
    }

    Binding {
        target: kindDropdown
        property: "currentValue"
        value: root.kind
    }

    DListItem {
        id: pickedRow
        visible: root.needsItem && root.picked !== null
        width: parent.width
        surfaceColor: SettingsMetrics.rowColor
        firstInGroup: true
        lastInGroup: true
        Accessible.name: I18n.tr("Choose another", "download rule dialog button that clears the picked item")
        onClicked: root.picked = null

        StyledText {
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingL
            anchors.right: changeIcon.left
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            text: root.picked?.name ?? ""
            font.pixelSize: Theme.fontSizeMedium
            color: pickedRow.contentColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft
        }

        DIcon {
            id: changeIcon
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            name: "edit"
            size: Theme.iconSize
            color: pickedRow.contentColor
        }
    }

    DSearchField {
        id: search
        visible: root.needsItem && root.picked === null
        width: parent.width
        placeholderText: I18n.tr("Search", "offline rule picker search field")
        onTextChanged: root.filterText = text
    }

    Column {
        width: parent.width
        visible: root.needsItem && root.picked === null
        spacing: Theme.groupedListGap

        Repeater {
            model: root.items

            DListItem {
                id: row
                required property var modelData
                required property int index
                width: parent.width
                surfaceColor: SettingsMetrics.rowColor
                firstInGroup: index === 0
                lastInGroup: index === root.items.length - 1
                Accessible.name: rowLabel.text
                onClicked: root.pick(row.modelData)

                StyledText {
                    id: rowLabel
                    anchors.left: parent.left
                    anchors.leftMargin: Theme.spacingL
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingL
                    anchors.verticalCenter: parent.verticalCenter
                    text: root.label(row.modelData)
                    font.pixelSize: Theme.fontSizeMedium
                    color: row.contentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft
                }
            }
        }
    }

    StyledText {
        width: parent.width
        visible: text !== ""
        text: !root.needsItem || root.picked ? "" : root.matches.length === 0 ? I18n.tr("Nothing matches.", "offline rule picker empty result") : root.matches.length > root.items.length ? I18n.tr("Showing %1 of %2 matches", "offline rule picker overflow").arg(root.items.length).arg(root.matches.length) : ""
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    // the sandbox sees only folders picked in the portal's dialog: the field then only holds the pick
    DTextField {
        id: folderField
        width: parent.width
        visible: !FilesService.sandboxed
        outlined: true
        labelText: I18n.tr("Folder", "library dialog folder field")
        placeholderText: I18n.tr("~/Music", "example folder path in the library dialog")
        leftIconName: "create_new_folder"
        onAccepted: root.save()
    }

    StyledText {
        width: parent.width
        visible: FilesService.sandboxed && root.folder !== ""
        text: FilesService.label(root.folder)
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.surfaceText
        elide: Text.ElideMiddle
        wrapMode: Text.NoWrap
    }

    DButton {
        text: I18n.tr("Choose folder", "library dialog folder action")
        iconName: "folder_open"
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
        onClicked: folderPicker.open()
    }

    StyledText {
        width: parent.width
        visible: text !== ""
        text: root.blocker
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    PathPicker {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "save"
        folderMode: true
        onFileSelected: path => folderField.text = path
    }

    actions: [
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.rejected()
        },
        DButton {
            text: I18n.tr("Add", "dialog confirm button")
            enabled: root.blocker === "" && !root.adding
            onClicked: root.save()
        }
    ]
}
