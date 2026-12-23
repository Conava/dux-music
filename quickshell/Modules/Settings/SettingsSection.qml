import QtQuick

// A part of a settings page that is built when it can be seen: with the page where it starts inside the window, a few
// frames later below that. Unwanted, it isn't built until the settings search asks for the whole page.
Loader {
    id: root

    default property Component section: null
    // the current setup shows this part
    property bool wanted: true
    readonly property bool isSettingsSection: true

    width: parent?.width ?? 0
    visible: wanted
    active: false
    sourceComponent: section
}
