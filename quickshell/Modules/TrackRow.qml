pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// One track. Click plays; Ctrl/Shift-click or Select in its menus starts a selection, and then the leading cell is a
// checkbox; dragging the art moves the track (or the selection) onto the queue or a playlist; in a playlist's own
// order the number is a grip that moves the row within the list. The Menu key opens the ⋮ menu.
DListItem {
    id: root

    required property var track
    property int number: track?.number ?? 0
    // a position in a ranking, shown before the art; 0 shows none
    property int rank: 0
    // the number is a list position, drawn like the other facts
    property bool plainRank: false
    // a row of a Home shelf: the hover buttons draw over the row's count instead of taking width, the length and the
    // library badge go before the title shrinks below shelfRowTitleMin, and the artist keeps its width before the album
    property bool shelfRow: false
    // the shelf it is on, which what is done with it counts for
    property string shelfId: ""
    property bool showArt: false
    // the wide layout: info lines become columns under a sortable header
    property bool columns: false
    // in columns: what every row keeps for the library badge, and whether for the mark of a server track
    property real libraryWidth: 0
    property bool reservesMark: false
    property bool compact: false
    property var lines: ["artist", "album"]
    // what the list is sorted by; without columns its value goes on the title line and out of the subtitle
    property string sortKey: ""
    // the wide layout's columns, widths and title share, worked out once by the list
    property var columnSpecs: []
    property real titleWeight: PlayerMetrics.titleColumnWeight
    property real timeWidth: PlayerMetrics.columnTimeWidth
    property bool selecting: false
    property bool selected: false
    // tracks a drag or the menu acts on; the selection when this row is part of it. A row bound by index sees its
    // item go null before the view removes it.
    property var actionTracks: track ? [track] : []
    property string playlistId: ""
    property var playlistIndexes: []
    // the playlist's own order: the number moves the row
    property bool reorderable: false
    // this row is the one being dragged
    property bool reordering: false
    property bool canMoveUp: true
    property bool canMoveDown: true
    // the list can select: the menus offer Select
    property bool selectable: false

    // the number is the grip while nothing is selected
    readonly property bool gripped: reorderable && !selecting
    readonly property bool isCurrent: track !== null && PlayerService.currentKey === PlayerService.key(track)
    readonly property bool hovering: root.hovered || leadHover.hovered || rowEnd.pointerInside || menu.opened
    // the end of the row shows duration and library
    readonly property var infoLines: lines.filter(l => l !== "duration" && l !== "library" && (columns || l !== sortKey))
    readonly property string sortText: columns ? "" : UiConfig.sortValue(track ?? {}, sortKey)
    // the end of the info line says why the app suggests the track
    property bool explained: false
    readonly property string reason: explained ? Phrases.suggestionReason(track?.suggestion) : ""
    readonly property string info: Phrases.joinAll([UiConfig.infoText(track ?? {}, infoLines), reason])
    // why it can't play right now; the row stays, greyed, and the queue passes over it
    readonly property string unavailable: PlayerService.unavailableReason(track)
    // still listed and playable by a click, but nothing plays it by itself
    readonly property bool blocked: BlockService.songBlocked(track)
    readonly property string subtitle: unavailable !== "" ? unavailable : info
    // the subtitle as artist links plus the other facts
    readonly property bool artistLinks: !compact && !columns && unavailable === "" && infoLines.indexOf("artist") >= 0 && (track?.artists?.length ?? 0) > 0
    readonly property string otherInfo: Phrases.joinAll([UiConfig.infoText(track ?? {}, infoLines.filter(l => l !== "artist")), reason])
    property int pressModifiers: Qt.NoModifier
    // what the row holds besides the title, the length and the badge, in the widths the layout gives them
    readonly property real fixedWidth: Theme.spacingL + Theme.spacingS + Theme.spacingM * (columnSpecs.length + 2) + (rank > 0 ? PlayerMetrics.columnNumberWidth + Theme.spacingM : 0) + PlayerMetrics.rowArtSize + columnSpecs.reduce((w, c) => w + (c.width ?? 0), 0) + (Theme.buttonHeightXS + Theme.spacingS) * 2
    readonly property bool manyLibraries: CatalogService.manyLibraries
    readonly property TextMetrics badgeText: TextMetrics {
        font.pixelSize: Theme.fontSizeSmall
        font.weight: Theme.fontWeightMedium
        text: PlayerService.libraryName(root.track?.library ?? "")
    }
    readonly property real badgeWidth: manyLibraries ? Math.min(PlayerMetrics.columnLibraryWidth, badgeText.advanceWidth + Theme.spacingM * 2) + Theme.spacingS : 0
    readonly property real lengthWidth: timeWidth + Theme.spacingM
    readonly property var droppedSlots: {
        if (!shelfRow)
            return [];
        // the title keeps half the row, and never less than its minimum
        const room = width - fixedWidth - Math.max(PlayerMetrics.shelfRowTitleMin, width / 2);
        if (room >= badgeWidth + lengthWidth)
            return [];
        return room >= badgeWidth ? ["duration"] : ["duration", "library"];
    }

    signal activated
    // modifiers: Qt.ControlModifier toggles, Qt.ShiftModifier extends, Qt.NoModifier toggles from the checkbox
    signal selectRequested(int modifiers)
    // Select in a menu: the list starts selecting with this row
    signal selectModeRequested
    signal reorderStarted(point position)
    signal reorderMoved(point position)
    signal reorderFinished
    signal reorderCanceled
    // one row up (-1) or down (1)
    signal moveRequested(int delta)

    implicitHeight: compact || subtitle === "" || (columns && unavailable === "") ? PlayerMetrics.listRowHeight : PlayerMetrics.listRowTwoLineHeight
    surfaceColor: PlayerMetrics.listRowColor
    isSelected: selected
    // stays highlighted while its menu is open
    isHovered: hovered || menu.opened
    pressCancelled: dragHandler.active || gripDrag.active
    Accessible.name: Phrases.named(track?.title ?? "", track?.artist ?? "")
    Accessible.description: blocked ? I18n.tr("Blocked", "state of a blocked song") : ""
    onClicked: {
        if (pressModifiers & (Qt.ControlModifier | Qt.ShiftModifier)) {
            selectRequested(pressModifiers & (Qt.ControlModifier | Qt.ShiftModifier));
            return;
        }
        if (selecting) {
            selectRequested(Qt.ControlModifier);
            return;
        }
        activated();
    }
    onContextMenuRequested: (x, y) => menu.open(root, x, y)
    // the keys that move the row stay the row's, whatever a shortcut has them for
    Keys.onShortcutOverride: event => event.accepted = reorderable && (event.modifiers & Qt.ControlModifier) !== 0 && (event.key === Qt.Key_Up || event.key === Qt.Key_Down)
    Keys.onPressed: event => {
        if (reorderable && event.modifiers & Qt.ControlModifier && (event.key === Qt.Key_Up || event.key === Qt.Key_Down)) {
            const delta = event.key === Qt.Key_Up ? -1 : 1;
            if (delta < 0 ? canMoveUp : canMoveDown)
                moveRequested(delta);
            event.accepted = true;
            return;
        }
        if (event.key !== Qt.Key_Menu)
            return;
        menu.open(rowEnd.moreButton ?? root);
        event.accepted = true;
    }

    TapHandler {
        acceptedButtons: Qt.LeftButton
        onPressedChanged: {
            if (pressed)
                root.pressModifiers = point.modifiers;
        }
    }

    TrackMenu {
        id: menu
        tracks: root.actionTracks
        shelfId: root.shelfId
        live: rowEnd.built
        playlistId: root.playlistId
        playlistIndexes: root.playlistIndexes
        selectable: root.selectable && !root.selecting
        onSelectRequested: root.selectModeRequested()
    }

    // Where a drag of the number (or art) and of the title starts. An item with a drag handler keeps the press from the
    // row under it, and the click is lost; behind the row the press reaches both.
    Item {
        id: leadGrab
        z: -1
        x: rowLayout.x + lead.x
        y: rowLayout.y + lead.y
        width: lead.width
        height: lead.height
    }

    Item {
        id: titleGrab
        z: -1
        x: rowLayout.x + titleColumn.x
        y: rowLayout.y + titleColumn.y
        width: titleColumn.width
        height: titleColumn.height
    }

    RowLayout {
        id: rowLayout
        anchors.fill: parent
        opacity: root.unavailable !== "" || root.blocked ? Theme.disabledOpacity : 1
        anchors.leftMargin: Theme.spacingL
        anchors.rightMargin: Theme.spacingS
        spacing: Theme.spacingM

        StyledText {
            visible: root.rank > 0
            Layout.preferredWidth: PlayerMetrics.columnNumberWidth
            Layout.alignment: Qt.AlignVCenter
            text: root.rank
            font.pixelSize: root.plainRank ? Theme.fontSizeMedium : Theme.fontSizeLarge
            font.weight: root.plainRank ? Theme.fontWeightMedium : Theme.fontWeightBold
            color: root.isCurrent ? Theme.primary : root.supportingContentColor
            horizontalAlignment: Text.AlignHCenter
            Accessible.ignored: true
        }

        Item {
            id: lead
            objectName: "rowLead"
            Layout.preferredWidth: root.showArt && !root.compact ? PlayerMetrics.rowArtSize : PlayerMetrics.columnNumberWidth
            Layout.preferredHeight: root.compact ? Theme.iconSize : PlayerMetrics.rowArtSize
            Layout.alignment: Qt.AlignVCenter

            readonly property bool checkbox: root.selecting
            // the number gives way to the grip icon while the pointer or the keys are on the row
            readonly property bool grip: root.gripped && (root.hovering || root.reordering || root.visualFocus)
            readonly property bool art: root.showArt && !root.compact
            // a click would play the row
            readonly property bool playable: !root.gripped && !checkbox && !root.isCurrent && root.unavailable === ""
            readonly property bool pointed: (root.hovering || root.visualFocus) && !Router.dragged

            Accessible.ignored: !root.gripped
            Accessible.role: Accessible.Grip
            Accessible.name: root.track?.title ?? ""
            Accessible.description: I18n.tr("Drag to reorder", "track number, the grip of a playlist's own order")
            Accessible.onIncreaseAction: {
                if (root.canMoveDown)
                    root.moveRequested(1);
            }
            Accessible.onDecreaseAction: {
                if (root.canMoveUp)
                    root.moveRequested(-1);
            }

            HoverHandler {
                id: leadHover
                cursorShape: root.gripped ? (root.reordering ? Qt.ClosedHandCursor : Qt.OpenHandCursor) : Qt.PointingHandCursor
            }

            DTooltipHost {
                text: root.gripped && !root.reordering ? I18n.tr("Drag to reorder", "track number, the grip of a playlist's own order") : null
                target: lead
                hoverArea: gripHover
            }

            MouseArea {
                id: gripHover
                anchors.fill: parent
                hoverEnabled: true
                acceptedButtons: Qt.NoButton
                // unset: the default arrow would cover the hand of the handler above
                cursorShape: undefined
            }

            // a click on a checkbox toggles it; outside a selection the number is part of the row
            TapHandler {
                enabled: root.selecting
                onTapped: root.selectRequested(Qt.NoModifier)
            }

            DragHandler {
                id: gripDrag
                parent: leadGrab
                enabled: root.gripped
                target: null
                xAxis.enabled: false
                onGrabChanged: (transition, point) => {
                    const list = (root.listView as ListView)?.contentItem ?? root;
                    switch (transition) {
                    case PointerDevice.GrabExclusive:
                        root.forceActiveFocus(Qt.MouseFocusReason);
                        root.reorderStarted(list.mapFromItem(null, point.scenePressPosition.x, point.scenePressPosition.y));
                        root.reorderMoved(list.mapFromItem(null, point.scenePosition.x, point.scenePosition.y));
                        return;
                    case PointerDevice.UngrabExclusive:
                        if (root.reordering)
                            root.reorderFinished();
                        return;
                    case PointerDevice.CancelGrabExclusive:
                        root.reorderCanceled();
                        return;
                    }
                }
                onCentroidChanged: {
                    if (!active || !root.reordering)
                        return;
                    root.reorderMoved(((root.listView as ListView)?.contentItem ?? root).mapFromItem(null, centroid.scenePosition.x, centroid.scenePosition.y));
                }
            }

            DragHandler {
                id: dragHandler
                // in a playlist's own order the number reorders, so the title takes over the drag-out
                parent: root.gripped ? titleGrab : leadGrab
                target: null
                onActiveChanged: {
                    if (active) {
                        Router.dragTracks = root.actionTracks;
                        Router.dragSource = root.playlistId;
                        Router.dragShelf = root.shelfId;
                        ghost.active = true;
                        Router.dragged = ghost.item as Item;
                        return;
                    }
                    Router.dragged = null;
                    (ghost.item as Rectangle)?.Drag.drop();
                    ghost.active = false;
                }
            }

            Loader {
                anchors.fill: parent
                active: lead.art
                visible: !lead.checkbox

                sourceComponent: AlbumArt {
                    item: root.track
                    radius: Theme.cornerRadiusS
                }
            }

            StyledText {
                anchors.centerIn: parent
                visible: !root.showArt && !root.isCurrent && !lead.checkbox && !lead.grip
                text: root.number > 0 ? root.number : ""
                font.pixelSize: Theme.fontSizeMedium
                color: root.supportingContentColor
                opacity: 1 - ((playHint.item as Item)?.opacity ?? 0)
            }

            // built only while the row is pointed at, and until it has faded out
            Loader {
                id: playHint
                // set by the icon: reading its opacity in `active` would be a binding loop
                property bool fading: false
                anchors.fill: parent
                active: lead.playable && (lead.pointed || fading)
                onActiveChanged: if (!active)
                    fading = false

                sourceComponent: Item {
                    objectName: "rowPlay"
                    // Ctrl or Shift make the click select; known from the pointer's last event only
                    readonly property bool shown: lead.pointed && !(rowPointer.point.modifiers & (Qt.ControlModifier | Qt.ShiftModifier))

                    // waits for the Loader to have the item, so the first showing fades too
                    opacity: playHint.item && shown ? 1 : 0
                    visible: opacity > 0
                    onOpacityChanged: playHint.fading = opacity > 0

                    Behavior on opacity {
                        enabled: Theme.animationsEnabled

                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveFastEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                        }
                    }

                    HoverHandler {
                        id: rowPointer
                        parent: root
                    }

                    Rectangle {
                        anchors.fill: parent
                        visible: lead.art
                        radius: Theme.cornerRadiusS
                        color: Theme.withAlpha(Theme.scrimColor, Theme.scrimAlpha)
                    }

                    DIcon {
                        // light in both modes, as it sits on the dark scrim
                        readonly property color onScrim: Theme.isLightMode ? Theme.surface : Theme.surfaceText

                        anchors.centerIn: parent
                        name: "play_arrow"
                        filled: true
                        size: Theme.iconSize
                        color: lead.art ? onScrim : root.supportingContentColor
                        Accessible.ignored: true
                    }
                }
            }

            Loader {
                anchors.centerIn: parent
                active: root.isCurrent && !lead.checkbox && !lead.grip && !(root.showArt && !root.compact)

                sourceComponent: DPlayingBars {
                    size: Theme.iconSize
                    color: PlayerService.playing ? Theme.primary : Theme.surfaceVariantText
                    playing: PlayerService.playing && !PlayerService.loading
                }
            }

            // a fixed round layer under the icon: hover while the pointer is on the number, pressed while it drags
            Rectangle {
                objectName: "gripLayer"
                anchors.centerIn: parent
                width: Theme.buttonHeightXS
                height: width
                radius: Theme.fullRadius(width, height)
                visible: root.gripped && (leadHover.hovered || root.reordering)
                color: Theme.withAlpha(Theme.onSurface, root.reordering ? Theme.stateLayerPressed : Theme.stateLayerHover)
            }

            DIcon {
                anchors.centerIn: parent
                visible: lead.grip
                name: "drag_indicator"
                size: Theme.iconSize
                color: root.supportingContentColor
            }

            Loader {
                anchors.centerIn: parent
                active: lead.checkbox

                sourceComponent: DIcon {
                    name: root.selected ? "check_box" : "check_box_outline_blank"
                    filled: root.selected
                    size: Theme.iconSize
                    color: root.selected ? Theme.primary : root.supportingContentColor
                    Accessible.role: Accessible.CheckBox
                    Accessible.name: I18n.tr("Select", "track row checkbox")
                    Accessible.checked: root.selected
                }
            }

            // the drag image: a chip with the title or the count, built only while dragging
            Loader {
                id: ghost
                parent: root.Window.window?.contentItem ?? lead
                active: false
                z: Theme.zDrag

                // positioned itself: Drag follows its own item's geometry, not the loader's
                sourceComponent: Rectangle {
                    x: dragHandler.active ? dragHandler.parent.mapToItem(ghost, dragHandler.centroid.position.x, dragHandler.centroid.position.y).x : 0
                    y: dragHandler.active ? dragHandler.parent.mapToItem(ghost, dragHandler.centroid.position.x, dragHandler.centroid.position.y).y : 0
                    width: ghostText.implicitWidth + Theme.spacingL * 2
                    height: Theme.buttonHeightXS
                    radius: Theme.fullRadius(width, height)
                    color: Theme.secondaryContainer
                    Drag.active: true
                    Drag.keys: ["dmusic/tracks"]
                    Drag.hotSpot.x: 0
                    Drag.hotSpot.y: 0

                    StyledText {
                        id: ghostText
                        anchors.centerIn: parent
                        text: root.actionTracks.length === 1 ? (root.track?.title ?? "") : Phrases.tracks(root.actionTracks.length)
                        font.pixelSize: Theme.fontSizeSmall
                        color: Theme.onSecondaryContainer
                    }
                }
            }
        }

        Column {
            id: titleColumn
            Layout.fillWidth: true
            Layout.preferredWidth: root.titleWeight
            Layout.minimumWidth: PlayerMetrics.columnTitleMinWidth
            Layout.alignment: Qt.AlignVCenter
            spacing: Theme.spacingXXS

            StyledText {
                id: titleText
                width: parent.width - aiBadge.room - blockMark.room
                text: root.compact && root.subtitle !== "" ? Phrases.join(root.track?.title ?? "", root.subtitle) : root.track?.title ?? ""
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: root.isCurrent ? Theme.primary : root.contentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft

                AIBadge {
                    id: aiBadge
                    after: titleText
                    x: trail
                    anchors.verticalCenter: parent.verticalCenter
                    libraryId: root.track?.library ?? ""
                    itemId: root.track?.id ?? ""
                    artistId: root.track?.artistId ?? ""
                    albumId: root.track?.albumId ?? ""
                }

                BlockMark {
                    id: blockMark
                    anchors.left: parent.right
                    anchors.leftMargin: aiBadge.room
                    anchors.verticalCenter: parent.verticalCenter
                    shown: root.blocked
                    color: root.supportingContentColor
                }
            }

            Row {
                id: subtitleRow
                width: parent.width
                visible: root.artistLinks

                // as wide as the names shown, so the album follows the last of them
                Item {
                    width: subtitleArtists.usedWidth
                    height: subtitleArtists.height

                    ArtistLinks {
                        id: subtitleArtists
                        anchors.left: parent.left
                        width: Math.min(implicitWidth, subtitleRow.width - Math.min(otherText.implicitWidth + dot.width, subtitleRow.width * (root.shelfRow ? PlayerMetrics.shelfRowAlbumShare : 0.5)))
                        artists: root.track?.artists ?? []
                        color: root.supportingContentColor
                    }
                }

                // the dot is its own item: inside the album's text, a mirrored row would put it at the far end
                StyledText {
                    id: dot
                    visible: root.otherInfo !== ""
                    width: visible ? dotMetrics.advanceWidth : 0
                    text: dotMetrics.text
                    font.pixelSize: Theme.fontSizeSmall
                    color: root.supportingContentColor
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft

                    // the spaces count, which a Text's own width may leave out
                    TextMetrics {
                        id: dotMetrics
                        font: dot.font
                        text: Phrases.join("", "")
                    }
                }

                StyledText {
                    id: otherText
                    // not parent.width - x: a mirrored Row sets x from the width, which never settles
                    width: Math.max(0, subtitleRow.width - subtitleArtists.usedWidth - dot.width)
                    visible: root.otherInfo !== ""
                    text: root.otherInfo
                    font.pixelSize: Theme.fontSizeSmall
                    color: root.supportingContentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft
                }
            }

            StyledText {
                width: parent.width
                visible: !root.compact && !root.artistLinks && (root.unavailable !== "" || (!root.columns && root.info !== ""))
                text: root.subtitle
                font.pixelSize: Theme.fontSizeSmall
                color: root.supportingContentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        Repeater {
            // a count, so a drag that changes the widths keeps the cells
            model: root.columnSpecs.length

            StyledText {
                required property int index
                readonly property var modelData: root.columnSpecs[index] ?? ({})
                Layout.preferredWidth: modelData.width ?? 0
                opacity: root.shelfRow && rowEnd.overlayShown ? 0 : 1
                text: modelData.line === "artist" && (root.track?.artists?.length ?? 0) > 0 ? "" : UiConfig.infoText(root.track ?? {}, [modelData.line])
                font.pixelSize: Theme.fontSizeMedium
                color: root.supportingContentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: modelData.alignEnd ? Text.AlignRight : Text.AlignLeft

                ArtistLinks {
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, parent.width)
                    visible: parent.modelData.line === "artist" && parent.text === ""
                    artists: root.track?.artists ?? []
                    fontSize: Theme.fontSizeMedium
                    color: root.supportingContentColor
                }
            }
        }

        RowEnd {
            id: rowEnd
            Layout.alignment: Qt.AlignVCenter
            actions: menu
            item: root.track
            hovering: root.hovering
            // a two-line row keeps no room for them: they draw over the end of its text
            overlayHover: root.shelfRow || root.columns || !root.compact
            overlayColor: root.hovering ? Qt.tint(restColor, Theme.withAlpha(Theme.onSurface, Theme.stateLayerHover)) : restColor
            readonly property color restColor: root.selected ? root.color : PlayerMetrics.listRowColor
            dropped: root.droppedSlots
            libraryWidth: root.columns ? root.libraryWidth : 0
            reservesMark: root.reservesMark
            value: root.sortText
            valueMaxWidth: root.width * PlayerMetrics.sortValueShare
            // the value rides the title line, not the middle of a two-line row
            valueLift: titleColumn.y + titleText.height / 2 - rowLayout.height / 2
            timeWidth: root.timeWidth
            narrow: !root.columns && root.width < PlayerMetrics.fullRowWidth
            textColor: root.supportingContentColor
        }
    }
}
