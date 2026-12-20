pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Setup.js" as Setup

// A miniature of the app for the Interface step: the rail with its entries, Settings at its bottom, a scaled-down
// Home with its shelves in order and the now playing bar. It only draws what it is given and takes no input.
Item {
    id: root
    objectName: "interfacePreview"

    // rail entries {key, icon, logo, label} and Home's shelves {key, title, look} in the order they show
    property var pages: []
    property var shelves: []
    property bool homeShown: true
    // the key of the entry or shelf the list under the pointer or focus stands for
    property string marked: ""
    // without the title and the bar, with smaller rows
    property bool stacked: false
    // the player floats over the page as a pill; else it sits connected under the page, across its width
    property bool floatingBar: true

    readonly property real unit: stacked ? PlayerMetrics.previewStackedScale : 1
    readonly property real entryHeight: PlayerMetrics.previewEntryHeight * unit
    readonly property real tileSize: PlayerMetrics.previewTileSize * unit
    // the small tiles of a grid or beside a lead tile, and the lead tile as tall as two of their cells
    readonly property real smallTile: tileSize * smallTileRatio
    readonly property real leadTile: 2 * smallTile + 2 * Theme.spacingXS + PlayerMetrics.previewLineHeight
    readonly property real smallTileRatio: 0.7
    readonly property real cardSize: PlayerMetrics.previewCardSize * unit
    readonly property real inset: stacked ? Theme.spacingS - Theme.spacingXXS : Theme.spacingS
    // accent roles, the muted ones faded toward the surface so none is near-black or lost in it
    readonly property color coverBase: Theme.surfaceContainer
    readonly property var covers: [Theme.primary, Theme.blend(Theme.tertiary, coverBase, coverFadeLow), Theme.blend(Theme.secondary, coverBase, coverFadeHigh), Theme.blend(Theme.primary, coverBase, coverFadeHigh), Theme.tertiary, Theme.blend(Theme.secondary, coverBase, coverFadeLow)]
    readonly property real coverFadeLow: 0.3
    readonly property real coverFadeHigh: 0.5
    // placeholder lines and the chips of the miniature, as shares of the width they sit in
    readonly property real lineLong: 0.7
    readonly property real lineShort: 0.4
    readonly property real chipWide: 0.9
    readonly property real chipNarrow: 0.6
    readonly property real playRatio: 1.6
    readonly property real fadeHeight: 2 * Theme.spacingXL
    // how many viewport heights of shelves stay built, so reveal finds any
    readonly property real builtAhead: 8
    // set once the first lists are in, so what exists at the start lands without a transition
    property bool settled: false

    function coverColor(i: int, seed: int): color {
        return covers[(i + seed) % covers.length];
    }

    // brings a shelf into view when it sits below the fade or above the top
    function reveal(key: string): void {
        for (let i = 0; i < shelfModel.count; i++) {
            if (shelfModel.get(i).key === key) {
                revealIndex(i);
                return;
            }
        }
    }

    function revealIndex(i: int): void {
        const item = homeList.itemAtIndex(i);
        if (!item || !root.homeShown)
            return;
        const bottom = homeList.contentY + homeList.height - fade.height;
        if (item.y >= homeList.contentY && item.y + item.height <= bottom)
            return;
        const to = Math.max(homeList.originY, Math.min(item.y - Theme.spacingS, homeList.maximumContentY));
        scrollTo(to);
    }

    function scrollTo(to: real): void {
        scroll.stop();
        if (!Theme.animationsEnabled) {
            homeList.contentY = to;
            return;
        }
        scroll.to = to;
        scroll.restart();
    }

    // the pill that says Home is hidden sits over the heading, so Home shows from its top
    onHomeShownChanged: if (!homeShown)
        scrollTo(homeList.originY)

    function syncShelves(): void {
        const before = [];
        for (let i = 0; i < shelfModel.count; i++)
            before.push(shelfModel.get(i).key);
        Setup.syncList(shelfModel, shelves);
        const added = shelves.find(s => before.indexOf(s.key) < 0);
        if (added && before.length > 0)
            Qt.callLater(root.reveal, added.key);
    }

    onPagesChanged: Setup.syncList(railModel, pages)
    onShelvesChanged: syncShelves()
    onMarkedChanged: if (marked.startsWith("shelf:"))
        Qt.callLater(root.reveal, marked)

    Component.onCompleted: {
        Setup.syncList(railModel, pages);
        Setup.syncList(shelfModel, shelves);
        Qt.callLater(() => root.settled = true);
    }

    implicitHeight: stacked ? PlayerMetrics.previewHeightStacked : PlayerMetrics.previewHeight
    enabled: false
    Accessible.ignored: true

    ListModel {
        id: railModel
    }

    ListModel {
        id: shelfModel
    }

    // one rail entry, also Settings at the bottom
    component Entry: Item {
        id: entry

        property string iconName: ""
        property string brand: ""
        property string text: ""
        property bool active: false
        property bool marked: false

        height: root.entryHeight
        Accessible.ignored: true

        Rectangle {
            anchors.fill: parent
            radius: Theme.cornerRadiusFull
            color: entry.active ? Theme.secondaryContainer : "transparent"
        }

        Row {
            anchors.verticalCenter: parent.verticalCenter
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.leftMargin: Theme.spacingS
            spacing: Theme.spacingS
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            DBrandIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: entry.iconName
                brand: entry.brand
                size: PlayerMetrics.previewIconSize
                color: entry.active ? Theme.onSecondaryContainer : Theme.onSurfaceVariant
            }

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                width: parent.width - PlayerMetrics.previewIconSize - parent.spacing - Theme.spacingS
                text: entry.text
                font.pixelSize: PlayerMetrics.previewLabelSize
                font.weight: Theme.fontWeightMedium
                color: entry.active ? Theme.onSecondaryContainer : Theme.onSurfaceVariant
                elide: Text.ElideRight
            }
        }

        Rectangle {
            anchors.fill: parent
            radius: Theme.cornerRadiusFull
            color: "transparent"
            border.width: Theme.outlineWidthFocused
            border.color: Theme.primary
            opacity: entry.marked ? 1 : 0

            Behavior on opacity {
                enabled: Theme.animationsEnabled && root.settled
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveFastEffects
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                }
            }
        }
    }

    // a line of placeholder text
    component Line: Rectangle {
        height: PlayerMetrics.previewLineHeight
        radius: height / 2
        color: Theme.outlineVariant
    }

    Rectangle {
        id: frame
        anchors.fill: parent
        color: Theme.surface
        border.width: Theme.outlineWidth
        border.color: Theme.outlineVariant
        radius: Theme.cornerRadiusL
        clip: true

        StyledText {
            id: windowTitle
            anchors.top: parent.top
            width: parent.width
            anchors.topMargin: Theme.spacingXS
            height: visible ? PlayerMetrics.previewTitleHeight : 0
            visible: !root.stacked
            text: I18n.tr("Dux Music", "app name")
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            font.pixelSize: PlayerMetrics.previewShelfSize
            color: Theme.onSurfaceVariant
        }

        Item {
            id: main
            anchors.top: windowTitle.bottom
            anchors.topMargin: root.stacked ? root.inset : 0
            anchors.bottom: bar.visible && !root.floatingBar ? bar.top : parent.bottom
            anchors.bottomMargin: root.inset
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.leftMargin: root.inset
            anchors.rightMargin: root.inset
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            Item {
                id: rail
                anchors.left: parent.left
                width: PlayerMetrics.previewRailWidth
                height: parent.height

                DListView {
                    id: railList
                    anchors.top: parent.top
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: settingsEntry.top
                    anchors.bottomMargin: Theme.spacingXS
                    objectName: "previewRail"
                    clip: true
                    interactive: false
                    wheelEnabled: false
                    showScrollBar: false
                    fadeEdges: false
                    spacing: root.stacked ? Theme.outlineWidth : Theme.spacingXXS
                    model: railModel
                    add: DListMotion.Add {
                        active: root.settled
                        rise: 0
                    }
                    remove: DListMotion.Remove {
                        active: root.settled
                    }
                    displaced: DListMotion.Displaced {
                        active: root.settled
                    }
                    move: DListMotion.Move {
                        active: root.settled
                    }

                    delegate: Entry {
                        required property int index
                        required property string key
                        required property string icon
                        required property string logo
                        required property string label

                        objectName: "previewEntry-" + key
                        width: railList.width
                        active: key === "page:home"
                        iconName: icon
                        brand: logo
                        text: label
                        marked: root.marked === key
                    }
                }

                Entry {
                    id: settingsEntry
                    objectName: "previewSettings"
                    anchors.bottom: parent.bottom
                    width: parent.width
                    iconName: "settings"
                    text: I18n.tr("Settings", "the settings window")
                }
            }

            Rectangle {
                id: content
                anchors.left: rail.right
                anchors.leftMargin: Theme.spacingS
                anchors.right: parent.right
                height: parent.height
                radius: Theme.cornerRadiusS
                color: Theme.surfaceContainer
                clip: true

                DListView {
                    id: homeList
                    objectName: "previewHome"
                    anchors.fill: parent
                    anchors.margins: root.inset
                    interactive: false
                    wheelEnabled: false
                    showScrollBar: false
                    fadeEdges: false
                    clip: true
                    cacheBuffer: Math.max(0, height * root.builtAhead)
                    spacing: root.inset
                    model: shelfModel
                    opacity: root.homeShown ? 1 : Theme.disabledOpacity
                    add: DListMotion.Add {
                        active: root.settled
                    }
                    remove: DListMotion.Remove {
                        active: root.settled
                    }
                    displaced: DListMotion.Displaced {
                        active: root.settled
                    }
                    move: DListMotion.Move {
                        active: root.settled
                    }

                    Behavior on opacity {
                        enabled: Theme.animationsEnabled && root.settled
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                        }
                    }

                    NumberAnimation {
                        id: scroll
                        target: homeList
                        property: "contentY"
                        duration: Theme.expressiveDurations.normal
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.standard
                    }

                    header: StyledText {
                        width: homeList.width
                        text: I18n.tr("Home", "navigation destination")
                        font.pixelSize: PlayerMetrics.previewHeadingSize
                        color: Theme.surfaceText
                        bottomPadding: root.inset
                    }

                    delegate: Item {
                        id: shelf

                        required property int index
                        required property string key
                        required property string title
                        required property string look
                        readonly property int seed: key.length

                        objectName: "previewShelf-" + key
                        width: homeList.width
                        height: body.height
                        Accessible.ignored: true

                        Rectangle {
                            anchors.fill: parent
                            anchors.margins: -Theme.spacingXXS
                            radius: Theme.cornerRadiusXS
                            color: Theme.primaryHover
                            opacity: root.marked === shelf.key ? 1 : 0

                            Behavior on opacity {
                                enabled: Theme.animationsEnabled && root.settled
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveFastEffects
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                                }
                            }
                        }

                        Column {
                            id: body
                            width: parent.width
                            spacing: Theme.spacingXS

                            StyledText {
                                width: parent.width
                                text: shelf.title
                                font.pixelSize: PlayerMetrics.previewShelfSize
                                font.weight: Font.Bold
                                color: Theme.surfaceText
                                elide: Text.ElideRight
                            }

                            Loader {
                                width: parent.width
                                sourceComponent: {
                                    switch (shelf.look) {
                                    case "search":
                                        return searchLook;
                                    case "card":
                                        return cardLook;
                                    case "rows":
                                    case "rows2":
                                    case "ranked":
                                        return rowsLook;
                                    case "grid":
                                        return gridLook;
                                    case "lead":
                                        return leadLook;
                                    case "chips":
                                        return chipsLook;
                                    }
                                    return tilesLook;
                                }
                            }
                        }

                        Component {
                            id: searchLook

                            Rectangle {
                                height: PlayerMetrics.previewIconSize + Theme.spacingS
                                radius: Theme.cornerRadiusFull
                                color: Theme.surfaceContainerHighest

                                DIcon {
                                    anchors.verticalCenter: parent.verticalCenter
                                    anchors.left: parent.left
                                    anchors.leftMargin: Theme.spacingS
                                    name: "search"
                                    size: PlayerMetrics.previewIconSize
                                    color: Theme.onSurfaceVariant
                                }
                            }
                        }

                        Component {
                            id: cardLook

                            Rectangle {
                                height: root.cardSize + 2 * Theme.spacingXS
                                radius: Theme.cornerRadiusXS
                                color: Theme.primaryContainer

                                Rectangle {
                                    id: cardCover
                                    x: Theme.spacingXS
                                    y: Theme.spacingXS
                                    width: root.cardSize
                                    height: root.cardSize
                                    radius: Theme.cornerRadiusXS
                                    color: root.coverColor(0, shelf.seed)
                                }

                                Column {
                                    anchors.left: cardCover.right
                                    anchors.leftMargin: Theme.spacingS
                                    anchors.right: parent.right
                                    anchors.rightMargin: Theme.spacingS
                                    anchors.verticalCenter: parent.verticalCenter
                                    spacing: Theme.spacingXS

                                    Line {
                                        width: parent.width * root.lineLong
                                        color: Theme.onPrimaryContainer
                                    }

                                    Line {
                                        width: parent.width * root.lineShort
                                        color: Theme.onPrimaryContainer
                                    }

                                    Rectangle {
                                        width: root.cardSize * root.chipWide
                                        height: Theme.spacingS
                                        radius: height / 2
                                        color: Theme.primary
                                    }
                                }
                            }
                        }

                        Component {
                            id: rowsLook

                            Row {
                                id: lines
                                // a list with automatic columns and a ranked one run in two columns, as Home's do where they fit
                                readonly property int count: shelf.look === "rows" ? 1 : 2
                                spacing: Theme.spacingXS

                                Repeater {
                                    model: lines.count

                                    Column {
                                        id: column
                                        required property int index
                                        width: (lines.width - (lines.count - 1) * lines.spacing) / lines.count
                                        spacing: Theme.spacingXXS

                                        Repeater {
                                            model: 3

                                            Rectangle {
                                                id: line
                                                required property int index
                                                readonly property int place: column.index * 3 + index
                                                width: column.width
                                                height: PlayerMetrics.previewCoverSize + Theme.spacingXS
                                                radius: Theme.cornerRadiusXS
                                                color: Theme.surfaceContainerHighest

                                                StyledText {
                                                    id: rank
                                                    anchors.verticalCenter: parent.verticalCenter
                                                    anchors.left: parent.left
                                                    anchors.leftMargin: Theme.spacingXS
                                                    visible: shelf.look === "ranked"
                                                    width: visible ? Theme.spacingS : 0
                                                    text: line.place + 1
                                                    horizontalAlignment: Text.AlignHCenter
                                                    font.pixelSize: PlayerMetrics.previewShelfSize
                                                    color: Theme.onSurfaceVariant
                                                }

                                                Rectangle {
                                                    id: lineCover
                                                    anchors.verticalCenter: parent.verticalCenter
                                                    anchors.left: rank.right
                                                    anchors.leftMargin: Theme.spacingXS
                                                    width: PlayerMetrics.previewCoverSize
                                                    height: width
                                                    radius: Theme.cornerRadiusXXS
                                                    color: root.coverColor(line.place, shelf.seed)
                                                }

                                                Column {
                                                    anchors.verticalCenter: parent.verticalCenter
                                                    anchors.left: lineCover.right
                                                    anchors.leftMargin: Theme.spacingXS
                                                    anchors.right: parent.right
                                                    anchors.rightMargin: Theme.spacingS
                                                    spacing: Theme.spacingXXS

                                                    Line {
                                                        width: parent.width * root.lineLong
                                                    }

                                                    Line {
                                                        width: parent.width * root.lineShort
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: chipsLook

                            Row {
                                spacing: Theme.spacingXS

                                Repeater {
                                    model: 4

                                    Rectangle {
                                        required property int index
                                        width: PlayerMetrics.previewTileSize * (index % 2 === 0 ? root.chipWide : root.chipNarrow) * root.unit
                                        height: PlayerMetrics.previewIconSize
                                        radius: Theme.cornerRadiusS
                                        color: index === 0 ? Theme.secondaryContainer : Theme.surfaceContainerHighest
                                    }
                                }
                            }
                        }

                        Component {
                            id: tilesLook

                            Row {
                                spacing: Theme.spacingXS
                                clip: true

                                Repeater {
                                    model: PlayerMetrics.previewTiles

                                    Column {
                                        id: tile
                                        required property int index
                                        spacing: Theme.spacingXS

                                        Rectangle {
                                            width: root.tileSize
                                            height: width
                                            radius: Theme.cornerRadiusXS
                                            color: root.coverColor(tile.index, shelf.seed)
                                        }

                                        Line {
                                            width: root.tileSize
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: gridLook

                            Column {
                                spacing: Theme.spacingXS
                                clip: true

                                Repeater {
                                    model: 2

                                    Row {
                                        id: gridRow
                                        required property int index
                                        spacing: Theme.spacingXS

                                        Repeater {
                                            model: PlayerMetrics.previewTiles

                                            Column {
                                                id: gridTile
                                                required property int index
                                                spacing: Theme.spacingXS

                                                Rectangle {
                                                    width: root.smallTile
                                                    height: width
                                                    radius: Theme.cornerRadiusXS
                                                    color: root.coverColor(gridRow.index * PlayerMetrics.previewTiles + gridTile.index, shelf.seed)
                                                }

                                                Line {
                                                    width: root.smallTile
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        Component {
                            id: leadLook

                            Row {
                                spacing: Theme.spacingXS
                                clip: true

                                Column {
                                    spacing: Theme.spacingXS

                                    Rectangle {
                                        width: root.leadTile
                                        height: width
                                        radius: Theme.cornerRadiusXS
                                        color: root.coverColor(0, shelf.seed)
                                    }

                                    Line {
                                        width: root.leadTile
                                    }
                                }

                                Repeater {
                                    model: PlayerMetrics.previewTiles

                                    Column {
                                        id: pair
                                        required property int index
                                        spacing: Theme.spacingXS

                                        Repeater {
                                            model: 2

                                            Column {
                                                id: small
                                                required property int index
                                                spacing: Theme.spacingXS

                                                Rectangle {
                                                    width: root.smallTile
                                                    height: width
                                                    radius: Theme.cornerRadiusXS
                                                    color: root.coverColor(1 + pair.index * 2 + small.index, shelf.seed)
                                                }

                                                Line {
                                                    width: root.smallTile
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                Rectangle {
                    id: fade
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: parent.bottom
                    height: root.fadeHeight
                    visible: homeList.contentHeight - homeList.contentY > homeList.height + 1
                    gradient: Gradient {
                        GradientStop {
                            position: 0
                            color: Qt.alpha(Theme.surfaceContainer, 0)
                        }
                        GradientStop {
                            position: 1
                            color: Theme.surfaceContainer
                        }
                    }
                }

                Rectangle {
                    anchors.horizontalCenter: parent.horizontalCenter
                    y: root.inset
                    width: hiddenText.implicitWidth + 2 * Theme.spacingM
                    height: hiddenText.implicitHeight + 2 * Theme.spacingXS
                    radius: Theme.cornerRadiusFull
                    color: Theme.surfaceContainerHighest
                    opacity: root.homeShown ? 0 : 1
                    visible: opacity > 0

                    Behavior on opacity {
                        enabled: Theme.animationsEnabled && root.settled
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                            easing.type: Easing.BezierSpline
                            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                        }
                    }

                    StyledText {
                        id: hiddenText
                        anchors.centerIn: parent
                        text: I18n.tr("Home is hidden", "setup: the miniature of the app says its Home page is switched off")
                        font.pixelSize: PlayerMetrics.previewLabelSize
                        font.weight: Theme.fontWeightMedium
                        color: Theme.surfaceText
                    }
                }
            }
        }

        // the player: a compact pill centered over the pages, or a bar across the window under the rail and pages
        Rectangle {
            id: bar

            readonly property real pane: frame.width - 2 * root.inset - PlayerMetrics.previewRailWidth
            readonly property real pad: Theme.spacingXS
            // the cover and the two lines of the playing track, shared by both looks
            readonly property real coverSize: PlayerMetrics.previewBarHeight - 2 * pad

            anchors.bottom: parent.bottom
            anchors.bottomMargin: root.inset
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.horizontalCenterOffset: root.floatingBar ? PlayerMetrics.previewRailWidth / 2 : 0
            width: root.floatingBar ? pane * PlayerMetrics.previewBarFloatingShare : frame.width - 2 * root.inset
            height: root.floatingBar ? PlayerMetrics.previewBarHeight : PlayerMetrics.previewBarHeightConnected
            visible: !root.stacked
            radius: root.floatingBar ? Theme.cornerRadiusFull : Theme.cornerRadiusS
            color: root.floatingBar ? Theme.surfaceContainerHigh : Theme.surfaceContainer
            border.width: root.floatingBar ? Theme.outlineWidth : 0
            border.color: Theme.outlineVariant
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            Behavior on width {
                enabled: Theme.animationsEnabled && root.settled
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveDefaultSpatial
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
                }
            }

            Behavior on height {
                enabled: Theme.animationsEnabled && root.settled
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveDefaultSpatial
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
                }
            }

            Behavior on anchors.horizontalCenterOffset {
                enabled: Theme.animationsEnabled && root.settled
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveDefaultSpatial
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
                }
            }

            Item {
                id: floatingContent
                anchors.fill: parent
                opacity: root.floatingBar ? 1 : 0
                visible: opacity > 0

                Behavior on opacity {
                    enabled: Theme.animationsEnabled && root.settled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveEffects
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                    }
                }

                // the track sits in its own lighter pill at the start
                Rectangle {
                    anchors.left: parent.left
                    anchors.leftMargin: bar.pad
                    anchors.verticalCenter: parent.verticalCenter
                    width: floatingTrack.width + 2 * bar.pad
                    height: parent.height - 2 * bar.pad
                    radius: Theme.cornerRadiusFull
                    color: Theme.surfaceContainerHighest

                    Track {
                        id: floatingTrack
                        x: bar.pad
                        anchors.verticalCenter: parent.verticalCenter
                        coverSize: parent.height - 2 * Theme.spacingXXS
                        linesWidth: bar.width * 0.18
                    }
                }

                Row {
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingS
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Theme.spacingXS

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    PlayPill {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }
                }
            }

            Item {
                id: connectedContent
                anchors.fill: parent
                opacity: root.floatingBar ? 0 : 1
                visible: opacity > 0

                Behavior on opacity {
                    enabled: Theme.animationsEnabled && root.settled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveEffects
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                    }
                }

                Track {
                    anchors.left: parent.left
                    anchors.leftMargin: Theme.spacingS
                    anchors.verticalCenter: parent.verticalCenter
                    linesWidth: bar.width * 0.12
                }

                // the progress line over the transport
                Column {
                    anchors.centerIn: parent
                    spacing: Theme.spacingXS

                    Line {
                        id: progress
                        anchors.horizontalCenter: parent.horizontalCenter
                        width: bar.width * 0.4

                        Line {
                            width: parent.width * 0.35
                            color: Theme.primary
                        }
                    }

                    Row {
                        anchors.horizontalCenter: parent.horizontalCenter
                        spacing: Theme.spacingS

                        Dot {
                            anchors.verticalCenter: parent.verticalCenter
                        }

                        Dot {
                            anchors.verticalCenter: parent.verticalCenter
                        }

                        PlayPill {
                            anchors.verticalCenter: parent.verticalCenter
                        }

                        Dot {
                            anchors.verticalCenter: parent.verticalCenter
                        }

                        Dot {
                            anchors.verticalCenter: parent.verticalCenter
                        }
                    }
                }

                Row {
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingS
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Theme.spacingS

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }

                    Dot {
                        anchors.verticalCenter: parent.verticalCenter
                    }
                }
            }
        }
    }

    // a control of the transport, a button of the bar
    component Dot: Rectangle {
        width: PlayerMetrics.previewBarDot
        height: width
        radius: width / 2
        color: Theme.outlineVariant
    }

    component PlayPill: Rectangle {
        height: PlayerMetrics.previewBarPill
        width: height * root.playRatio
        radius: height / 2
        color: Theme.primary
    }

    component Track: Item {
        id: track

        property real coverSize: bar.coverSize
        property real linesWidth: 0

        height: coverSize
        width: coverSize + Theme.spacingXS + linesWidth

        Rectangle {
            id: barCover
            width: track.coverSize
            height: width
            radius: Theme.cornerRadiusXS
            color: root.coverColor(0, 0)
        }

        Column {
            anchors.left: barCover.right
            anchors.leftMargin: Theme.spacingXS
            anchors.verticalCenter: parent.verticalCenter
            width: track.linesWidth
            spacing: Theme.spacingXXS

            Line {
                width: parent.width * root.lineLong
                color: Theme.onSurfaceVariant
            }

            Line {
                width: parent.width * root.lineShort
            }
        }
    }
}
