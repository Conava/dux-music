import QtQuick
import qs.DCommon.Widgets

// Measures lyrics with the same text type that draws them, so a row never comes out wider than it was laid out.
// Every measured text is laid out for real, so the widths are kept: a line is wrapped again each time it nears the view.
Item {
    id: root

    property alias font: probe.font
    readonly property real lineHeight: metrics.height

    visible: false

    readonly property int _most: 4000
    property var _widths: new Map()
    property string _measured: ""
    property bool _complete: false

    function advanceWidth(text) {
        // compared here: a caller that heard of the new font first would still get the old widths
        const used = [probe.font.family, probe.font.pixelSize, probe.font.weight].join();
        if (used !== _measured) {
            _measured = used;
            _widths.clear();
        }
        const known = _widths.get(text);
        if (known !== undefined)
            return known;
        probe.text = text;
        // a text measures 0 until its component is complete
        if (!_complete)
            return probe.implicitWidth;
        if (_widths.size >= _most)
            _widths.clear();
        _widths.set(text, probe.implicitWidth);
        return probe.implicitWidth;
    }

    Component.onCompleted: _complete = true

    StyledText {
        id: probe
        wrapMode: Text.NoWrap
        elide: Text.ElideNone
    }

    FontMetrics {
        id: metrics
        font: probe.font
    }
}
