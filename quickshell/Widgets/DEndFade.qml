pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
import qs.DCommon.Common

// A strip of what lies below a clipping view, blurred and dissolved more and more toward its bottom: the end
// counterpart of DEdgeFade. Sits right below the view, which ends a strip's height above where the content may run.
// It shows while more follows, grows in over the last stretch and is gone at the end of the content.
Item {
    id: root

    required property Flickable target
    // Whether a strip can be drawn at all, which the view's size may depend on. It never reads the scroll position;
    // a shader that failed to build is noticed once, when the first strip tries it.
    readonly property bool painting: Style.scrollShadowsEnabled && GraphicsInfo.api !== GraphicsInfo.Software && !failed
    // whether the strip is drawn now: only while more follows
    readonly property bool shown: loader.active
    property bool failed: false
    // how far the content still runs below the view
    readonly property real below: Math.max(0, target.contentHeight - target.height - (target.contentY - target.originY))

    Loader {
        id: loader

        anchors.fill: parent
        // content kept out of sight must not hold its textures
        active: root.painting && root.visible && root.height > 0 && root.below > 0.5
        sourceComponent: Item {
            id: strip

            readonly property real pixelRatio: Window.window?.devicePixelRatio ?? Screen.devicePixelRatio
            // The strip in device pixels, starting on the pixel row where the view's clip ends.
            // An ancestor moving it signals nothing, so this is read again on scroll, move and resize
            readonly property rect grid: {
                void [root.target.contentY, root.target.contentX, root.target.x, root.target.y, root.x, root.y, strip.width, strip.height];
                const at = strip.mapToItem(null, 0, 0);
                const left = Math.floor(strip.snap(at.x * strip.pixelRatio));
                const right = Math.ceil(strip.snap((at.x + strip.width) * strip.pixelRatio) - 0.01);
                const seam = Math.round(strip.snap(at.y * strip.pixelRatio));
                const rows = Math.max(1, Math.round(strip.height * strip.pixelRatio));
                return Qt.rect(left / strip.pixelRatio - at.x, seam / strip.pixelRatio - at.y, Math.max(1, right - left), rows);
            }
            readonly property size texels: Qt.size(strip.grid.width, strip.grid.height)
            // OpenGL textures are filled upside down, which flips how an edge through pixel centres rounds
            readonly property real tie: GraphicsInfo.api === GraphicsInfo.OpenGL ? 0.01 / strip.pixelRatio : 0
            readonly property real strength: Math.min(1, root.below / root.height)
            readonly property real sigma: strip.texels.height * 0.16 * strip.strength

            function snap(pixels) {
                return Math.round(pixels * 64) / 64;
            }

            // The shader dissolves toward the top of its picture, so the content goes in upside down and the
            // picture is drawn upside down again. A texture mirroring flag doesn't reach a custom shader
            ShaderEffectSource {
                id: behind

                readonly property point origin: {
                    void [strip.grid, root.target.contentX, root.target.contentY];
                    return root.target.contentItem.mapFromItem(strip, strip.grid.x, strip.grid.y);
                }

                sourceItem: root.target.contentItem
                sourceRect: Qt.rect(behind.origin.x, behind.origin.y + strip.tie, picture.width, picture.height)
                textureSize: strip.texels
                visible: false
            }

            Item {
                id: upsideDown

                width: picture.width
                height: picture.height
                visible: false
                layer.enabled: true
                layer.textureSize: strip.texels

                ShaderEffect {
                    readonly property ShaderEffectSource source: behind

                    anchors.fill: parent
                    transform: Scale {
                        origin.y: upsideDown.height / 2
                        yScale: -1
                    }
                }
            }

            ShaderEffect {
                id: columnPass

                readonly property Item source: upsideDown
                readonly property real columns: 1
                readonly property real sigma: strip.sigma
                readonly property real strength: strip.strength
                readonly property size texels: strip.texels

                width: picture.width
                height: picture.height
                visible: false
                layer.enabled: true
                layer.smooth: true
                layer.textureSize: strip.texels
                fragmentShader: picture.fragmentShader
            }

            ShaderEffect {
                id: picture

                readonly property ShaderEffect source: columnPass
                readonly property real columns: 0
                readonly property real sigma: strip.sigma
                readonly property real strength: strip.strength
                readonly property size texels: strip.texels

                x: strip.grid.x
                y: strip.grid.y
                width: strip.grid.width / strip.pixelRatio
                height: strip.grid.height / strip.pixelRatio
                transform: Scale {
                    origin.y: picture.height / 2
                    yScale: -1
                }
                fragmentShader: Qt.resolvedUrl("../DCommon/Shaders/qsb/edge_blur.frag.qsb")
                onStatusChanged: {
                    if (status === ShaderEffect.Error)
                        root.failed = true;
                }
            }
        }
    }
}
