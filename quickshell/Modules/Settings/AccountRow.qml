pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// One account of a session: photo, name, and its email (its handle when the service gives none). The current one
// is checked; another is chosen by clicking it, so a session with one account shows a plain row.
SettingsRow {
    id: root

    required property var choice
    // the stored library whose cover loader serves the photo, "" for a sign-in that has no library yet
    property string libraryId: ""

    readonly property bool selected: choice.selected === true

    title: choice.name
    subtitle: choice.email || choice.handle || ""
    clickable: !selected
    searchable: false
    Accessible.role: Accessible.RadioButton
    Accessible.checked: selected

    leading: AlbumArt {
        width: Theme.iconButtonSize
        height: width
        radius: Theme.fullRadius(width, height)
        item: root.libraryId !== "" && root.choice.photo ? {
            "library": root.libraryId,
            "coverId": root.choice.photo
        } : null
        placeholderIcon: "person"
    }

    DIcon {
        anchors.verticalCenter: parent.verticalCenter
        visible: root.selected
        name: "check"
        size: Theme.iconSize
        color: Theme.primary
    }
}
