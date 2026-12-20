pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Shapes
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// Shown once after the setup's last step: an orb with rings and covers, the welcome line and the two ways out.
FocusScope {
    id: root
    objectName: "welcomePage"

    readonly property bool motion: Theme.animationsEnabled
    readonly property real orb: PlayerMetrics.welcomeOrbSize
    readonly property real artWidth: orb * 4
    readonly property real artHeight: orb * 2
    // heading and Start playing under the art, Open advanced settings at the bottom
    readonly property real textHeight: heading.implicitHeight + buttons.height + 2 * Theme.spacingXL + advanced.height + Theme.spacingXL
    // the art shrinks on a short window; it never grows past its own size
    readonly property real fit: Math.max(0.3, Math.min(1, (height - textHeight - 2 * Theme.spacingXL) / artHeight, (width - 2 * Theme.spacingXL) / artWidth))
    readonly property int rtl: I18n.isRtl ? -1 : 1
    // offsets from the orb's center in orbs, and the tilt in degrees
    readonly property var spots: [[-1.55, -0.35, -8], [-1.05, 0.7, 6], [1.55, -0.3, 8], [1.05, 0.75, -6], [0.62, -0.82, 4], [-0.62, -0.86, -4]]
    // the albums whose covers are shown, one per spot; chosen and decoded ahead by the setup
    property var arts: []
    readonly property var plateNames: Object.keys(Theme.accents)
    readonly property real coverDelay: Theme.expressiveDurations.normal / 2
    // when the last cover has landed, where the text starts
    readonly property real textDelay: coverDelay + Math.min((spots.length - 1) * PlayerMetrics.listStaggerStep, PlayerMetrics.listStaggerMax) + Theme.expressiveDurations.expressiveDefaultSpatial
    readonly property bool hasTracks: CatalogService.libraries.some(l => l.enabled && (l.trackCount ?? 0) > 0)

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    // true while the shuffled queue is being filled; Home then shows with a track in the bar
    property bool starting: false

    function startPlaying(): void {
        // the daemon leaves out a library that can't shuffle (no account, not synced yet)
        const shufflable = CatalogService.libraries.filter(l => l.enabled && CatalogService.hasCapability(l.id, "randomTracks"));
        if (!hasTracks || shufflable.length === 0)
            return Router.finishSetup();
        starting = true;
        PlayerService.shuffleTracks([], {
            "type": "tracks"
        }, false, true, () => Router.finishSetup());
    }

    function openAdvanced(): void {
        Router.finishSetup();
        Qt.callLater(Router.openSettings, "");
    }

    Component.onCompleted: Qt.callLater(start.forceActiveFocus)

    Column {
        anchors.centerIn: parent
        // the composition sits in the room above the advanced button
        anchors.verticalCenterOffset: -(advanced.height + Theme.spacingXL) / 2
        width: parent.width - 2 * Theme.spacingXL
        spacing: Theme.spacingXL

        Item {
            width: parent.width
            height: root.artHeight * root.fit
            Accessible.ignored: true

            Item {
                id: art
                anchors.centerIn: parent
                width: root.artWidth
                height: root.artHeight
                scale: root.fit

                Repeater {
                    model: 3

                    Rectangle {
                        id: ring
                        required property int index
                        property real raw: 0
                        property bool started: false
                        readonly property real progress: root.motion ? raw : 1
                        anchors.centerIn: parent
                        width: root.orb
                        height: width
                        radius: width / 2
                        color: "transparent"
                        border.width: Theme.focusRingWidth > 0 ? Theme.focusRingWidth : PlayerMetrics.welcomeRingWidth
                        border.color: Theme.primary
                        scale: PlayerMetrics.welcomeRingStartScale + progress * (PlayerMetrics.welcomeRingScale - PlayerMetrics.welcomeRingStartScale)
                        opacity: started ? PlayerMetrics.welcomeRingAlpha * (1 - progress) : 0
                        visible: progress < 1

                        SequentialAnimation {
                            running: root.motion
                            PauseAnimation {
                                duration: ring.index * PlayerMetrics.listStaggerStep * 2
                            }
                            ScriptAction {
                                script: ring.started = true
                            }
                            NumberAnimation {
                                target: ring
                                property: "raw"
                                to: 1
                                duration: Theme.expressiveDurations.large
                                easing.type: Easing.BezierSpline
                                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
                            }
                        }
                    }
                }

                Rectangle {
                    id: orbShape
                    property real raw: 0
                    readonly property real progress: root.motion ? raw : 1
                    anchors.centerIn: parent
                    width: root.orb
                    height: width
                    radius: width / 2
                    color: Theme.primary
                    scale: progress

                    DIcon {
                        anchors.centerIn: parent
                        name: "music_note"
                        filled: true
                        size: root.orb / 2
                        color: Theme.onPrimary
                    }

                    NumberAnimation {
                        running: root.motion
                        target: orbShape
                        property: "raw"
                        to: 1
                        duration: Theme.expressiveDurations.expressiveDefaultSpatial
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
                    }
                }

                Repeater {
                    model: root.spots

                    Cover {
                        id: tile
                        required property var modelData
                        required property int index
                        objectName: "welcomeCover-" + index
                        property real raw: 0
                        readonly property real progress: root.motion ? raw : 1
                        x: art.width / 2 + root.rtl * modelData[0] * root.orb * progress - width / 2
                        y: art.height / 2 + modelData[1] * root.orb * progress - height / 2
                        rotation: modelData[2] * progress * root.rtl
                        scale: progress
                        opacity: Math.min(1, progress * 2)
                        item: root.arts[index] ?? ({
                                "accent": root.plateNames[index % Math.max(1, root.plateNames.length)] ?? ""
                            })

                        SequentialAnimation {
                            running: root.motion
                            PauseAnimation {
                                duration: root.coverDelay + Math.min(tile.index * PlayerMetrics.listStaggerStep, PlayerMetrics.listStaggerMax)
                            }
                            NumberAnimation {
                                target: tile
                                property: "raw"
                                to: 1
                                duration: Theme.expressiveDurations.expressiveDefaultSpatial
                                easing.type: Easing.BezierSpline
                                easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
                            }
                        }
                    }
                }
            }
        }

        StyledText {
            id: heading
            objectName: "welcomeHeading"
            property real raw: 0
            readonly property real progress: root.motion ? raw : 1
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            text: I18n.tr("Welcome to Dux Music", "setup welcome page heading")
            font.pixelSize: Theme.fontSizeXXLarge
            font.weight: Font.Medium
            color: Theme.surfaceText
            wrapMode: Text.WordWrap
            opacity: progress
            transform: Translate {
                y: (1 - heading.progress) * PlayerMetrics.listRise
            }
            Accessible.role: Accessible.Heading
        }

        Item {
            id: buttons
            property real raw: 0
            readonly property real progress: root.motion ? raw : 1
            width: parent.width
            height: start.height
            enabled: progress > 0
            opacity: progress
            transform: Translate {
                y: (1 - buttons.progress) * PlayerMetrics.listRise
            }

            DButton {
                id: start
                objectName: "welcomeStart"
                anchors.horizontalCenter: parent.horizontalCenter
                text: I18n.tr("Start playing", "setup welcome page button")
                iconName: "play_arrow"
                buttonHeight: Theme.buttonHeightM
                focus: true
                onEnabledChanged: if (enabled)
                    forceActiveFocus()
                enabled: !root.starting
                onClicked: root.startPlaying()
            }
        }
    }

    Item {
        id: advanced
        property real raw: 0
        readonly property real progress: root.motion ? raw : 1
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingXL
        width: advancedButton.width
        height: advancedButton.height
        enabled: progress > 0
        opacity: progress
        transform: Translate {
            y: (1 - advanced.progress) * PlayerMetrics.listRise
        }

        DButton {
            id: advancedButton
            objectName: "welcomeAdvanced"
            text: I18n.tr("Open advanced settings", "setup welcome page button")
            variant: "text"
            buttonHeight: Theme.buttonHeightS
            enabled: !root.starting
            onClicked: root.openAdvanced()
        }
    }

    SequentialAnimation {
        running: root.motion
        PauseAnimation {
            duration: root.textDelay
        }
        ParallelAnimation {
            NumberAnimation {
                target: heading
                property: "raw"
                to: 1
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
            NumberAnimation {
                target: buttons
                property: "raw"
                to: 1
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
            NumberAnimation {
                target: advanced
                property: "raw"
                to: 1
                duration: Theme.expressiveDurations.normal
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
            }
        }
    }

    // AlbumArt's look as one rounded path: the curve renderer antialiases its edge at any tilt and display scale, where
    // a rotated ClippingRectangle resamples its mask and content textures and turns blurred and stepped.
    component Cover: Item {
        id: cover

        property var item: null
        readonly property var pair: Theme.accent(item?.accent ?? "")
        readonly property bool showsArt: image.status === Image.Ready
        // the window's own ratio: Screen's is rounded up to a whole number under fractional scaling
        readonly property real dpr: Window.window?.devicePixelRatio ?? Screen.devicePixelRatio
        readonly property int decodeSize: Math.pow(2, Math.ceil(Math.log2(width * dpr)))

        width: PlayerMetrics.welcomeCoverSize
        height: width

        // only a texture for the path's fill; its size is the area it covers, like PreserveAspectCrop
        Image {
            id: image
            readonly property real aspect: implicitHeight > 0 ? implicitWidth / implicitHeight : 1
            width: cover.width * Math.max(1, aspect)
            height: cover.height * Math.max(1, 1 / aspect)
            visible: false
            source: cover.item ? PlayerService.coverUrl(cover.item) : ""
            sourceSize.width: cover.decodeSize
            sourceSize.height: cover.decodeSize
            fillMode: Image.PreserveAspectCrop
            asynchronous: true
            mipmap: true
        }

        Shape {
            anchors.fill: parent
            preferredRendererType: Shape.CurveRenderer

            ShapePath {
                strokeColor: "transparent"
                strokeWidth: 0
                fillColor: cover.pair?.container ?? Theme.secondaryContainer
                fillItem: cover.showsArt ? image : null
                // the fill spans the texture's pixels over the window's ratio, not the image item
                fillTransform: {
                    const k = image.implicitWidth > 0 ? image.width * cover.dpr / image.implicitWidth : 1;
                    return PlanarTransform.fromAffineMatrix(k, 0, 0, k, (cover.width - image.width) / 2, (cover.height - image.height) / 2);
                }

                PathRectangle {
                    width: cover.width
                    height: cover.height
                    radius: Theme.cornerRadiusM
                }
            }
        }

        DMaterialShape {
            anchors.centerIn: parent
            width: Math.round(parent.width * PlayerMetrics.artShapeRatio)
            height: width
            visible: !cover.showsArt && cover.pair !== null
            shape: cover.item?.shape ?? "circle"
            color: cover.pair?.onContainer ?? Theme.onSecondaryContainer
        }

        DIcon {
            anchors.centerIn: parent
            visible: !cover.showsArt && cover.pair === null
            name: "album"
            size: Math.round(parent.width * PlayerMetrics.artShapeRatio)
            color: Theme.onSecondaryContainer
        }
    }
}
