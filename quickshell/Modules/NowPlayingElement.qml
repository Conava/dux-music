pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format

// One element of a now-playing surface by type (UiConfig.elementLabel lists them), in the look of the shell's
// media chromes. Colors come from ArtColors. Track info elements sit in a NowPlayingZone's text stack.
Loader {
    id: root

    required property string elementId
    property var options: ({})
    // "bar" | "view": where lyrics and the queue open (Router.runElement)
    property string context: "bar"
    property string size: "s"
    // track info: "bar" | "header" (the full view's "Playing from" link)
    property string textLook: "bar"
    property bool centered: false
    // a lyric line without a synced line shows the title and artist
    property bool lyricFallback: true
    // a lyric line that keeps its place but shows nothing
    property bool lyricBlank: false
    // the play button's own size when it isn't the buttons', 0 for theirs
    property real playWidth: 0
    property real playHeight: 0
    // previous / play / next at their own width
    readonly property bool ownWidth: ["previous", "playPause", "next"].indexOf(elementId) >= 0
    readonly property TransportButton transport: item as TransportButton

    readonly property var track: PlayerService.current
    readonly property real buttonSize: size === "m" ? Theme.buttonHeightM : Theme.buttonHeightS
    readonly property real spacerSize: {
        switch (options.size ?? "m") {
        case "s":
            return Theme.spacingS;
        case "l":
            return Theme.spacingXL;
        }
        return Theme.spacingL;
    }

    function alignedX(itemWidth, total) {
        if (centered)
            return (total - itemWidth) / 2;
        return LayoutMirroring.enabled ? total - itemWidth : 0;
    }

    // what the zone lays out by: a row's layout reads these, since the element sits in a wrapper
    readonly property bool fillsWidth: elementId === "seekbar" || elementId === "lyricLine" || elementId === "spacer" && options.size === "fill"
    // a sliding transport button asks its row for its width, since a Loader overwrites the item's own
    readonly property real preferredWidth: elementId === "lyricLine" ? PlayerMetrics.barInfoWidths[options.width ?? "m"] : ownWidth && transport ? transport.baseWidth : -1
    readonly property real minimumWidth: elementId === "seekbar" ? PlayerMetrics.barSeekMinWidth : elementId === "lyricLine" ? 0 : -1
    // the zone decides (NowPlayingZone.shows): a cast target only while casting, an album only when there is one
    property bool shown: true

    visible: shown

    sourceComponent: {
        switch (elementId) {
        case "cover":
            return cover;
        case "title":
            return title;
        case "artists":
        case "album":
            return subtitle;
        case "text":
            return templateText;
        case "lyricLine":
            return lyricLine;
        case "libraryBadge":
            return badge;
        case "playingFrom":
            return playingFrom;
        case "castTarget":
            return castTarget;
        case "spacer":
            return spacer;
        case "divider":
            return divider;
        case "favorite":
            return favorite;
        case "rating":
            return rating;
        case "elapsed":
        case "duration":
            return time;
        case "seekbar":
            return seekbar;
        case "volume":
            return volume;
        case "device":
            return device;
        case "playPause":
            return playPause;
        }
        return button;
    }

    component TransportButton: DIconButton {
        id: transport
        // a play button with its label sets these: the content's width, which the button never goes below
        property real contentWidth: iconSize
        property bool labelled: false
        readonly property real contentMinWidth: labelled ? contentWidth + horizontalInset * 2 : 0
        readonly property real baseWidth: root.elementId === "playPause" && root.playWidth > 0 ? root.playWidth : Math.max(contentMinWidth, iconSize + horizontalInset * 2)
        width: baseWidth
        // Qt takes a quick second click as a double-click and sends no clicked for it; skipping fast needs both
        onDoubleClicked: click()
    }

    // both play button labels stay laid out and trade opacity, so the width never changes
    component StateText: StyledText {
        required property bool shownWhen
        width: parent.width
        horizontalAlignment: Text.AlignHCenter
        font.weight: Theme.fontWeightMedium
        wrapMode: Text.NoWrap
        opacity: shownWhen ? 1 : 0

        Behavior on opacity {
            enabled: Theme.animationsEnabled
            DC.DAnim {
                duration: Theme.expressiveDurations.expressiveFastEffects
                easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
            }
        }
    }

    // a small cover outside the full view's cover zone; in the bar and side panel it opens the full view
    Component {
        id: cover
        Item {
            implicitWidth: PlayerMetrics.barArtSize
            implicitHeight: PlayerMetrics.barArtSize

            StyledButton {
                x: root.alignedX(width, parent.width)
                width: PlayerMetrics.barArtSize
                height: width
                radius: Theme.cornerRadiusM
                color: "transparent"
                enabled: root.context !== "view"
                Accessible.name: I18n.tr("Open now playing", "now playing bar button")
                onClicked: Router.openNowPlaying("")

                AlbumArt {
                    anchors.fill: parent
                    item: root.track
                    handoff: true
                }
            }
        }
    }

    Component {
        id: title
        Item {
            id: titleBox

            // the track's heart sits right after the text, wherever that ends
            readonly property bool hasHeart: root.options.favorite === true
            readonly property real heartSpace: hasHeart ? heart.width + Theme.spacingXS : 0
            readonly property real textWidth: titleText.implicitTextWidth
            readonly property real drawnWidth: textWidth + heartSpace

            implicitWidth: titleText.implicitWidth + heartSpace
            implicitHeight: titleText.implicitHeight

            FavoriteButton {
                id: heart
                x: titleText.x + titleText.width + Theme.spacingXS
                anchors.verticalCenter: titleText.verticalCenter
                visible: titleBox.hasHeart
                kind: "track"
                item: root.track
                buttonSize: Theme.buttonHeightXS
                activeColor: ArtColors.accent
                inactiveColor: ArtColors.textVariant
            }

            DScrollingText {
                id: titleText
                x: root.centered && titleBox.hasHeart ? Math.round(Math.min((parent.width - width) / 2, parent.width - width - titleBox.heartSpace)) : 0
                width: titleBox.hasHeart ? Math.min(parent.width - titleBox.heartSpace, titleBox.textWidth) : parent.width
                text: root.track?.title ?? ""
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: ArtColors.text
                horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
                active: PlayerService.playing
                fadeEdges: true
                loop: true
                pxPerMs: PlayerMetrics.mediaTextScrollSpeed / 1000
                stepInterval: PlayerMetrics.mediaTextScrollStep
                opacity: titleSlide.fade
                transform: Translate {
                    x: titleSlide.shift
                }

                TextSlide {
                    id: titleSlide
                    owner: titleText
                    text: titleText.text
                    font: titleText.font
                    color: titleText.color
                    horizontalAlignment: titleText.horizontalAlignment
                }
            }
        }
    }

    Component {
        id: subtitle
        MediaSubtitle {
            track: root.track
            line: root.elementId
            centered: root.centered
            fontSize: Theme.fontSizeSmall
        }
    }

    Component {
        id: badge
        Item {
            implicitWidth: libraryBadge.implicitWidth
            implicitHeight: libraryBadge.implicitHeight

            LibraryBadge {
                id: libraryBadge
                x: root.alignedX(width, parent.width)
                libraryId: root.track?.library ?? ""
                maximumWidth: parent.width
            }
        }
    }

    // the queue's source; in the full view's header a link that opens the queue
    Component {
        id: playingFrom
        LinkText {
            linked: root.textLook === "header"
            text: UiConfig.contextLabel(PlayerService.playContext)
            Accessible.name: linked ? I18n.tr("Playing from", "now playing: label before where the queue came from") + " " + text : text
            onActivated: Router.runElement("playingFrom", root.context)
            color: ArtColors.textVariant
            font.pixelSize: root.textLook === "header" ? Theme.fontSizeMedium : Theme.fontSizeSmall
            font.weight: root.textLook === "header" ? Theme.fontWeightMedium : Font.Normal
            horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
        }
    }

    Component {
        id: templateText
        StyledText {
            text: UiConfig.templateText(root.options.template ?? "", root.track, true)
            font.pixelSize: Theme.fontSizeSmall
            color: ArtColors.textVariant
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
        }
    }

    Component {
        id: lyricLine
        BarLyricLine {
            sweep: root.options.smooth === true
            centered: root.centered
            fallback: root.lyricFallback
            blank: root.lyricBlank
        }
    }

    Component {
        id: castTarget
        StyledText {
            text: I18n.tr("Playing on %1", "playback device button tooltip").arg(PlayerService.castDeviceName)
            font.pixelSize: Theme.fontSizeSmall
            color: ArtColors.accent
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
        }
    }

    Component {
        id: spacer
        Item {
            implicitWidth: root.spacerSize
        }
    }

    Component {
        id: divider
        Item {
            implicitWidth: Theme.dividerWidth + Theme.spacingS * 2
            implicitHeight: Theme.iconSize

            Rectangle {
                anchors.centerIn: parent
                width: Theme.dividerWidth
                height: parent.height
                color: Theme.outlineMedium
            }
        }
    }

    Component {
        id: favorite
        FavoriteButton {
            kind: "track"
            item: root.track
            buttonSize: root.buttonSize
            width: buttonSize
            radius: Theme.buttonRadius(width, height, buttonSize, pressed, circular)
            backgroundColor: "transparent"
            activeColor: ArtColors.accent
            inactiveColor: ArtColors.textVariant
        }
    }

    Component {
        id: rating
        RatingStars {
            kind: "track"
            item: root.track
            starColor: ArtColors.accent
        }
    }

    Component {
        id: time
        NumericText {
            id: timeText
            text: Format.duration(root.elementId === "elapsed" ? PlayerService.position : PlayerService.duration)
            reserveText: Format.duration(PlayerService.duration).replace(/\d/g, "8")
            width: Math.ceil(reservedWidth)
            isMonospace: false
            font.pixelSize: Theme.fontSizeSmall
            font.weight: Theme.fontWeightMedium
            color: ArtColors.textVariant
            horizontalAlignment: root.elementId === "elapsed" ? Text.AlignLeft : Text.AlignRight

            PositionHold {
                active: root.elementId === "elapsed" && timeText.visible && timeText.Window.visibility !== Window.Minimized
            }
        }
    }

    Component {
        id: seekbar
        MediaSeekbar {
            flat: true
            thin: root.context !== "view"
        }
    }

    // the volume: a standard button filling up from the bottom with the level; scroll changes it, a click opens the slider
    Component {
        id: volume
        StyledButton {
            id: levelButton
            readonly property real level: PlayerService.muted ? 0 : PlayerService.volume / Math.max(0.01, PlayerService.volumeMax)
            width: root.buttonSize
            height: root.buttonSize
            radius: Theme.fullRadius(width, height)
            color: "transparent"
            Accessible.name: I18n.tr("Volume", "audio volume: settings section, slider") + ": " + Math.round(PlayerService.volume * 100) + "%"
            onClicked: levelPanel.show()

            // the level: the same circle, cut off at its height
            Item {
                anchors.bottom: parent.bottom
                width: parent.width
                height: parent.height * levelButton.level
                clip: true

                Behavior on height {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.shortDuration
                    }
                }

                Rectangle {
                    anchors.bottom: parent.bottom
                    width: levelButton.width
                    height: levelButton.height
                    radius: levelButton.radius
                    color: ArtColors.accentContainer
                }
            }

            StateLayer {
                control: levelButton
                stateColor: ArtColors.onAccentContainer
            }

            DIcon {
                anchors.centerIn: parent
                name: PlayerService.muted || PlayerService.volume === 0 ? "volume_off" : PlayerService.volume < 0.5 ? "volume_down" : "volume_up"
                size: Theme.iconSize
                color: levelButton.level > 0.5 ? ArtColors.onAccentContainer : ArtColors.textVariant
            }

            MouseArea {
                anchors.fill: parent
                acceptedButtons: Qt.NoButton
                onWheel: wheel => {
                    if (wheel.angleDelta.y === 0)
                        return;
                    wheel.accepted = true;
                    PlayerService.setVolume(PlayerService.volume + (wheel.angleDelta.y > 0 ? 0.05 : -0.05));
                }
            }

            VolumePanel {
                id: levelPanel
                anchorItem: levelButton
            }
        }
    }

    Component {
        id: device
        DeviceButton {
            context: root.context
            size: root.size
            buttonSize: root.buttonSize
            width: iconSize + horizontalInset * 2
            radius: pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : round !== checked ? roundRadius : squareRadius
            containerColor: ArtColors.accentContainer
            contentColor: ArtColors.onAccentContainer
            iconColor: filled ? contentColor : ArtColors.textVariant
        }
    }

    Component {
        id: playPause
        TransportButton {
            id: playButton
            objectName: "playPause"
            readonly property bool withLabel: root.options.label === true
            readonly property real labelSize: buttonSize >= Theme.buttonHeightM ? Theme.fontSizeLarge : Theme.fontSizeMedium
            // the wider of the two labels, so the button keeps its width on play and pause
            readonly property real labelWidth: withLabel ? Math.max(playMeasure.implicitWidth, pauseMeasure.implicitWidth) : 0
            labelled: withLabel
            contentWidth: iconSize + labelRow.spacing + labelWidth
            size: root.size
            widthMode: "wide"
            variant: "filled"
            round: false
            buttonSize: root.playHeight > 0 ? root.playHeight : root.buttonSize
            // a pill while paused, a rounded square while playing
            checkable: true
            checked: PlayerService.playing
            radius: pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : checked ? squareRadius : roundRadius
            // the one filled button of the transport, in every style
            containerColor: ArtColors.accent
            contentColor: ArtColors.onAccent
            // a stream still being looked up shows the loading indicator instead of a position that stands still
            iconName: PlayerService.loading || withLabel ? "" : PlayerService.playing ? "pause" : "play_arrow"
            iconFilled: true
            iconSize: root.size === "m" ? Theme.iconSizeLarge : Theme.iconSize
            enabled: PlayerService.current !== null
            Accessible.name: PlayerService.loading ? I18n.tr("Loading", "something still waiting for data: the play button, a list") : PlayerService.playing ? I18n.tr("Pause", "transport button") : I18n.tr("Play", "button that starts playback")
            tooltipText: Accessible.name
            onClicked: PlayerService.toggle()

            StyledText {
                id: playMeasure
                visible: false
                text: I18n.tr("Play", "button that starts playback")
                font.pixelSize: playButton.labelSize
                font.weight: Theme.fontWeightMedium
                wrapMode: Text.NoWrap
            }

            StyledText {
                id: pauseMeasure
                visible: false
                text: I18n.tr("Pause", "transport button")
                font.pixelSize: playButton.labelSize
                font.weight: Theme.fontWeightMedium
                wrapMode: Text.NoWrap
            }

            DLoadingIndicator {
                anchors.centerIn: parent
                visible: PlayerService.loading && !playButton.withLabel
                size: parent.iconSize
                color: parent.contentColor
            }

            Row {
                id: labelRow
                anchors.centerIn: parent
                spacing: Theme.spacingS
                visible: playButton.withLabel
                Item {
                    width: playButton.iconSize
                    height: playButton.iconSize
                    anchors.verticalCenter: parent.verticalCenter
                    DIcon {
                        visible: !PlayerService.loading
                        name: PlayerService.playing ? "pause" : "play_arrow"
                        size: playButton.iconSize
                        filled: true
                        color: playButton.enabled ? playButton.contentColor : Theme.onSurface_38
                    }
                    DLoadingIndicator {
                        anchors.centerIn: parent
                        visible: PlayerService.loading
                        size: playButton.iconSize
                        color: playButton.contentColor
                    }
                }
                Item {
                    width: playButton.labelWidth
                    height: playPlain.implicitHeight
                    anchors.verticalCenter: parent.verticalCenter

                    StateText {
                        id: playPlain
                        shownWhen: !PlayerService.playing
                        font.pixelSize: playButton.labelSize
                        color: playButton.enabled ? playButton.contentColor : Theme.onSurface_38
                        text: I18n.tr("Play", "button that starts playback")
                    }

                    StateText {
                        shownWhen: PlayerService.playing
                        font.pixelSize: playButton.labelSize
                        color: playButton.enabled ? playButton.contentColor : Theme.onSurface_38
                        text: I18n.tr("Pause", "transport button")
                    }
                }
            }
        }
    }

    Component {
        id: button
        TransportButton {
            readonly property string id_: root.elementId
            size: root.size
            buttonSize: root.buttonSize
            iconSize: Theme.iconSize
            radius: pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : round !== checked ? roundRadius : squareRadius
            // M3 toggles: standard buttons that fill with the container when on
            containerColor: ArtColors.accentContainer
            contentColor: ArtColors.onAccentContainer
            iconColor: filled ? contentColor : ArtColors.textVariant
            iconFilled: false
            iconName: {
                switch (id_) {
                case "repeat":
                    return PlayerService.repeat === "one" ? "repeat_one" : "repeat";
                }
                return UiConfig.elementIcon(id_);
            }
            checkable: ["shuffle", "repeat", "lyrics", "queue", "sleep", "speed"].indexOf(id_) >= 0
            checked: {
                switch (id_) {
                case "shuffle":
                    return PlayerService.shuffle;
                case "repeat":
                    return PlayerService.repeat !== "off";
                case "lyrics":
                case "queue":
                    return root.context === "bar" ? Router.panel === id_ : Router.shownViewPanes.indexOf(id_) >= 0;
                case "sleep":
                    return PlayerService.sleepMode !== "off";
                case "speed":
                    return PlayerService.effectiveSpeed !== 1;
                }
                return false;
            }
            enabled: {
                switch (id_) {
                case "previous":
                case "next":
                case "addToPlaylist":
                case "goToArtist":
                case "details":
                    return root.track !== null && root.track.pending !== true;
                case "goToAlbum":
                    return (root.track?.albumId ?? "") !== "";
                }
                return true;
            }
            Accessible.name: {
                switch (id_) {
                case "repeat":
                    return Phrases.repeatState(PlayerService.repeat);
                }
                return UiConfig.elementLabel(id_);
            }
            tooltipText: {
                if (id_ === "sleep" && PlayerService.sleepMode === "minutes")
                    return I18n.tr("Sleep in %1", "sleep timer button tooltip, %1 is the remaining time").arg(Format.duration(PlayerService.sleepRemaining));
                if (id_ === "sleep" && PlayerService.sleepMode === "afterEntry")
                    return I18n.tr("Stops after %1", "sleep timer status, %1 is a track title").arg(PlayerService.queueItem(PlayerService.sleepEntry)?.title ?? "");
                if (id_ === "sleep" && PlayerService.sleepMode === "endOfTrack")
                    return I18n.tr("Sleep after this track", "sleep timer button tooltip");
                if (id_ === "speed")
                    return I18n.tr("Playback speed %1×", "speed button tooltip").arg(PlayerService.effectiveSpeed);
                return Accessible.name;
            }
            onClicked: Router.runElement(id_, root.context)
        }
    }
}
