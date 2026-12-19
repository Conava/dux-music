import QtQuick
import QtQuick.Shapes
import qs.DCommon.Common
import qs.DCommon.Widgets

// A DIcon that draws a service's logo when `brand` names one the icon font lacks; any other brand shows `name`.
// The logos are drawn on a 24 by 24 grid.
Item {
    id: root

    property string name: ""
    // a library kind: "jellyfin" or "ytmusic"
    property string brand: ""
    property real size: Style.iconSize
    property bool filled: false
    property color color: Style.onSurface

    readonly property string logo: {
        switch (brand) {
        case "jellyfin":
            return "M12 2C9.8 2 1.6 17 2.6 19.3C3.8 22.2 20.2 22.2 21.4 19.3C22.4 17 14.2 2 12 2ZM12 6C13.2 6 18.6 15.8 18 17C17.2 18.6 6.8 18.6 6 17C5.4 15.8 10.8 6 12 6ZM12 9.6C11.4 9.6 8.7 14.4 9.1 15.2C9.6 16.1 14.4 16.1 14.9 15.2C15.3 14.4 12.6 9.6 12 9.6Z";
        case "ytmusic":
            return "M2 12a10 10 0 1 0 20 0a10 10 0 1 0 -20 0ZM5.5 12a6.5 6.5 0 1 0 13 0a6.5 6.5 0 1 0 -13 0ZM6.6 12a5.4 5.4 0 1 0 10.8 0a5.4 5.4 0 1 0 -10.8 0ZM10 9L15.2 12L10 15Z";
        }
        return "";
    }

    implicitWidth: Math.round(size)
    implicitHeight: Math.round(size)

    DIcon {
        anchors.centerIn: parent
        visible: root.logo === ""
        name: root.name
        size: root.size
        filled: root.filled
        color: root.color
    }

    Shape {
        width: 24
        height: 24
        visible: root.logo !== ""
        scale: root.size / 24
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
