pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// Shows a key combination; click (or Enter/Space) and press keys to record a new one. Escape or leaving the field
// cancels, Backspace removes. `captured` carries Qt's portable text, e.g. "Ctrl+Shift+F", or "" to remove.
FocusScope {
    id: root

    property string sequence: ""
    property bool recording: false

    signal captured(string sequence)
    // a key without a portable name was pressed
    signal refused

    // the combination as the keyboard labels it
    readonly property string label: shortcutText.nativeText
    readonly property real fieldWidth: Style.buttonHeightS * 4

    // the key's portable name, or "" for a modifier alone or a key without one
    function keyName(event) {
        const k = event.key;
        if (k >= Qt.Key_A && k <= Qt.Key_Z || k >= Qt.Key_0 && k <= Qt.Key_9)
            return String.fromCharCode(k);
        if (k >= Qt.Key_F1 && k <= Qt.Key_F35)
            return "F" + (k - Qt.Key_F1 + 1);
        switch (k) {
        case Qt.Key_Space:
            return "Space";
        case Qt.Key_Return:
        case Qt.Key_Enter:
            return "Return";
        case Qt.Key_Delete:
            return "Del";
        case Qt.Key_Home:
            return "Home";
        case Qt.Key_End:
            return "End";
        case Qt.Key_PageUp:
            return "PgUp";
        case Qt.Key_PageDown:
            return "PgDown";
        case Qt.Key_Left:
            return "Left";
        case Qt.Key_Right:
            return "Right";
        case Qt.Key_Up:
            return "Up";
        case Qt.Key_Down:
            return "Down";
        }
        // punctuation and Latin-1 letters such as umlauts: the character itself, for the keys Qt names by it
        // the micro sign and y with dots are recorded but never fire
        return k > 0x20 && k < 0x7f || k > 0xa0 && k < 0xff && k !== 0xb5 ? String.fromCharCode(k) : "";
    }

    function capture(event) {
        if (event.key === Qt.Key_Escape && event.modifiers === Qt.NoModifier) {
            recording = false;
            return;
        }
        if (event.key === Qt.Key_Backspace && event.modifiers === Qt.NoModifier) {
            recording = false;
            captured("");
            return;
        }
        const key = keyName(event);
        if (key === "") {
            // a modifier alone is the start of a combination
            if ([Qt.Key_Shift, Qt.Key_Control, Qt.Key_Alt, Qt.Key_AltGr, Qt.Key_Meta, Qt.Key_Super_L, Qt.Key_Super_R].includes(event.key))
                return;
            recording = false;
            refused();
            return;
        }
        const mods = [];
        if (event.modifiers & Qt.ControlModifier)
            mods.push("Ctrl");
        if (event.modifiers & Qt.AltModifier)
            mods.push("Alt");
        if (event.modifiers & Qt.ShiftModifier)
            mods.push("Shift");
        if (event.modifiers & Qt.MetaModifier)
            mods.push("Meta");
        recording = false;
        captured(mods.concat([key]).join("+"));
    }

    // call when the captured combination is refused
    function shake() {
        shaker.shake();
    }

    function start() {
        recording = true;
        forceActiveFocus();
    }

    implicitWidth: Math.max(fieldWidth, value.implicitWidth + Style.spacingL * 2)
    implicitHeight: Style.buttonHeightS
    activeFocusOnTab: true
    transform: DShake {
        id: shaker
    }
    Accessible.role: Accessible.Button
    Accessible.name: value.text
    Accessible.onPressAction: start()
    onActiveFocusChanged: {
        if (!activeFocus)
            recording = false;
    }
    // while recording, every key is this field's, also the ones a window has a shortcut on
    Keys.onShortcutOverride: event => event.accepted = recording
    Keys.onPressed: event => {
        if (recording) {
            event.accepted = true;
            capture(event);
            return;
        }
        if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter || event.key === Qt.Key_Space) {
            event.accepted = true;
            start();
        }
    }

    Shortcut {
        id: shortcutText
        enabled: false
        sequence: root.sequence
    }

    Rectangle {
        id: frame
        anchors.fill: parent
        radius: root.recording ? Style.fullRadius(width, height) : Style.cornerRadiusM
        color: root.recording ? Style.primaryContainer : Style.surfaceContainerHighest

        Behavior on radius {
            enabled: !Style.reduceMotion
            NumberAnimation {
                duration: Style.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Style.expressiveCurves.standard
            }
        }

        Behavior on color {
            enabled: !Style.reduceMotion
            ColorAnimation {
                duration: Style.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
            }
        }
    }

    MouseArea {
        anchors.fill: parent
        cursorShape: Qt.PointingHandCursor
        onClicked: root.recording ? root.recording = false : root.start()
    }

    StyledText {
        id: value
        anchors.centerIn: parent
        text: {
            if (root.recording)
                return I18n.tr("Press keys…", "Key combination field while it records");
            return root.sequence !== "" ? root.label : I18n.tr("None", "None");
        }
        font.pixelSize: Style.fontSizeMedium
        font.weight: root.recording || root.sequence !== "" ? Style.fontWeightMedium : Font.Normal
        color: {
            if (root.recording)
                return Style.onPrimaryContainer;
            return root.sequence !== "" ? Style.surfaceText : Style.surfaceVariantText;
        }
    }

    FocusRing {
        radius: frame.radius
    }
}
