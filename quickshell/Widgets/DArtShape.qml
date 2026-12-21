pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common

// Masks its children (artwork) to a rounded square of `radius`; morph 0 is a circle, 1 the square.
// Size it square. It never animates by itself: the caller drives morph and stops it when hidden.
Item {
    id: root

    property real morph: 1
    property real radius: Style.cornerRadiusXL

    layer.enabled: true
    layer.smooth: true
    layer.effect: ShaderEffect {
        // the layer sets this before the shader's own sampler property exists
        property var source

        readonly property real morph: Math.max(0, Math.min(1, root.morph))
        readonly property real sizePx: root.width
        readonly property real cornerRadius: root.width > 0 ? root.radius / root.width : 0

        fragmentShader: Qt.resolvedUrl("../Shaders/qsb/art_shape.frag.qsb")
    }
}
