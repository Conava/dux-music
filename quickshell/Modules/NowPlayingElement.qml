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
    // "bar" | "side" | "view": where lyrics and the queue open (Router.runElement)
    property string context: "bar"
    property string size: "s"
    // "plain" | "transport" (Bento's tonal buttons) | "m3e" (Material's standard buttons) | "row" (Bento's device
    // row: volume as a ring, the device as a chip) | "group" (one connected button group, Bento's option row)
    property string look: "plain"
    // in the group look: where this button sits in its run, "start" | "middle" | "end" | "only" (left to right)
    property string groupPosition: "only"
    // in the group look: the width of a wide icon button, which every member takes
    property real groupWidth: buttonSize
    // overrides size's button height (Bento's transport fills the deck's height)
    property real buttonHeight: 0
    // track info: "bar" | "side" | "bento" | "m3e"
    property string textLook: "bar"
    property bool centered: false
    // a lyric line without a synced line shows the title and artist
    property bool lyricFallback: true
    // a lyric line that keeps its place but shows nothing
    property bool lyricBlank: false
    // in a column (a title card): dividers run across, spacers go down
    property bool inColumn: false
    // the transport fills its row, the play button wider (Bento)
    property bool fill: false
    property real weight: 1
    // shuffle and repeat have a background only while on
    property bool plainToggles: false
    // the play button's own size when it isn't the buttons', 0 for theirs
    property real playWidth: 0
    property real playHeight: 0
    // previous / play / next outside a filled row, at their own width
    readonly property bool ownWidth: ["previous", "playPause", "next"].indexOf(elementId) >= 0 && !fills && !grouped
    readonly property TransportButton transport: item as TransportButton

    readonly property var track: PlayerService.current
    readonly property bool transportId: ["shuffle", "previous", "playPause", "next", "repeat"].indexOf(elementId) >= 0
    readonly property real sizeHeight: size === "m" ? Theme.buttonHeightM : Theme.buttonHeightS
    readonly property real buttonSize: buttonHeight > 0 ? buttonHeight : sizeHeight
    // icons grow with a button made taller than its size
    readonly property real iconScale: buttonSize / sizeHeight
    readonly property bool grouped: look === "group"
    readonly property bool groupStart: groupPosition === "start" || groupPosition === "only"
    readonly property bool groupEnd: groupPosition === "end" || groupPosition === "only"
    // the volume is a button showing the level (Bento's ring, M3E's fill); scroll changes it, a click opens the slider
    readonly property Component volumeComponent: UiConfig.m3eStyle || grouped ? volumeLevel : volumeRing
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

    // a group member's corner: the run's outer ends fully round, the rest as the button's own radius
    function corner(item, outer) {
        return grouped && outer ? Theme.fullRadius(item.width, item.height) : item.radius;
    }

    function groupRadius(item, pressed, checked) {
        return pressed ? Theme.cornerRadiusXS : checked ? Theme.fullRadius(item.width, item.height) : Theme.cornerRadiusS;
    }

    // what the zone lays out by: a row's layout reads these, since the element sits in a wrapper
    readonly property bool fills: fill && (sourceComponent === button || sourceComponent === playPause)
    readonly property bool fillsWidth: elementId === "seekbar" || elementId === "lyricLine" || fills || elementId === "spacer" && options.size === "fill"
    // a sliding transport button asks its row for its width, since a Loader overwrites the item's own
    readonly property real preferredWidth: elementId === "lyricLine" ? PlayerMetrics.barInfoWidths[options.width ?? "m"] : fills ? Theme.minimumTouchTargetSize * weight : ownWidth && transport ? transport.baseWidth : -1
    readonly property real minimumWidth: elementId === "seekbar" ? PlayerMetrics.barSeekMinWidth : elementId === "lyricLine" ? 0 : fills ? Math.max(Theme.iconSizeMedium + Theme.spacingXS * 2, transport?.contentMinWidth ?? 0) : -1
    // the zone decides (NowPlayingZone.shows): a cast target only while casting, an album only when there is one
    property bool shown: true
    // the row's width, for the device chip's share of it
    property real rowWidth: 0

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
            return textLook === "bento" || textLook === "side" ? playingFromChip : playingFromText;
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
            return volumeComponent;
        case "device":
            return look === "row" ? deviceChip : device;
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
        readonly property real baseWidth: root.elementId === "playPause" && root.playWidth > 0 ? root.playWidth : Math.max(contentMinWidth, root.grouped ? root.groupWidth : root.look === "transport" && !root.fills ? Math.round(buttonSize * root.weight) : iconSize + horizontalInset * 2)
        // Bento's buttons outside a filled row: round, play wider
        width: baseWidth
        // Qt takes a quick second click as a double-click and sends no clicked for it; skipping fast needs both
        onDoubleClicked: click()
        topLeftRadius: root.corner(transport, root.groupStart)
        bottomLeftRadius: root.corner(transport, root.groupStart)
        topRightRadius: root.corner(transport, root.groupEnd)
        bottomRightRadius: root.corner(transport, root.groupEnd)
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
            // one of the title components below, which share no type
            readonly property var titleText: titleLoader.item
            readonly property real textWidth: titleText?.fullTextWidth ?? titleText?.implicitTextWidth ?? 0
            readonly property real drawnWidth: textWidth + heartSpace

            implicitWidth: titleLoader.implicitWidth + heartSpace
            implicitHeight: titleLoader.implicitHeight

            FavoriteButton {
                id: heart
                x: titleLoader.x + titleLoader.width + Theme.spacingXS
                anchors.verticalCenter: titleLoader.verticalCenter
                visible: titleBox.hasHeart
                kind: "track"
                item: root.track
                buttonSize: root.textLook === "bar" ? Theme.buttonHeightXS : Theme.buttonHeightS
                activeColor: ArtColors.accent
                inactiveColor: ArtColors.textVariant
            }

            Loader {
                id: titleLoader
                x: root.centered && titleBox.hasHeart ? Math.round(Math.min((parent.width - width) / 2, parent.width - width - titleBox.heartSpace)) : 0
                width: titleBox.hasHeart ? Math.min(parent.width - titleBox.heartSpace, titleBox.textWidth) : parent.width
                sourceComponent: {
                    switch (root.textLook) {
                    case "side":
                        return sideTitle;
                    case "bento":
                        return bentoTitle;
                    case "m3e":
                        return m3eTitle;
                    }
                    return barTitle;
                }
            }

            Component {
                id: barTitle
                DScrollingText {
                    id: barText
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
                    opacity: barSlide.fade
                    transform: Translate {
                        x: barSlide.shift
                    }

                    TextSlide {
                        id: barSlide
                        owner: barText
                        text: barText.text
                        font: barText.font
                        color: barText.color
                        horizontalAlignment: barText.horizontalAlignment
                    }
                }
            }

            Component {
                id: sideTitle
                MediaTitle {
                    expressive: root.options.face !== "display"
                    fullPixelSize: Theme.fontSizeXXLarge
                    minimumPixelSize: Theme.fontSizeXLarge
                    text: root.track?.title ?? ""
                    horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
                    active: PlayerService.playing
                }
            }

            Component {
                id: bentoTitle
                MediaTitle {
                    expressive: root.options.face !== "display"
                    text: root.track?.title ?? ""
                    horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
                    active: PlayerService.playing && root.visible
                }
            }

            Component {
                id: m3eTitle
                StyledText {
                    id: m3eText
                    // on one line: a wrapped text's own width depends on the room it is given
                    readonly property real fullTextWidth: oneLine.implicitWidth
                    text: root.track?.title ?? ""
                    color: ArtColors.text
                    font.pixelSize: root.context === "side" ? Theme.fontSizeXLarge : Theme.fontSizeXXLarge
                    font.weight: root.context === "side" ? Theme.fontWeightMedium : Font.Normal
                    elide: Text.ElideRight
                    wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                    maximumLineCount: 2
                    horizontalAlignment: root.centered ? Text.AlignHCenter : Text.AlignLeft
                    opacity: m3eSlide.fade
                    transform: Translate {
                        x: m3eSlide.shift
                    }

                    TextSlide {
                        id: m3eSlide
                        owner: m3eText
                        text: m3eText.text
                        font: m3eText.font
                        color: m3eText.color
                        horizontalAlignment: m3eText.horizontalAlignment
                    }

                    // not TextMetrics: its width can fall a pixel short of the drawn text, which then wraps
                    StyledText {
                        id: oneLine
                        visible: false
                        text: m3eText.text
                        font.pixelSize: m3eText.font.pixelSize
                        font.weight: m3eText.font.weight
                        wrapMode: Text.NoWrap
                        elide: Text.ElideNone
                    }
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
            fontSize: root.textLook === "m3e" && root.elementId === "artists" ? Theme.fontSizeMedium : Theme.fontSizeSmall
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

    // Bento's "Playing from" chip, which toggles the queue
    Component {
        id: playingFromChip
        Item {
            implicitWidth: chipRow.implicitWidth
            implicitHeight: Theme.buttonHeightXS

            Row {
                id: chipRow
                x: root.alignedX(Math.min(implicitWidth, parent.width), parent.width)
                anchors.verticalCenter: parent.verticalCenter
                spacing: Theme.spacingM

                StyledText {
                    id: sourceLabel
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, chipRow.parent.width / 2)
                    text: I18n.tr("Playing from", "now playing: label before where the queue came from")
                    color: ArtColors.textVariant
                    font.pixelSize: Theme.fontSizeMedium
                    wrapMode: Text.NoWrap
                    elide: Text.ElideRight
                }

                DButton {
                    maximumWidth: Math.max(0, chipRow.parent.width - sourceLabel.width - chipRow.spacing)
                    buttonHeight: Theme.buttonHeightXS
                    horizontalPadding: Theme.spacingL
                    text: UiConfig.contextLabel(PlayerService.playContext)
                    backgroundColor: ArtColors.accentSecondaryContainer
                    textColor: ArtColors.onAccentSecondaryContainer
                    tooltipText: I18n.tr("Queue", "the play queue: panel, toggle")
                    Accessible.name: I18n.tr("Playing from", "now playing: label before where the queue came from") + " " + text
                    onClicked: Router.runElement("playingFrom", root.context)
                }
            }
        }
    }

    // Material's overline, which opens the queue like Bento's chip
    Component {
        id: playingFromText
        LinkText {
            linked: root.textLook === "m3e"
            text: UiConfig.contextLabel(PlayerService.playContext)
            Accessible.name: linked ? I18n.tr("Playing from", "now playing: label before where the queue came from") + " " + text : text
            onActivated: Router.runElement("playingFrom", root.context)
            color: ArtColors.textVariant
            font.pixelSize: root.textLook === "m3e" ? Theme.fontSizeMedium : Theme.fontSizeSmall
            font.weight: root.textLook === "m3e" ? Theme.fontWeightMedium : Font.Normal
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
            implicitWidth: root.inColumn ? 0 : root.spacerSize
            implicitHeight: root.inColumn ? root.spacerSize : 0
        }
    }

    Component {
        id: divider
        Item {
            implicitWidth: root.inColumn ? 0 : Theme.dividerWidth + Theme.spacingS * 2
            implicitHeight: root.inColumn ? Theme.dividerWidth + Theme.spacingS * 2 : Theme.iconSize

            Rectangle {
                anchors.centerIn: parent
                width: root.inColumn ? parent.width : Theme.dividerWidth
                height: root.inColumn ? Theme.dividerWidth : parent.height
                color: Theme.outlineMedium
            }
        }
    }

    Component {
        id: favorite
        FavoriteButton {
            id: favoriteButton
            kind: "track"
            item: root.track
            buttonSize: root.buttonSize
            width: root.grouped ? root.groupWidth : buttonSize
            radius: root.grouped ? root.groupRadius(favoriteButton, pressed, favoriteButton.favorite) : Theme.buttonRadius(width, height, buttonSize, pressed, circular)
            topLeftRadius: root.corner(favoriteButton, root.groupStart)
            bottomLeftRadius: root.corner(favoriteButton, root.groupStart)
            topRightRadius: root.corner(favoriteButton, root.groupEnd)
            bottomRightRadius: root.corner(favoriteButton, root.groupEnd)
            backgroundColor: !root.grouped ? "transparent" : favoriteButton.favorite ? ArtColors.accent : ArtColors.accentContainer
            activeColor: root.grouped ? ArtColors.onAccent : ArtColors.accent
            inactiveColor: root.grouped ? ArtColors.onAccentContainer : ArtColors.textVariant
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
            flat: UiConfig.m3eStyle
            expressive: !flat
            thin: root.context !== "view"
        }
    }

    // Bento's volume: a ring showing the level around a button opening the volume panel
    Component {
        id: volumeRing
        DRingGauge {
            id: ring
            width: ringButton.buttonSize + (strokeWidth + trackGap) * 2
            height: width
            value: PlayerService.muted ? 0 : PlayerService.volume / Math.max(0.01, PlayerService.volumeMax)
            startAngle: 135
            spanAngle: 270
            strokeWidth: Theme.outlineWidthFocused + Theme.dividerWidth
            trackGap: Theme.spacingXXS
            ringColor: ArtColors.accent
            trackColor: ArtColors.accentTrack
            animated: ring.visible

            DActionButton {
                id: ringButton
                anchors.centerIn: parent
                buttonSize: Theme.buttonHeightXS
                radius: Theme.fullRadius(width, height)
                iconName: PlayerService.muted || PlayerService.volume === 0 ? "volume_off" : PlayerService.volume < 0.5 ? "volume_down" : "volume_up"
                iconColor: PlayerService.muted ? ArtColors.textVariant : ArtColors.text
                readonly property string volumeName: I18n.tr("Volume", "audio volume: settings section, slider") + ": " + Math.round(PlayerService.volume * 100) + "%"
                tooltipText: panel.visible ? "" : volumeName
                Accessible.name: volumeName
                onClicked: panel.show()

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
                    id: panel
                    anchorItem: ringButton
                }
            }
        }
    }

    // Material's volume: a standard button filling up from the bottom with the level (tonal in a group)
    Component {
        id: volumeLevel
        StyledButton {
            id: levelButton
            readonly property real level: PlayerService.muted ? 0 : PlayerService.volume / Math.max(0.01, PlayerService.volumeMax)
            width: root.grouped ? root.groupWidth : root.buttonSize
            height: root.buttonSize
            radius: root.grouped ? root.groupRadius(levelButton, pressed, false) : Theme.fullRadius(width, height)
            topLeftRadius: root.corner(levelButton, root.groupStart)
            bottomLeftRadius: root.corner(levelButton, root.groupStart)
            topRightRadius: root.corner(levelButton, root.groupEnd)
            bottomRightRadius: root.corner(levelButton, root.groupEnd)
            color: "transparent"
            Accessible.name: I18n.tr("Volume", "audio volume: settings section, slider") + ": " + Math.round(PlayerService.volume * 100) + "%"
            onClicked: levelPanel.show()

            Rectangle {
                anchors.fill: parent
                radius: parent.radius
                topLeftRadius: parent.topLeftRadius
                bottomLeftRadius: parent.bottomLeftRadius
                topRightRadius: parent.topRightRadius
                bottomRightRadius: parent.bottomRightRadius
                color: root.grouped ? ArtColors.accentSecondaryContainer : "transparent"
            }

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
                    topLeftRadius: levelButton.topLeftRadius
                    bottomLeftRadius: levelButton.bottomLeftRadius
                    topRightRadius: levelButton.topRightRadius
                    bottomRightRadius: levelButton.bottomRightRadius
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
                color: levelButton.level > 0.5 ? ArtColors.onAccentContainer : root.grouped ? ArtColors.onAccentSecondaryContainer : ArtColors.textVariant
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

    // Bento's output chip: the device's icon and name
    Component {
        id: deviceChip
        DButton {
            readonly property string deviceName: PlayerService.multiOutput ? I18n.tr("%1 outputs", "playback device chip, %1 is 2 or more").arg(PlayerService.selectedOutputs.length) : PlayerService.castDeviceName || (PlayerService.currentOutput?.name ?? "")
            maximumWidth: Math.round(root.rowWidth * PlayerMetrics.mediaDeviceNameWidthRatio)
            text: deviceName
            iconName: PlayerService.multiOutput ? "speaker_group" : UiConfig.deviceIcon(PlayerService.currentOutput?.kind ?? "default")
            tooltipText: I18n.tr("Playback device", "playback device: settings tab, button, dialog") + ": " + deviceName
            Accessible.name: tooltipText
            buttonHeight: Theme.buttonHeightXS
            backgroundColor: ArtColors.accentSecondaryContainer
            textColor: ArtColors.onAccentSecondaryContainer
            horizontalPadding: Theme.spacingM
            onClicked: Router.devicePickerOpen = true
        }
    }

    Component {
        id: device
        DeviceButton {
            id: deviceButton
            context: root.context
            size: root.size
            buttonSize: root.buttonSize
            widthMode: root.grouped ? "wide" : "default"
            width: root.grouped ? root.groupWidth : iconSize + horizontalInset * 2
            variant: root.grouped ? "tonal" : "standard"
            radius: root.grouped ? root.groupRadius(deviceButton, pressed, checked) : pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : round !== checked ? roundRadius : squareRadius
            topLeftRadius: root.corner(deviceButton, root.groupStart)
            bottomLeftRadius: root.corner(deviceButton, root.groupStart)
            topRightRadius: root.corner(deviceButton, root.groupEnd)
            bottomRightRadius: root.corner(deviceButton, root.groupEnd)
            containerColor: root.grouped && checked ? ArtColors.accent : ArtColors.accentContainer
            contentColor: root.grouped && checked ? ArtColors.onAccent : ArtColors.onAccentContainer
            iconColor: filled ? contentColor : ArtColors.textVariant
        }
    }

    Component {
        id: playPause
        TransportButton {
            id: playButton
            objectName: "playPause"
            readonly property bool bento: root.look === "transport"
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
            iconSize: Math.round((root.size === "m" ? Theme.iconSizeLarge : Theme.iconSize) * root.iconScale)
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
            id: elementButton
            readonly property string id_: root.elementId
            readonly property bool bento: root.look === "transport"
            readonly property bool toggle: id_ === "shuffle" || id_ === "repeat"
            readonly property bool skip: id_ === "previous" || id_ === "next"
            size: root.size
            round: !bento
            buttonSize: root.buttonSize
            iconSize: Math.round(Theme.iconSize * root.iconScale)
            widthMode: root.grouped ? "wide" : "default"
            radius: root.grouped ? root.groupRadius(elementButton, pressed, checked) : bento ? Theme.buttonRadius(width, height, buttonSize, pressed, true) : (pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : round !== checked ? roundRadius : squareRadius)
            variant: (bento && !(root.plainToggles && toggle)) || root.grouped ? "tonal" : "standard"
            // M3 toggles: a Bento mode that is on fills with the accent, off stays tonal; M3E's standard buttons
            // fill with the container when on. Previous and next take the accent container beside the filled play.
            containerColor: root.grouped ? (checked ? ArtColors.accent : ArtColors.accentContainer) : !bento || skip ? ArtColors.accentContainer : checked ? ArtColors.accent : ArtColors.accentSecondaryContainer
            contentColor: root.grouped ? (checked ? ArtColors.onAccent : ArtColors.onAccentContainer) : !bento || skip ? ArtColors.onAccentContainer : checked ? ArtColors.onAccent : ArtColors.onAccentSecondaryContainer
            iconColor: filled ? contentColor : ArtColors.textVariant
            iconFilled: bento && root.transportId || root.grouped && checked
            iconName: {
                switch (id_) {
                case "repeat":
                    return PlayerService.repeat === "one" ? "repeat_one" : "repeat";
                case "dock":
                    return Router.dockMode === "side" ? "bottom_panel_open" : "right_panel_open";
                case "sidePanel":
                    return (I18n.isRtl ? "left_panel_" : "right_panel_") + (Router.panel !== "" ? "close" : "open");
                }
                return UiConfig.elementIcon(id_);
            }
            checkable: ["shuffle", "repeat", "lyrics", "queue", "sleep", "speed", "sidePanel"].indexOf(id_) >= 0
            checked: {
                switch (id_) {
                case "shuffle":
                    return PlayerService.shuffle;
                case "repeat":
                    return PlayerService.repeat !== "off";
                case "sidePanel":
                    return Router.panel !== "";
                case "lyrics":
                case "queue":
                    return root.context === "bar" ? Router.panel === id_ : root.context === "side" ? Router.sideTab === id_ : Router.viewPane === id_;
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
                case "dock":
                    return Router.dockMode === "side" ? I18n.tr("Move to bottom bar", "button moving now playing out of the sidebar") : I18n.tr("Move to sidebar", "button moving now playing from the bottom bar into the sidebar");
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
