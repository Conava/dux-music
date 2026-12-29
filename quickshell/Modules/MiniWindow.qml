pragma ComponentBehavior: Bound

import QtQuick
import Quickshell.Widgets
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format

// The mini player: the cover with lyrics or the queue over it, and the player's controls below.
DFloatingWindow {
    id: window

    signal closeRequested
    signal mainRequested

    readonly property var track: PlayerService.current
    // "" | "lyrics" | "queue"
    property string panel: ""

    // the focus was asked for before the player said what plays
    property bool awaitingTrack: false

    function takeFocus() {
        awaitingTrack = !track;
        (track ? play : lyricsButton).forceActiveFocus();
    }

    onTrackChanged: {
        if (!track || !awaitingTrack)
            return;
        awaitingTrack = false;
        // later, once play is enabled; not if the focus has moved since
        if (lyricsButton.activeFocus)
            Qt.callLater(takeFocus);
    }

    function togglePanel(view) {
        picker.close();
        panel = panel === view ? "" : view;
    }

    function closePanel() {
        const opener = panel === "queue" ? queueButton : lyricsButton;
        const inside = coverPanel.activeFocus;
        panel = "";
        if (inside)
            opener.forceActiveFocus(Qt.TabFocusReason);
    }

    function keepSize() {
        if (!visible || !backingWindowVisible || maximized)
            return;
        // a tile or a column the compositor hands out isn't a size to come back to
        if (screen && (width > screen.width / 2 || height > screen.height * 0.9))
            return;
        SettingsData.miniWidth = width;
        SettingsData.miniHeight = height;
    }

    // the window rule that keeps it on top matches this title, so it isn't translated
    title: "Mini player"
    minimumSize: Qt.size(PlayerMetrics.miniMinWidth, PlayerMetrics.miniMinHeight)
    implicitWidth: Math.max(PlayerMetrics.miniMinWidth, SettingsData.miniWidth)
    implicitHeight: Math.max(PlayerMetrics.miniMinHeight, SettingsData.miniHeight)
    surfaceColor: Theme.withAlpha(Theme.hostRecessSurface, Theme.floatingWindowTransparency)
    onWidthChanged: keepSize()
    onHeightChanged: keepSize()
    onVisibleChanged: {
        if (visible)
            return;
        picker.close();
        panel = "";
    }
    onClosed: window.closeRequested()

    component Control: DActionButton {
        property bool on: false
        property string label: ""

        anchors.verticalCenter: parent.verticalCenter
        buttonSize: Theme.buttonHeightS
        iconSize: Theme.iconSizeMedium
        backgroundColor: on ? Theme.secondaryContainer : "transparent"
        iconColor: on ? Theme.onSecondaryContainer : Theme.hostTextVariant
        radius: on && !pressed ? Theme.cornerRadiusM : Theme.buttonRadius(width, height, buttonSize, pressed, true)
        tooltipText: label
        tooltipSide: "top"
        Accessible.name: label
    }

    component CoverButton: DActionButton {
        buttonSize: Theme.buttonHeightS
        backgroundColor: Theme.surfaceContainerHigh
        iconColor: Theme.onSurface
        Accessible.name: tooltipText
    }

    component Time: StyledText {
        anchors.verticalCenter: parent.verticalCenter
        font.pixelSize: Theme.fontSizeSmall
        font.weight: Theme.fontWeightMedium
        color: Theme.surfaceText
        wrapMode: Text.NoWrap
    }

    FocusScope {
        id: scope
        anchors.fill: parent
        focus: true
        // a hidden window's items still count as visible, so their timers and animations would go on
        visible: window.visible

        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        HoverHandler {
            id: hover
        }

        // under everything: the window is moved by any part of it that takes no click
        DWindowDragZone {
            anchors.fill: parent
            controls: windowControls
            doubleClickMaximizes: false
        }

        WindowShortcuts {
            appShown: true
            inlineSettingsOpen: false
            railOpen: false
            closesOnEscape: false
            playerOnly: true
            keyItem: scope.Window.activeFocusItem
            onMiniRequested: window.mainRequested()
        }

        DisconnectedState {
            anchors.centerIn: parent
            width: parent.width - Theme.spacingL * 2
            visible: !DaemonBridge.connected
        }

        Item {
            id: player
            anchors.fill: parent
            anchors.margins: Theme.spacingL
            visible: DaemonBridge.connected

            // takes what the rows below leave of the height
            ClippingRectangle {
                id: stage
                objectName: "miniStage"
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.bottom: below.top
                anchors.bottomMargin: Theme.spacingS
                radius: Theme.cornerRadiusL
                color: "transparent"

                AlbumArt {
                    id: art
                    anchors.fill: parent
                    radius: 0
                    item: window.track
                    handoff: true
                    placeholderIcon: "music_note"
                }

                MiniPanel {
                    id: coverPanel
                    anchors.fill: parent
                    view: window.panel
                    backdrop: art
                    onDismissed: window.closePanel()
                }

                Item {
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.margins: Theme.spacingS
                    height: Theme.buttonHeightS
                    opacity: hover.hovered || window.panel !== "" || mainButton.visualFocus || closeButton.visualFocus ? 1 : 0

                    Behavior on opacity {
                        enabled: Theme.animationsEnabled
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveFastEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                        }
                    }

                    CoverButton {
                        id: mainButton
                        objectName: "miniMain"
                        anchors.left: parent.left
                        iconName: "open_in_full"
                        tooltipText: I18n.tr("Main window", "mini player button that goes back to the app window")
                        onClicked: window.mainRequested()
                    }

                    CoverButton {
                        id: closeButton
                        objectName: "miniClose"
                        anchors.right: parent.right
                        iconName: "close"
                        tooltipText: I18n.tr("Close", "close button")
                        onClicked: window.closeRequested()
                    }
                }
            }

            Column {
                id: below
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                spacing: Theme.spacingS

                Item {
                    id: names
                    width: parent.width
                    height: nameColumn.height

                    Column {
                        id: nameColumn
                        width: parent.width

                        StyledText {
                            id: titleText
                            objectName: "miniTitle"
                            width: parent.width
                            text: window.track?.title ?? I18n.tr("Nothing playing", "mini player title with an empty queue")
                            font.pixelSize: Theme.fontSizeLarge
                            font.weight: Theme.fontWeightMedium
                            color: Theme.surfaceText
                            horizontalAlignment: Text.AlignHCenter
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                            opacity: titleSlide.fade
                            transform: Translate {
                                x: titleSlide.shift
                            }

                            MouseArea {
                                id: titleHover
                                anchors.fill: parent
                                hoverEnabled: true
                                acceptedButtons: Qt.NoButton
                            }

                            DTooltipHost {
                                text: titleText.truncated ? titleText.text : ""
                                target: titleText
                                hoverArea: titleHover
                            }
                        }

                        StyledText {
                            id: artistText
                            width: parent.width
                            // a space keeps the line's height with nothing playing
                            text: window.track?.artist || " "
                            font.pixelSize: Theme.fontSizeMedium
                            color: Theme.hostTextVariant
                            horizontalAlignment: Text.AlignHCenter
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                            opacity: artistSlide.fade
                            transform: Translate {
                                x: artistSlide.shift
                            }

                            MouseArea {
                                id: artistHover
                                anchors.fill: parent
                                hoverEnabled: true
                                acceptedButtons: Qt.NoButton
                            }

                            DTooltipHost {
                                text: artistText.truncated ? artistText.text : ""
                                target: artistText
                                hoverArea: artistHover
                            }
                        }
                    }

                    TextSlide {
                        id: titleSlide
                        owner: titleText
                        text: titleText.text
                        font: titleText.font
                        color: titleText.color
                        horizontalAlignment: Text.AlignHCenter
                    }

                    TextSlide {
                        id: artistSlide
                        owner: artistText
                        text: artistText.text
                        font: artistText.font
                        color: artistText.color
                        horizontalAlignment: Text.AlignHCenter
                    }
                }

                // media progress runs left to right in either direction, like the seekbar itself
                Item {
                    width: parent.width
                    height: Theme.spacingXL
                    LayoutMirroring.enabled: false
                    LayoutMirroring.childrenInherit: true

                    Time {
                        id: elapsed
                        anchors.left: parent.left
                        text: Format.duration(PlayerService.position)
                    }

                    MediaSeekbar {
                        anchors.left: elapsed.right
                        anchors.right: total.left
                        anchors.leftMargin: Theme.spacingM
                        anchors.rightMargin: Theme.spacingM
                        anchors.verticalCenter: parent.verticalCenter
                        height: parent.height
                        enabled: window.track !== null
                        styled: true
                        waves: false
                        handleHeight: Theme.spacingXL
                        fillColor: Theme.primary
                        trackColor: Theme.secondaryContainer
                    }

                    // the seekbar draws nothing without a length
                    Rectangle {
                        anchors.left: elapsed.right
                        anchors.right: total.left
                        anchors.leftMargin: Theme.spacingM
                        anchors.rightMargin: Theme.spacingM
                        anchors.verticalCenter: parent.verticalCenter
                        visible: window.track === null
                        height: Theme.spacingXS
                        radius: Theme.fullRadius(width, height)
                        color: Theme.surfaceContainerHighest
                    }

                    Time {
                        id: total
                        anchors.right: parent.right
                        text: Format.duration(PlayerService.duration)
                    }
                }

                // the transport reads left to right in either direction
                Row {
                    id: transport
                    // five places: four small ones and play, spread over the width
                    readonly property real gap: (width - Theme.buttonHeightS * 4 - PlayerMetrics.miniPlayWidth) / 4

                    width: parent.width
                    height: Theme.buttonHeightM
                    spacing: gap
                    LayoutMirroring.enabled: false
                    LayoutMirroring.childrenInherit: true

                    Control {
                        id: lyricsButton
                        objectName: "miniLyrics"
                        on: window.panel === "lyrics"
                        iconName: "lyrics"
                        label: I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab")
                        Accessible.role: Accessible.CheckBox
                        Accessible.checked: on
                        onClicked: window.togglePanel("lyrics")
                    }

                    Control {
                        objectName: "miniPrevious"
                        enabled: window.track !== null
                        iconName: "skip_previous"
                        iconSize: Theme.iconSize
                        iconColor: Theme.surfaceText
                        label: I18n.tr("Previous", "Previous")
                        onClicked: PlayerService.previous()
                    }

                    DActionButton {
                        id: play
                        objectName: "miniPlay"
                        anchors.verticalCenter: parent.verticalCenter
                        width: PlayerMetrics.miniPlayWidth
                        height: Theme.buttonHeightM
                        enabled: window.track !== null
                        iconName: PlayerService.playing ? "pause" : "play_arrow"
                        iconSize: Theme.iconSize
                        iconFilled: true
                        iconColor: Theme.onPrimary
                        backgroundColor: Theme.primary
                        radius: pressed ? Theme.cornerRadiusM : PlayerService.playing ? Theme.cornerRadiusL : Theme.fullRadius(width, height)
                        Accessible.name: PlayerService.playing ? I18n.tr("Pause", "Pause") : I18n.tr("Play", "Play")
                        onClicked: PlayerService.toggle()
                    }

                    Control {
                        objectName: "miniNext"
                        enabled: window.track !== null
                        iconName: "skip_next"
                        iconSize: Theme.iconSize
                        iconColor: Theme.surfaceText
                        label: I18n.tr("Next", "Next")
                        onClicked: PlayerService.next()
                    }

                    Control {
                        id: queueButton
                        objectName: "miniQueue"
                        on: window.panel === "queue"
                        iconName: "queue_music"
                        label: I18n.tr("Queue", "Queue")
                        Accessible.role: Accessible.CheckBox
                        Accessible.checked: on
                        onClicked: window.togglePanel("queue")
                    }
                }

                // under previous, play and next: the same five places with the outer two empty
                Row {
                    id: more
                    width: parent.width
                    height: Theme.buttonHeightS
                    spacing: transport.gap
                    LayoutMirroring.enabled: false
                    LayoutMirroring.childrenInherit: true

                    Item {
                        width: Theme.buttonHeightS
                        height: 1
                    }

                    Control {
                        objectName: "miniShuffle"
                        enabled: window.track !== null
                        on: enabled && PlayerService.shuffle
                        iconName: "shuffle"
                        label: I18n.tr("Shuffle", "shuffle a set of tracks")
                        Accessible.role: Accessible.CheckBox
                        Accessible.checked: on
                        onClicked: PlayerService.toggleShuffle()
                    }

                    Item {
                        width: PlayerMetrics.miniPlayWidth
                        height: parent.height

                        FavoriteButton {
                            objectName: "miniFavorite"
                            anchors.centerIn: parent
                            buttonSize: Theme.buttonHeightS
                            iconSize: Theme.iconSizeMedium
                            tooltipSide: "top"
                            enabled: window.track !== null && !pending
                            item: window.track
                        }
                    }

                    Control {
                        id: addButton
                        objectName: "miniAdd"
                        enabled: window.track !== null
                        on: picker.opened
                        iconName: "playlist_add"
                        label: I18n.tr("Add to playlist", "selection bar action")
                        // it would cover the popup
                        tooltipText: picker.opened ? "" : label
                        onClicked: picker.opened ? picker.close() : picker.open()
                    }

                    Item {
                        width: Theme.buttonHeightS
                        height: 1
                    }
                }
            }
        }

        MiniPicker {
            id: picker
            anchors.fill: parent
            button: addButton
            // the room above the button's row
            bottomSpace: Theme.spacingL + more.height + Theme.spacingXS
        }

        DuplicatesDialog {
            z: Theme.zPrompt
        }

        Snackbar {
            z: Theme.zToast
            // above the titles and buttons; the add to playlist popup stands there itself, so then at the window's edge
            bottomInset: DaemonBridge.connected && !picker.opened ? below.height + Theme.spacingS : 0
        }
    }

    FloatingWindowControls {
        id: windowControls
        targetWindow: window
    }
}
