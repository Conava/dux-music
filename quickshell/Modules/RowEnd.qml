pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format
import "../Services/Transfer.js" as Transfer

// The hover buttons and the end of a row, as set up for its type (track, album, …, queue rows, and TrackList's
// header). Each slot's width depends only on its type and item, so a list's columns line up.
Row {
    id: end

    // a TrackMenu or MediaMenu: its type, hoverEntries, open() and run(); its preview makes the row's buttons inert
    required property var actions
    property var item: null
    property bool hovering: false
    // where a queue entry came from: "" (the list it started from), "hand" or "auto"
    property string origin: ""
    // in columns, the width every row gives the library badge; 0 fits the row's own
    property real libraryWidth: 0
    // in columns, every row keeps room for a mark, so the columns line up; a row without one leaves it free before
    // everything here
    property bool reservesMark: false
    // the width of the duration slot; a track list's Length width
    property real timeWidth: PlayerMetrics.columnTimeWidth
    // TrackList's header: every slot keeps its width, only this shows, in the duration's place
    property Component timeHeader: null
    // a narrow row keeps only what can't be reached elsewhere, so the title gets the width: slots that just show
    // information go, and actions go when the menu has them
    property bool narrow: false
    // what a sorted list shows for the row, right-aligned against the end items, lifted by valueLift from the row's middle
    property string value: ""
    property real valueMaxWidth: 0
    property real valueLift: 0
    // the row's supporting color (it changes with the selection)
    property color textColor: Theme.surfaceVariantText
    // the hover buttons draw over the row's count instead of reserving their width; overlayColor backs them
    property bool overlayHover: false
    property color overlayColor: "transparent"
    // slot types left out, so a narrow row keeps its title
    property var dropped: []
    // a shelf row fades its count while the buttons show
    readonly property Item focusItem: Window.window?.activeFocusItem ?? null
    // keyboard focus is on one of the hover buttons (or the stand-in that hands it over)
    readonly property bool focusInside: {
        for (let i = focusItem; i; i = i.parent) {
            if (i === hoverHost)
                return true;
        }
        return false;
    }
    readonly property bool overlayShown: hovering || focusInside

    readonly property var menuTypes: (UiConfig.item(actions.type)?.zones.menu ?? []).filter(i => !i.hidden).map(i => i.type)
    readonly property var hoverEntries: narrow ? actions.hoverEntries.filter(e => menuTypes.indexOf(e.id) < 0) : actions.hoverEntries
    readonly property bool header: timeHeader !== null
    readonly property bool pointerInside: endHover.hovered
    readonly property var slots: marksOutside((UiConfig.item(actions.type)?.zones.trailing ?? []).filter(i => !i.hidden && UiConfig.isKnown(i.type) && dropped.indexOf(i.type) < 0 && !(narrow && (infoSlots.indexOf(i.type) >= 0 || (i.type === "favorite" || i.type === "addToPlaylist") && menuTypes.indexOf(i.type) >= 0))))
    readonly property bool showsMarks: slots.some(i => i.type === "cloud")
    // whether a remote track is kept on this device, or the cloud while its server is down
    readonly property var mark: remote && !header && showsMarks && !serverDown ? Transfer.trackMark(TransferService.keepTrack(item)) : null
    readonly property bool marked: mark !== null || showsMarks && serverDown && !header
    readonly property real markWidth: Theme.iconSizeSmall + Theme.spacingS
    readonly property var infoSlots: ["rating", "library", "cloud", "duration", "addedByYou"]
    readonly property string favoriteKind: actions.type === "queue" ? "track" : actions.type
    readonly property bool remote: PlayerService.isRemote(item?.library ?? "")
    readonly property bool serverDown: remote && PlayerService.library(item?.library ?? "")?.available === false
    // with one library the badge has nothing to tell
    readonly property bool manyLibraries: CatalogService.libraries.filter(l => l.enabled).length > 1
    readonly property string autoIcon: "auto_awesome"
    readonly property color originColor: Theme.success
    // the heart shows at rest only when set; it is built with the hover buttons otherwise
    readonly property bool favoriteSet: (favoriteKind === "track" ? CatalogService.withMarks(item) : favoriteKind === "artist" ? CatalogService.withArtistMarks(item) : CatalogService.withAlbumMarks(item))?.favorite === true
    property Item moreButton: null
    // the hover buttons are built the first time the row is hovered or Tab reaches their place; until then a stand-in
    // per button keeps its width and Tab stop
    property bool built: false

    // a mark set to follow the library badge stands on its other side: not every row has one, and the badge and the time
    // stay in line from row to row
    function marksOutside(list) {
        const at = list.findIndex((slot, i) => slot.type === "cloud" && list[i - 1]?.type === "library");
        return at < 0 ? list : list.slice(0, at - 1).concat([list[at], list[at - 1]], list.slice(at + 1));
    }

    onHoveringChanged: if (hovering)
        built = true
    spacing: 0

    HoverHandler {
        id: endHover
    }

    CacheWatch {
        active: end.overlayShown && end.hoverEntries.some(e => e.id === "keepOffline")
    }

    Item {
        visible: end.reservesMark && end.showsMarks && !end.marked
        width: end.markWidth
        height: 1
    }

    // the hover buttons: in the row's flow, or with overlayHover over what lies before it (a shelf row's count), taking
    // no width
    Item {
        id: hoverHost
        // not zero: a Row paints nothing of a child that has no width
        width: end.overlayHover ? 1 : hoverRow.width
        height: Theme.buttonHeightXS

        Rectangle {
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            width: hoverRow.width + Theme.spacingS
            height: parent.height
            radius: Theme.cornerRadiusS
            color: end.overlayColor
            visible: end.overlayHover && end.overlayShown && end.hoverEntries.length > 0
        }

        Row {
            id: hoverRow
            anchors.right: end.overlayHover ? parent.right : undefined
            anchors.left: end.overlayHover ? undefined : parent.left
            anchors.verticalCenter: parent.verticalCenter

            Repeater {
                // a count: the entries' texts change once they are built, their number doesn't
                model: end.hoverEntries.length

                Item {
                    required property int index
                    visible: !end.built
                    width: Theme.buttonHeightXS
                    height: 1
                    activeFocusOnTab: !end.header && !(end.hoverEntries[index]?.inert ?? false)
                    onActiveFocusChanged: {
                        if (!activeFocus)
                            return;
                        end.built = true;
                        hoverButtons.itemAt(index)?.forceActiveFocus(Qt.TabFocusReason);
                    }
                }
            }

            Repeater {
                id: hoverButtons
                model: end.built ? end.hoverEntries : []

                DActionButton {
                    required property var modelData
                    anchors.verticalCenter: parent?.verticalCenter
                    iconName: modelData.icon
                    iconFilled: modelData.iconFilled ?? false
                    tooltipText: modelData.description || modelData.text
                    Accessible.name: modelData.text
                    Accessible.description: modelData.description ?? ""
                    // over the count and out of sight, a tap or click must not reach it
                    enabled: !end.header && !modelData.inert && (!end.overlayHover || end.overlayShown)
                    opacity: !enabled || !end.hovering && !visualFocus ? 0 : modelData.enabled === false ? Theme.disabledOpacity : 1
                    // blocked: still clickable, so the reason shows
                    onClicked: {
                        if (end.actions.preview)
                            return;
                        if (modelData.enabled === false)
                            PlayerService.notice(modelData.description);
                        else
                            end.actions.run(modelData.id, this);
                    }
                }
            }

            Item {
                width: end.hoverEntries.length > 0 && !end.overlayHover ? Theme.spacingM : 0
                height: 1
            }
        }
    }

    Item {
        anchors.verticalCenter: parent.verticalCenter
        visible: end.value !== ""
        width: visible ? Math.min(valueText.implicitWidth, end.valueMaxWidth) + Theme.spacingS : 0
        height: valueText.height

        StyledText {
            id: valueText
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingS
            anchors.verticalCenter: parent.verticalCenter
            anchors.verticalCenterOffset: end.valueLift
            width: Math.min(implicitWidth, end.valueMaxWidth)
            text: end.value
            font.pixelSize: Theme.fontSizeMedium
            color: end.textColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignRight
        }
    }

    Repeater {
        model: end.slots

        // a Loader deletes its item later than the row: a language change that rebuilds the rows still reaches the
        // item's text bindings, with end already null
        Loader {
            id: slot
            required property var modelData
            anchors.verticalCenter: parent?.verticalCenter
            enabled: !end.header || modelData.type === "duration"
            opacity: end.header && modelData.type !== "duration" ? 0 : 1
            sourceComponent: {
                switch (modelData.type) {
                case "favorite":
                    return end.built || end.favoriteSet ? favoriteSlot : favoriteStandIn;
                case "rating":
                    return ratingSlot;
                case "library":
                    return librarySlot;
                case "cloud":
                    // a local track never has a mark: nothing is built for it
                    return end.remote && !end.header ? cloudSlot : null;
                case "duration":
                    return end.header ? end.timeHeader : durationSlot;
                case "addToPlaylist":
                    return addToPlaylistSlot;
                case "play":
                    return playSlot;
                case "addedByYou":
                    return addedSlot;
                case "remove":
                    return removeSlot;
                case "more":
                    return moreSlot;
                case "spacer":
                    return spacerSlot;
                }
                return null;
            }

            // keeps the heart's width and Tab stop until it is built
            Component {
                id: favoriteStandIn

                Item {
                    width: Theme.buttonHeightXS
                    height: Theme.buttonHeightXS
                    activeFocusOnTab: !end.header && PlayerService.whyNot("favorite", end.item) === ""
                    onActiveFocusChanged: {
                        if (!activeFocus)
                            return;
                        end.built = true;
                        (slot.item as Item)?.forceActiveFocus(Qt.TabFocusReason);
                    }
                }
            }

            // "Fill" is the large size here; a row's end has no free space to fill
            Component {
                id: spacerSlot

                Item {
                    width: slot.modelData.options.size === "s" ? Theme.spacingS : slot.modelData.options.size === "m" ? Theme.spacingL : Theme.spacingXL
                    height: 1
                }
            }
        }
    }

    // declared once per row, not once per slot
    Component {
        id: favoriteSlot

        // shown when set, otherwise on hover; where the library has no favorites it keeps its place only
        FavoriteButton {
            kind: end.favoriteKind
            item: end.item
            preview: end.actions.preview
            enabled: blocker === ""
            opacity: enabled && (favorite || end.hovering || visualFocus) ? 1 : 0
        }
    }

    Component {
        id: ratingSlot

        RatingStars {
            kind: end.favoriteKind
            item: end.item
            preview: end.actions.preview
            keepsSpace: true
        }
    }

    Component {
        id: librarySlot

        Item {
            width: !end.manyLibraries ? 0 : (end.libraryWidth > 0 ? end.libraryWidth : badge.implicitWidth) + Theme.spacingS
            height: badge.height

            LibraryBadge {
                id: badge
                named: end.libraryWidth > 0 && shared
                plate: true
                x: Theme.spacingXS
                anchors.verticalCenter: parent.verticalCenter
                visible: end.manyLibraries && libraryId !== ""
                libraryId: end.item?.library ?? ""
                maximumWidth: PlayerMetrics.columnLibraryWidth
            }
        }
    }

    Component {
        id: cloudSlot

        Item {
            width: end?.marked ? end.markWidth : 0
            height: Theme.iconSizeSmall

            TransferWatch {
                tracks: end?.item ? [end.item] : []
                saves: false
            }

            Loader {
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                active: end?.marked ?? false
                sourceComponent: end?.serverDown ? cloudIcon : keptMark
            }

            Component {
                id: keptMark

                TransferMark {
                    mark: end?.mark ?? null
                }
            }

            Component {
                id: cloudIcon

                DIcon {
                    name: PlayerService.isCached(end.item) ? "cloud_done" : "cloud_off"
                    size: Theme.iconSizeSmall
                    color: end.textColor
                    Accessible.name: PlayerService.isCached(end.item) ? I18n.tr("Available offline", "track row cloud icon while the server is down") : I18n.tr("Server unreachable", "track row cloud icon while the server is down")
                }
            }
        }
    }

    Component {
        id: durationSlot

        StyledText {
            width: end.timeWidth
            // a search result may not know its length yet
            text: (end.item?.duration ?? 0) > 0 ? Format.duration(end.item.duration) : ""
            font.pixelSize: Theme.fontSizeSmall
            color: end.textColor
            horizontalAlignment: Text.AlignRight
        }
    }

    Component {
        id: addToPlaylistSlot

        DActionButton {
            iconName: UiConfig.actionIcon(end?.actions.type, "addToPlaylist")
            tooltipText: UiConfig.actionLabel(end?.actions.type, "addToPlaylist")
            Accessible.name: tooltipText
            onClicked: end.actions.run("addToPlaylist", this)
        }
    }

    Component {
        id: playSlot

        DIconButton {
            iconName: "play_arrow"
            iconFilled: true
            Accessible.name: I18n.tr("Play %1", "play button, %1 is the album or playlist").arg(end?.item?.title ?? end?.item?.name ?? "")
            onClicked: end.actions.run("play", this)
        }
    }

    Component {
        id: addedSlot

        Item {
            width: end.origin !== "" ? Theme.iconSizeSmall + Theme.spacingS : 0
            height: Theme.iconSizeSmall

            DIcon {
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                visible: end.origin === "auto"
                name: end.autoIcon
                size: Theme.iconSizeSmall
                color: end.originColor
                Accessible.name: I18n.tr("Added automatically", "queue row: a track the queue continued with")
            }

            DAddedIcon {
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                visible: end.origin === "hand"
                size: Theme.iconSizeSmall
                color: end.originColor
                Accessible.name: I18n.tr("Added manually", "queue row: a track put in with play next or add to queue")
            }
        }
    }

    Component {
        id: removeSlot

        DActionButton {
            iconName: "close"
            tooltipText: UiConfig.actionLabel(end?.actions.type, "removeFromQueue")
            Accessible.name: tooltipText
            onClicked: end.actions.run("removeFromQueue", this)
        }
    }

    Component {
        id: moreSlot

        // a gap so the button doesn't sit against the duration
        Item {
            width: moreButton.width + Theme.spacingS
            height: moreButton.height

            DActionButton {
                id: moreButton
                anchors.right: parent.right
                iconName: "more_vert"
                tooltipText: I18n.tr("More", "track row menu button")
                Accessible.name: tooltipText
                onClicked: end.actions.open(this)
                Component.onCompleted: end.moreButton = this
            }
        }
    }
}
