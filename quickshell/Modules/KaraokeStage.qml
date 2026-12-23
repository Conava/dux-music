pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Karaoke.js" as Karaoke

// What the karaoke view shows: the voices' two-sided background, the track and the voices' names, the lines, and the
// controls. KaraokeView builds it while it is on screen.
Item {
    id: root

    // on screen and not minimized
    property bool shown: false
    property real ambientReach: 0
    // why there are no lines, "" with synced lyrics
    property string message: ""
    readonly property Item closeButton: closer
    readonly property real controlsHeight: height - footer.y

    readonly property var scheme: ArtColors.nowPlaying
    readonly property var colors: {
        const surface = Theme.withAlpha(scheme?.surface ?? Theme.surface, 1);
        const accents = [scheme?.primary ?? Theme.primary, scheme?.tertiary ?? Theme.tertiary, scheme?.secondary ?? Theme.secondary].map(c => Theme.withAlpha(c, 1));
        accents[1] = Karaoke.secondAccent(accents[0], accents[1]);
        const colors = Karaoke.palette(surface, Theme.withAlpha(scheme?.surfaceText ?? Theme.surfaceText, 1), accents, duet);
        colors.track = Theme.blend(surface, accents[0], PlayerMetrics.lyricsRestAlpha);
        return colors;
    }
    readonly property bool ready: message === "" && controller.synced
    readonly property bool duet: ready && lines.voices.length > 1
    readonly property bool narrow: width < PlayerMetrics.fullWideBreakpoint
    readonly property real margin: narrow ? Theme.spacingL : Theme.spacingXL
    // null when nothing else follows: the queue's end, or this track over and over
    readonly property var nextTrack: PlayerService.repeat === "one" ? null : PlayerService.queue[PlayerService.queueIndex + 1] ?? (PlayerService.repeat === "all" ? PlayerService.queue[0] : null) ?? null

    readonly property LyricsController controller: LyricsController {
        enabled: root.shown
        leadIn: PlayerMetrics.karaokeLineLeadIn
    }

    function playButton(): Item {
        return named(transport, "playPause");
    }

    function named(item: Item, name: string): Item {
        for (const child of item.children) {
            const found = child.objectName === name ? child : named(child, name);
            if (found)
                return found;
        }
        return null;
    }

    // each singer's side in its own color, in a soft blend; one voice has the whole view
    Item {
        y: -root.ambientReach
        width: parent.width
        height: parent.height + root.ambientReach

        Rectangle {
            id: sides
            objectName: "karaokeBackground"
            property color startColor: root.colors.sides[0]
            property color endColor: root.duet ? root.colors.sides[1] : startColor
            Fade on startColor {}
            Fade on endColor {}
            readonly property color leftColor: I18n.isRtl ? endColor : startColor
            readonly property color rightColor: I18n.isRtl ? startColor : endColor

            anchors.fill: parent
            gradient: Gradient {
                orientation: Gradient.Horizontal
                GradientStop {
                    position: PlayerMetrics.karaokeBlendStart
                    color: sides.leftColor
                }
                GradientStop {
                    position: 1 - PlayerMetrics.karaokeBlendStart
                    color: sides.rightColor
                }
            }
        }

        SungSide {
            objectName: "karaokeStart"
            atLeft: !I18n.isRtl
            home: 0
            voice: root.ready ? lines.singing.start : -1
        }

        SungSide {
            objectName: "karaokeEnd"
            atLeft: I18n.isRtl
            home: 1
            voice: root.duet ? lines.singing.end : -1
        }
    }

    // the background follows a new cover's colors
    component Fade: Behavior {
        enabled: Theme.animationsEnabled && root.shown
        ColorAnimation {
            duration: Theme.expressiveDurations.expressiveDefaultSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
        }
    }

    // a title that runs round while it doesn't fit, at the reading start or end
    component TrackTitle: DScrollingText {
        id: title

        required property bool atStart
        property real fontSize: Theme.fontSizeMedium

        color: root.colors.together
        font.pixelSize: fontSize
        font.weight: Theme.fontWeightMedium
        horizontalAlignment: atStart !== I18n.isRtl ? Text.AlignLeft : Text.AlignRight
        active: root.shown && PlayerService.playing
        fadeEdges: true
        loop: true
        holdStartMs: PlayerMetrics.mediaTextScrollHold
        loopGap: PlayerMetrics.mediaTextScrollGap
        pxPerMs: PlayerMetrics.mediaTextScrollSpeed / 1000
        stepInterval: PlayerMetrics.mediaTextScrollStep
        opacity: slide.fade
        transform: Translate {
            x: slide.shift
        }

        TextSlide {
            id: slide
            owner: title
            text: title.text
            font: title.font
            color: title.color
            horizontalAlignment: title.horizontalAlignment
        }
    }

    // brightens one side while its voice sings, or the whole view for one voice
    component SungSide: Rectangle {
        id: side

        required property bool atLeft
        // the voice whose side this is, and the one singing on it, -1 for none
        required property int home
        property int voice: -1
        // the color stays while the side fades
        property int lastVoice: home
        property color voiceColor: root.colors.singing[lastVoice % root.colors.singing.length]
        property color restColor: root.colors.sides[home]

        onVoiceChanged: {
            if (voice >= 0)
                lastVoice = voice;
        }

        x: atLeft ? 0 : parent.width - width
        width: root.duet ? Math.ceil(parent.width / 2) : parent.width
        height: parent.height
        opacity: voice >= 0 ? 1 : 0
        visible: opacity > 0
        gradient: Gradient {
            orientation: Gradient.Horizontal
            GradientStop {
                position: 0
                color: side.atLeft || !root.duet ? side.voiceColor : Theme.withAlpha(side.restColor, 0)
            }
            GradientStop {
                position: 1
                color: side.atLeft && root.duet ? Theme.withAlpha(side.restColor, 0) : side.voiceColor
            }
        }

        Behavior on opacity {
            enabled: Theme.animationsEnabled && root.shown
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
    }

    Item {
        id: header
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: Theme.spacingL
        height: Math.max(closer.height, track.implicitHeight)

        Column {
            id: track
            objectName: "karaokeTrack"
            anchors.left: parent.left
            anchors.right: legend.visible ? legend.left : closer.left
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXS

            TrackTitle {
                objectName: "karaokeTitle"
                width: parent.width
                text: PlayerService.current?.title ?? ""
                fontSize: Theme.fontSizeLarge
                atStart: true
            }

            MediaSubtitle {
                width: parent.width
                track: PlayerService.current
                line: "artists"
                centered: false
                fontSize: Theme.fontSizeMedium
                scrolls: true
                active: root.shown && PlayerService.playing
            }
        }

        Row {
            id: legend
            objectName: "karaokeLegend"
            anchors.right: closer.left
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            visible: root.duet
            spacing: Theme.spacingL

            Repeater {
                id: names
                model: root.duet ? lines.voices : []

                Row {
                    id: voice
                    required property var modelData
                    spacing: Theme.spacingS

                    Rectangle {
                        anchors.verticalCenter: parent.verticalCenter
                        width: Theme.spacingM
                        height: width
                        radius: Theme.fullRadius(width, height)
                        color: root.colors.sung[voice.modelData.index % root.colors.sung.length]
                    }

                    StyledText {
                        anchors.verticalCenter: parent.verticalCenter
                        width: Math.min(implicitWidth, (root.width * PlayerMetrics.karaokeLegendShare - (names.count - 1) * legend.spacing) / Math.max(1, names.count) - Theme.spacingM - Theme.spacingS)
                        text: voice.modelData.name !== "" ? voice.modelData.name : I18n.tr("Voice %1", "karaoke view: a singer without a name, %1 is a number").arg(voice.modelData.index + 1)
                        color: root.colors.together
                        font.pixelSize: Theme.fontSizeMedium
                        font.weight: Theme.fontWeightMedium
                        wrapMode: Text.NoWrap
                        elide: Text.ElideRight
                    }
                }
            }
        }

        DIconButton {
            id: closer
            objectName: "karaokeClose"
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            iconName: "close"
            variant: "tonal"
            containerColor: ArtColors.accentSecondaryContainer
            contentColor: ArtColors.onAccentSecondaryContainer
            Accessible.name: I18n.tr("Close karaoke", "karaoke view close button")
            tooltipText: Accessible.name
            onClicked: Router.karaokeOpen = false
        }
    }

    KaraokeLines {
        id: lines
        objectName: "karaokeLines"
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: header.bottom
        anchors.bottom: footer.top
        anchors.leftMargin: root.narrow ? Theme.spacingL : Theme.spacingXL * 2
        anchors.rightMargin: anchors.leftMargin
        anchors.topMargin: Theme.spacingL
        anchors.bottomMargin: Theme.spacingL
        visible: root.ready
        controller: root.controller
        colors: root.colors
        shown: root.shown
    }

    DLoadingIndicator {
        anchors.centerIn: lines
        visible: root.controller.pending
        contained: true
        Accessible.role: Accessible.ProgressBar
        Accessible.name: I18n.tr("Loading lyrics", "lyrics loading indicator")
    }

    StyledText {
        objectName: "karaokeMessage"
        anchors.centerIn: lines
        width: lines.width
        visible: !root.ready && !root.controller.pending
        text: root.message
        color: root.colors.together
        font.pixelSize: Theme.fontSizeXLarge
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
    }

    Item {
        id: footer
        objectName: "karaokeControls"
        x: root.margin
        y: parent.height - height - root.margin
        width: parent.width - root.margin * 2
        height: root.narrow ? position.height + Theme.spacingS + transport.implicitHeight : Math.max(position.height, transport.implicitHeight)

        // media progress and the transport run left to right in either direction
        Item {
            id: position
            LayoutMirroring.enabled: false
            x: Math.round((parent.width - width) / 2)
            y: root.narrow ? 0 : Math.round((parent.height - height) / 2)
            width: root.narrow ? parent.width : Math.min(PlayerMetrics.karaokeSeekWidth, parent.width - (transport.implicitWidth + Theme.spacingL) * 2)
            height: seekbar.height + Math.max(elapsed.implicitHeight, duration.implicitHeight)

            MediaSeekbar {
                id: seekbar
                width: parent.width
                visible: root.shown
                styled: true
                waves: false
            }

            NowPlayingZone {
                id: elapsed
                anchors.left: parent.left
                anchors.top: seekbar.bottom
                context: "view"
                types: ["elapsed"]
            }

            NowPlayingZone {
                id: duration
                anchors.right: parent.right
                anchors.top: seekbar.bottom
                context: "view"
                types: ["duration"]
            }
        }

        NowPlayingZone {
            id: transport
            x: Math.round(root.narrow ? (parent.width - width) / 2 : I18n.isRtl ? parent.width - width : 0)
            y: root.narrow ? parent.height - height : Math.round((parent.height - height) / 2)
            context: "view"
            size: "m"
            types: ["previous", "playPause", "next"]
        }

        Column {
            id: next
            objectName: "karaokeNextTrack"
            readonly property real room: root.narrow ? (parent.width - transport.width) / 2 - Theme.spacingL : (parent.width - position.width) / 2 - Theme.spacingL
            width: Math.max(0, room)
            x: I18n.isRtl ? 0 : parent.width - width
            y: Math.round(transport.y + (transport.height - height) / 2)
            visible: root.nextTrack !== null
            spacing: Theme.spacingXXS

            StyledText {
                width: parent.width
                text: I18n.tr("Next", "karaoke view: label over the title of the track that plays next")
                color: ArtColors.textVariant
                font.pixelSize: Theme.fontSizeSmall
                horizontalAlignment: Text.AlignRight
                wrapMode: Text.NoWrap
            }

            TrackTitle {
                width: parent.width
                text: root.nextTrack?.title ?? ""
                atStart: false
            }
        }
    }
}
