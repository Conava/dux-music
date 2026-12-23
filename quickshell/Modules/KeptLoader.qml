import QtQuick

// A part built the first time it is wanted, then kept.
Loader {
    property bool wanted: false

    active: false
    onWantedChanged: {
        if (wanted)
            active = true;
    }
    Component.onCompleted: {
        if (wanted)
            active = true;
    }
}
