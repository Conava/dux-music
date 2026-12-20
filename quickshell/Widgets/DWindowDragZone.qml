import QtQuick

// The shared DWindowDragArea plus a switch for double-click maximize, which a window without a restore control turns off.
MouseArea {
    id: root

    required property var controls
    property bool doubleClickMaximizes: true

    enabled: controls !== null
    onPressed: root.controls.tryStartMove()
    onDoubleClicked: {
        if (doubleClickMaximizes)
            root.controls.tryToggleMaximize();
    }
}
