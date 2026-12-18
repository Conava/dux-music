import QtQuick
import QtQuick.Shapes
import qs.Common
import qs.Services
import qs.DCommon.Widgets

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
    // drawn here, on a 24 by 24 grid: the icon font has no brand logos
    readonly property string logo: {
        switch (kind) {
        case "jellyfin":
            return "M12 2C9.8 2 1.6 17 2.6 19.3C3.8 22.2 20.2 22.2 21.4 19.3C22.4 17 14.2 2 12 2ZM12 6C13.2 6 18.6 15.8 18 17C17.2 18.6 6.8 18.6 6 17C5.4 15.8 10.8 6 12 6ZM12 9.6C11.4 9.6 8.7 14.4 9.1 15.2C9.6 16.1 14.4 16.1 14.9 15.2C15.3 14.4 12.6 9.6 12 9.6Z";
        case "ytmusic":
            return "M2 12a10 10 0 1 0 20 0a10 10 0 1 0 -20 0ZM5.5 12a6.5 6.5 0 1 0 13 0a6.5 6.5 0 1 0 -13 0ZM6.6 12a5.4 5.4 0 1 0 10.8 0a5.4 5.4 0 1 0 -10.8 0ZM10 9L15.2 12L10 15Z";
        }
        return "";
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

        Item {
            width: root.size
            height: width
            anchors.verticalCenter: parent.verticalCenter

            DIcon {
                anchors.centerIn: parent
                visible: root.logo === ""
                name: root.kind === "local" ? "folder" : "cloud"
                size: parent.width
                color: root.color
            }

            Shape {
                width: 24
                height: 24
                visible: root.logo !== ""
                scale: parent.width / 24
                transformOrigin: Item.TopLeft
                preferredRendererType: Shape.CurveRenderer

                ShapePath {
                    strokeWidth: -1
                    fillColor: root.color
                    fillRule: ShapePath.OddEvenFill
                    PathSvg {
                        path: root.logo
                    }
                }
            }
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
