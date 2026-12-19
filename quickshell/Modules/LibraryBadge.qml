import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Which library an item comes from: its kind's logo, with the name only where asked for.
Item {
    id: root

    property string libraryId: ""
    property bool named: false
    // a pill behind the logo, for rows and over cover art
    property bool plate: false
    property real maximumWidth: Infinity
    property color color: Theme.surfaceVariantText
    property real size: Theme.iconSizeSmall

    readonly property string kind: PlayerService.library(libraryId)?.kind ?? ""
    readonly property string name: PlayerService.libraryName(libraryId)
    // another enabled library shows the same logo, so only the name tells them apart
    readonly property bool shared: CatalogService.libraries.filter(l => l.enabled && iconOf(l.kind) === iconOf(kind)).length > 1
    function iconOf(of: string): string {
        return of === "jellyfin" || of === "ytmusic" || of === "local" ? of : "cloud";
    }

    implicitWidth: Math.min(maximumWidth, content.implicitWidth + (plate ? Theme.spacingS * 2 : 0))
    implicitHeight: size + Theme.spacingXS * 2
    Accessible.role: Accessible.StaticText
    Accessible.name: name

    Rectangle {
        anchors.fill: parent
        visible: root.plate
        radius: height / 2
        color: Theme.surfaceContainerHighest
    }

    Row {
        id: content
        anchors.verticalCenter: parent.verticalCenter
        x: root.plate ? Theme.spacingS : 0
        spacing: Theme.spacingXS

        DBrandIcon {
            anchors.verticalCenter: parent.verticalCenter
            name: root.kind === "local" ? "folder" : "cloud"
            brand: root.kind
            size: root.size
            color: root.color
        }

        StyledText {
            visible: root.named
            anchors.verticalCenter: parent.verticalCenter
            width: Math.min(implicitWidth, Math.max(0, root.maximumWidth - root.size - content.spacing - (root.plate ? Theme.spacingS * 2 : 0)))
            text: root.name
            font.pixelSize: Theme.fontSizeSmall
            color: root.color
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
        }
    }

    MouseArea {
        id: hover
        anchors.fill: parent
        hoverEnabled: true
        acceptedButtons: Qt.NoButton
    }

    DTooltipHost {
        text: root.name
        target: root
        hoverArea: hover
    }
}
