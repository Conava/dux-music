pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Effects
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Lyrics or the queue over the mini player's cover.
FocusScope {
    id: root

    // "" | "lyrics" | "queue"
    property string view: ""
    // what the panel blurs behind itself
    required property Item backdrop
    // the view drawn, which stays while the panel leaves
    property string shown: ""
    readonly property bool wanted: view !== ""
    property real reveal: wanted ? 1 : 0

    signal dismissed

    visible: reveal > 0
    enabled: wanted
    onViewChanged: {
        if (view === "")
            return;
        const switched = shown !== "" && shown !== view && reveal > 0;
        shown = view;
        if (switched && Theme.animationsEnabled)
            swap.restart();
    }

    Behavior on reveal {
        enabled: Theme.animationsEnabled
        NumberAnimation {
            duration: root.wanted ? Theme.expressiveDurations.normal : Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: root.wanted ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
        }
    }

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.wanted
        onEscaped: root.dismissed()
    }

    MultiEffect {
        anchors.fill: parent
        source: root.backdrop
        visible: root.visible
        opacity: root.reveal
        autoPaddingEnabled: false
        blurEnabled: true
        blur: 1
        blurMax: PlayerMetrics.miniPanelBlur
    }

    Rectangle {
        anchors.fill: parent
        opacity: root.reveal
        color: Theme.withAlpha(Theme.surfaceContainer, PlayerMetrics.miniPanelAlpha)
    }

    // nothing under the panel takes a click
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.AllButtons
        hoverEnabled: true
    }

    Item {
        width: parent.width
        height: parent.height
        // comes up from below and leaves a shorter way down
        y: (1 - root.reveal) * (root.wanted ? Theme.spacingXL : Theme.spacingL)
        opacity: root.reveal

        StyledText {
            id: heading
            objectName: "miniPanelTitle"
            width: parent.width
            height: PlayerMetrics.miniHeaderHeight
            text: root.shown === "queue" ? I18n.tr("Queue", "Queue") : I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab")
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
        }

        Loader {
            id: body
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: heading.bottom
            anchors.bottom: parent.bottom
            active: root.visible
            focus: true
            sourceComponent: root.shown === "queue" ? queueView : lyricsView

            NumberAnimation on opacity {
                id: swap
                running: false
                from: 0
                to: 1
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
    }

    Component {
        id: queueView

        MiniQueue {}
    }

    Component {
        id: lyricsView

        Item {
            LyricsView {
                id: lyrics
                anchors.fill: parent
                fixedLeadFontSize: Theme.fontSizeLarge
                sourceShown: false
                // closing the panel would cut off rows still being built
                bufferRatio: 0
                // one size and weight for every line, and the waiting ones stay readable over any cover
                leadWeight: Theme.fontWeightMedium
                restingAlpha: 1
                inactiveScale: 1
                unsungAlpha: PlayerMetrics.miniLyricsUnsungAlpha
                edgeFadeMax: Theme.spacingXL
                // the panel's height goes to the lines
                listInset: 0
            }

            DIcon {
                anchors.horizontalCenter: parent.horizontalCenter
                anchors.bottom: parent.verticalCenter
                anchors.bottomMargin: Theme.spacingL
                visible: !lyrics.ready && !lyrics.controller.pending
                name: "lyrics"
                size: Theme.iconSize
                color: Theme.onSurfaceVariant
            }

            // with nothing playing there is nothing the lyrics view could say
            StyledText {
                anchors.centerIn: parent
                width: parent.width - Theme.spacingL * 2
                visible: PlayerService.current === null
                text: I18n.tr("No lyrics available", "lyrics lookup found nothing")
                font.pixelSize: Theme.fontSizeLarge
                color: Theme.onSurfaceVariant
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WordWrap
            }
        }
    }
}
