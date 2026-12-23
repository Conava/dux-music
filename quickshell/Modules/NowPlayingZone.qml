pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Overflow.js" as Overflow

// One zone of a now-playing surface: its shown element instances in a row, runs of track info stacked into one
// block. With `room` set, what doesn't fit moves into a ⋮ menu at the end.
RowLayout {
    id: root

    // the elements to show with their default options, or instances for their own
    property var types: []
    // [{id, type, hidden, placement, options}]
    property var instances: types.map(type => ({
                "id": type.toLowerCase(),
                "type": type,
                "hidden": false,
                "placement": placements[type] ?? "auto",
                "options": {}
            }))
    // placement by type, for types
    property var placements: ({})
    property string context: "bar"
    property string size: "s"
    // "bar" | "header" (the full view's header)
    property string textLook: "bar"
    property bool centered: false
    // the track info block opens the full view (bar)
    property bool opensView: false
    // the width this zone may take before elements move into its ⋮ menu; below 0 it never overflows
    property real room: -1
    // kept elements may move into the menu too, after the others, so the zone never outgrows its room
    property bool keepMoves: false
    // the play button's own size when it isn't the buttons', 0 for theirs
    property real playWidth: 0
    property real playHeight: 0
    // which elements leave first for the menu, least important first
    property var dropOrder: Overflow.dropOrder
    // a line of its own (NowPlayingLine): a lyric line fills it, and it takes no height with nothing to show
    property bool line: false
    // a line the surface has no height for
    property bool fits: true
    // the full view's panes that show
    property var viewPanes: Router.shownViewPanes
    readonly property bool lyricsPaneOpen: context === "view" ? viewPanes.indexOf("lyrics") >= 0 : Router.panel === "lyrics"

    readonly property var textTypes: ["title", "artists", "album", "text", "libraryBadge", "playingFrom", "castTarget"]
    readonly property var track: PlayerService.current
    readonly property var shown: instances.filter(i => !i.hidden && (UiConfig.isKnown(i.type) || i.type === "sidePanel"))
    // a string, so a resize that moves nothing doesn't rebuild the row
    readonly property string overflowKeys: room < 0 ? "" : Overflow.overflow(shown.map(i => ({
                "key": i.id,
                "type": i.type,
                "placement": i.placement,
                "stack": textTypes.indexOf(i.type) >= 0,
                "showing": shows(i.type, i.options),
                // the lyric line gives way before anything moves
                "width": i.type === "lyricLine" ? 0 : textTypes.indexOf(i.type) < 0 ? elementWidth(i) : PlayerMetrics.barInfoMinWidth
            })), room, moreButton.implicitWidth, spacing, keepMoves, dropOrder).join(" ")
    readonly property var inMenu: overflowKeys === "" ? [] : shown.filter(i => overflowKeys.split(" ").indexOf(i.id) >= 0)
    // one entry per type; spacers and dividers just go
    readonly property var menuTypes: inMenu.map(i => i.type).filter((t, n, all) => all.indexOf(t) === n && t !== "spacer" && t !== "divider")
    readonly property var inRow: inMenu.length === 0 ? shown : shown.filter(i => inMenu.indexOf(i) < 0)
    // a line: takes its whole width for what stretches
    readonly property bool spreads: line && inRow.some(i => i.type === "seekbar" || i.type === "lyricLine" || i.type === "spacer" && i.options?.size === "fill")
    // the least this line can be, read from everything in it so it doesn't follow what the room moved
    readonly property real leastWidth: !populated ? 0 : Overflow.least(shown.map(i => ({
                "type": i.type,
                "stack": textTypes.indexOf(i.type) >= 0,
                "showing": shows(i.type, i.options),
                "width": textTypes.indexOf(i.type) >= 0 ? PlayerMetrics.barInfoMinWidth : elementWidth(i)
            })), moreButton.implicitWidth, spacing)
    // the width to set on a row that sizes to its content: within its room as far as its flexible blocks can give
    readonly property real fitWidth: room < 0 ? implicitWidth : Math.max(implicitWidth - shrinkable, Math.min(implicitWidth, room))
    // [{key, stack, items}]
    readonly property var segments: {
        const out = [];
        for (const inst of inRow) {
            const text = textTypes.indexOf(inst.type) >= 0;
            const last = out[out.length - 1];
            if (text && last?.stack)
                last.items.push(inst);
            else
                out.push({
                    "key": inst.id,
                    "stack": text,
                    "items": [inst]
                });
        }
        return out;
    }
    // the bar's track info block: the title's size option, or with adaptive width as much of it as the text needs
    readonly property var titleOptions: instances.find(i => i.type === "title")?.options ?? {}
    readonly property real infoMaxWidth: PlayerMetrics.barInfoWidths[titleOptions.width ?? "m"]
    readonly property real infoTextWidth: Math.max(titleSize.implicitWidth + (titleOptions.favorite ? Theme.buttonHeightXS + Theme.spacingXS : 0), artistSize.implicitWidth)
    readonly property real infoWidth: titleOptions.adaptive === true ? Math.max(PlayerMetrics.barInfoMinWidth, Math.min(infoMaxWidth, infoTextWidth)) : infoMaxWidth
    // how much narrower the bar's track info blocks get before anything moves into the menu
    readonly property real shrinkable: textLook === "bar" ? stackCount * (infoWidth - PlayerMetrics.barInfoMinWidth) + lyricShrinkable : 0
    readonly property int stackCount: segments.filter(s => s.stack).length
    // the lyric lines give way too, each from its width option down to nothing
    readonly property real lyricShrinkable: inRow.filter(i => i.type === "lyricLine" && shows(i.type, i.options)).reduce((sum, i) => sum + PlayerMetrics.barInfoWidths[i.options?.width ?? "m"], 0)
    // How far the bar's flexible blocks are cut, from this zone's own width: the lyric lines first, the track info
    // only once they are gone. Their minimums follow these numbers, never a sibling's size, so the layout settles.
    readonly property real cut: textLook === "bar" ? Math.min(shrinkable, Math.max(0, implicitWidth - width)) : 0
    readonly property real lyricCut: Math.min(cut, lyricShrinkable)
    readonly property real infoCut: cut - lyricCut

    // the least a lyric line of this preferred width may take right now
    function lyricMinimum(preferred) {
        return lyricShrinkable > 0 && textLook === "bar" ? preferred * (1 - lyricCut / lyricShrinkable) : 0;
    }

    // a lyric line with nothing to add keeps its place, so nothing around it moves
    function lyricBlank(options) {
        return track === null || options?.hideInLyrics !== false && lyricsPaneOpen;
    }

    // a cast target only while casting, an album only when the track has one
    function shows(type, options) {
        switch (type) {
        case "text":
            return UiConfig.templateText(options?.template ?? "", track, true) !== "";
        case "castTarget":
            return PlayerService.casting;
        case "lyrics":
            return UiConfig.lyricsOn;
        case "lyricLine":
            return UiConfig.lyricsOn;
        case "playingFrom":
            return track !== null && !PlayerService.ended;
        case "title":
            return track !== null;
        case "artists":
            return (track?.artists ?? []).length > 0;
        case "album":
            return (track?.album ?? "") !== "";
        case "libraryBadge":
            return (track?.library ?? "") !== "";
        }
        return true;
    }

    // what an element needs in a row, from the same tokens the elements size by
    function elementWidth(inst, buttonSize = size) {
        const button = buttonSize === "m" ? Theme.buttonHeightM : Theme.buttonHeightS;
        switch (inst.type) {
        case "rating":
            return Theme.buttonHeightXXS * 5;
        case "cover":
            return PlayerMetrics.barArtSize;
        case "seekbar":
            return PlayerMetrics.barSeekMinWidth;
        case "title":
        case "lyricLine":
            return PlayerMetrics.barInfoMinWidth;
        case "spacer":
            return ({
                    "s": Theme.spacingS,
                    "m": Theme.spacingL,
                    "l": Theme.spacingXL
                })[inst.options?.size] ?? 0;
        case "divider":
            return Theme.dividerWidth + Theme.spacingS * 2;
        }
        if (textTypes.indexOf(inst.type) >= 0)
            return 0;
        if (inst.type === "playPause" && playWidth > 0)
            return playWidth;
        if (inst.type === "playPause")
            return buttonSize === "m" ? playProbes.widthM : playProbes.widthS;
        return button;
    }

    // the width of the elements that sit in the row at a button size, plus the ⋮ when some only live in the menu.
    // With `minimal` the "auto" ones count as in the menu too: the least this row can shrink to.
    function naturalWidth(buttonSize, minimal = false) {
        const menuOnly = i => Overflow.rank(i.type) >= 0 && (i.placement === "overflow" || (minimal && i.placement === "auto"));
        const inRow = shown.filter(i => shows(i.type, i.options) && !menuOnly(i));
        const more = shown.some(menuOnly);
        return inRow.reduce((sum, i) => sum + elementWidth(i, buttonSize), 0) + Math.max(0, inRow.length - 1) * spacing + (more ? (buttonSize === "m" ? moreProbes.widthM : moreProbes.widthS) + spacing : 0);
    }

    function menuEntry(type) {
        const entry = {
            "id": type,
            "text": UiConfig.elementLabel(type),
            "icon": UiConfig.elementIcon(type)
        };
        switch (type) {
        case "shuffle":
            entry.active = PlayerService.shuffle;
            break;
        case "repeat":
            entry.active = PlayerService.repeat !== "off";
            entry.text = Phrases.repeatState(PlayerService.repeat);
            entry.icon = PlayerService.repeat === "one" ? "repeat_one" : "repeat";
            break;
        case "sidePanel":
            entry.text = I18n.tr("Lyrics and queue", "window header button showing the lyrics and queue beside the pages");
            entry.icon = I18n.isRtl ? "left_panel_open" : "right_panel_open";
            entry.active = Router.panel !== "";
            break;
        case "lyrics":
        case "queue":
            entry.active = context === "bar" ? Router.panel === type : viewPanes.indexOf(type) >= 0;
            break;
        case "sleep":
            entry.active = PlayerService.sleepMode !== "off";
            break;
        case "speed":
            entry.active = PlayerService.effectiveSpeed !== 1;
            break;
        case "favorite":
            entry.active = CatalogService.withMarks(track)?.favorite === true;
            entry.enabled = track !== null && track.pending !== true && PlayerService.whyNot("favorite", track) === "";
            break;
        case "rating":
            entry.description = PlayerService.whyNot("rate", track);
            entry.enabled = track !== null && track.pending !== true && entry.description === "";
            break;
        case "goToAlbum":
            entry.enabled = (track?.albumId ?? "") !== "";
            break;
        case "previous":
        case "next":
        case "addToPlaylist":
        case "goToArtist":
        case "details":
            entry.enabled = track !== null && track.pending !== true;
            break;
        }
        return entry;
    }

    // The rating menu opens once the ⋮ menu's popup is gone: the popup outlives `opened` while it fades, and a second
    // popup made meanwhile is refused by the compositor, so the rating menu would be open but never shown.
    property bool ratingPending: false
    readonly property bool menuGone: !moreMenu.opened && moreMenu.t === 0
    onMenuGoneChanged: Qt.callLater(openRating)

    function openRating() {
        if (!ratingPending || !menuGone)
            return;
        ratingPending = false;
        ratingMenu.openLike(moreMenu);
    }

    // has something to show; read this rather than visible, which also follows the parents
    readonly property bool populated: fits && hasContent
    readonly property bool hasContent: menuTypes.length > 0 || (line ? inRow.some(i => shows(i.type, i.options)) : segments.length > 0)

    spacing: Theme.spacingS
    visible: populated
    LayoutMirroring.enabled: false
    LayoutMirroring.childrenInherit: true

    // the ⋮ at each size, so measuring a size doesn't read the button at the current one
    Loader {
        id: moreProbes
        readonly property real widthM: (item as Row)?.children[0].implicitWidth ?? 0
        readonly property real widthS: (item as Row)?.children[1].implicitWidth ?? 0
        visible: false
        active: root.shown.some(i => Overflow.rank(i.type) >= 0)
        sourceComponent: Row {
            DIconButton {
                size: "m"
            }

            DIconButton {
                size: "s"
            }
        }
    }

    // the wide play button at each size, which the transport's other buttons are narrower than
    Loader {
        id: playProbes
        readonly property real widthM: (item as Row)?.children[0].width ?? 0
        readonly property real widthS: (item as Row)?.children[1].width ?? 0
        visible: false
        active: root.shown.some(i => i.type === "playPause")
        sourceComponent: Row {
            DIconButton {
                size: "m"
                iconSize: Theme.iconSizeLarge
                widthMode: "wide"
            }

            DIconButton {
                size: "s"
                widthMode: "wide"
            }
        }
    }

    component Element: NowPlayingElement {
        context: root.context
        size: root.size
        textLook: root.textLook
        centered: root.centered
        // the line over or under the seekbar sits by a title already: an empty lyric stays empty
        lyricFallback: !root.line
        lyricBlank: root.lyricBlank(options)
        playWidth: root.playWidth
        playHeight: root.playHeight
        viewPanes: root.viewPanes
        shown: root.shows(elementId, options)
    }

    // track info, one line each; the bar's block shrinks before buttons move into the menu
    component TextStack: Item {
        id: stack

        property var items: []
        readonly property bool bar: root.textLook === "bar"
        readonly property bool shown: items.some(i => root.shows(i.type, i.options))
        readonly property real preferredWidth: bar ? root.infoWidth : -1
        readonly property real minimumWidth: bar ? root.infoWidth - root.infoCut / Math.max(1, root.stackCount) : -1
        readonly property real padding: root.opensView ? Theme.spacingS : 0
        // each line's text and the heart after it: a centred line centres its text alone, so the heart hangs off its end
        readonly property var drawn: Array.from(lines.children).filter(c => c.visible).map(c => ({
                    "text": c.item?.textWidth ?? c.item?.drawnWidth ?? c.implicitWidth ?? 0,
                    "after": c.item?.heartSpace ?? 0
                }))
        readonly property real textStart: root.centered ? Math.max(0, (lines.width - Math.max(0, ...drawn.map(d => d.text))) / 2) : 0
        readonly property real textEnd: Math.min(lines.width, Math.max(0, ...drawn.map(d => (root.centered ? (lines.width + d.text) / 2 : d.text) + d.after)))
        readonly property real textExtent: Math.max(0, textEnd - textStart)
        // the heart's button has its own room around the icon
        readonly property bool heartEnds: drawn.some(d => d.after > 0 && Math.abs((root.centered ? (lines.width + d.text) / 2 : d.text) + d.after - textEnd) < 1)

        implicitWidth: bar ? root.infoWidth : lines.implicitWidth
        implicitHeight: lines.implicitHeight + padding * 2

        StyledButton {
            id: opener
            x: Math.round(stack.textStart)
            width: stack.textExtent + stack.padding * (stack.heartEnds ? 1 : 2)
            height: parent.height
            visible: root.opensView
            radius: Theme.cornerRadiusM
            color: "transparent"
            Accessible.name: I18n.tr("Open now playing", "now playing bar button")
            onClicked: Router.openNowPlaying("")

            StateLayer {
                control: opener
                stateColor: ArtColors.text
            }
        }

        Column {
            id: lines
            x: stack.padding
            width: parent.width - stack.padding * 2
            anchors.verticalCenter: parent.verticalCenter
            spacing: root.textLook === "bar" ? Theme.spacingXXS : Theme.spacingXS

            Repeater {
                model: stack.items

                Element {
                    required property var modelData
                    width: lines.width
                    elementId: modelData.type
                    options: modelData.options ?? {}
                }
            }
        }
    }

    StyledText {
        id: titleSize
        visible: false
        text: root.titleOptions.adaptive === true ? PlayerService.current?.title ?? "" : ""
        font.pixelSize: Theme.fontSizeMedium
        font.weight: Theme.fontWeightMedium
        wrapMode: Text.NoWrap
        elide: Text.ElideNone
    }

    StyledText {
        id: artistSize
        visible: false
        text: root.titleOptions.adaptive === true ? PlayerService.current?.artist ?? "" : ""
        font.pixelSize: Theme.fontSizeSmall
        wrapMode: Text.NoWrap
        elide: Text.ElideNone
    }

    Repeater {
        model: root.segments

        // a row lays out only its own children, so the wrapper carries the element's layout wishes
        Loader {
            id: segment

            required property var modelData

            readonly property NowPlayingElement element: item as NowPlayingElement
            readonly property TextStack stack: item as TextStack

            visible: element ? element.shown : stack ? stack.shown : item !== null
            sourceComponent: modelData.stack ? stackComponent : elementComponent
            Layout.fillWidth: element ? element.fillsWidth : item !== null
            Layout.preferredWidth: element ? element.preferredWidth : stack ? stack.preferredWidth : -1
            Layout.minimumWidth: element ? (element.elementId === "lyricLine" ? root.lyricMinimum(element.preferredWidth) : element.minimumWidth) : stack ? stack.minimumWidth : -1
            Layout.maximumWidth: stack && stack.preferredWidth > 0 ? stack.preferredWidth : element?.elementId === "lyricLine" && !root.line ? element.preferredWidth : Number.POSITIVE_INFINITY
            Layout.alignment: Qt.AlignVCenter

            Component {
                id: stackComponent
                TextStack {
                    items: segment.modelData.items
                }
            }

            Component {
                id: elementComponent
                Element {
                    elementId: segment.modelData.items[0].type
                    options: segment.modelData.items[0].options ?? {}
                }
            }
        }
    }

    DIconButton {
        id: moreButton
        visible: root.menuTypes.length > 0
        size: root.size
        containerColor: ArtColors.accentContainer
        contentColor: ArtColors.onAccentContainer
        radius: pressed ? Theme.buttonRadius(width, height, buttonSize, true, false) : roundRadius
        iconName: "more_vert"
        iconColor: ArtColors.textVariant
        tooltipText: I18n.tr("More", "track row menu button")
        Accessible.name: tooltipText
        onClicked: moreMenu.open(moreButton)

        DMenu {
            id: moreMenu
            minimumWidth: 0
            model: root.menuTypes.map(type => root.menuEntry(type))
            onTriggered: id => {
                switch (id) {
                case "volume":
                    (volumePanel.get() as VolumePanel).show();
                    return;
                case "rating":
                    root.ratingPending = true;
                    Qt.callLater(root.openRating);
                    return;
                }
                Router.runElement(id, root.context);
            }
        }

        DMenu {
            id: ratingMenu
            readonly property int rating: root.track?.rating ?? 0
            model: [1, 2, 3, 4, 5].map(n => ({
                        "id": String(n),
                        "text": I18n.tr("%1 of %2 stars", "Value of a star rating control").arg(n).arg(5),
                        "icon": "star",
                        "iconFilled": n <= rating,
                        "checked": n === rating
                    }))
            onTriggered: id => PlayerService.setRating("track", root.track, Number(id) === rating ? 0 : Number(id))
        }

        OnDemand {
            id: volumePanel

            VolumePanel {
                anchorItem: moreButton
            }
        }
    }
}
