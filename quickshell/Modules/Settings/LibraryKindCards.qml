pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// The kind cards of the add library flow: one per way to add a library, a kind that allows one library greys out once it has one.
Row {
    id: root

    // the user picked a card that isn't taken
    signal chosen(var choice)

    // the tallest card's height, for all of them
    property real cardHeight: 0

    readonly property var serverKinds: ["subsonic", "jellyfin"].filter(k => PlayerService.libraryKinds.indexOf(k) >= 0)

    readonly property var choices: {
        const out = [];
        if (PlayerService.libraryKinds.indexOf("local") >= 0)
            out.push({
                "step": "folder",
                "kind": "local",
                "icon": "folder",
                "label": I18n.tr("Music folder", "add library dialog, kind card for folders on this computer"),
                "taken": false
            });
        if (serverKinds.length > 0)
            out.push({
                "step": "server",
                "kind": serverKinds[0],
                "icon": "dns",
                "label": I18n.tr("Server", "add library dialog, kind card for a music server"),
                "note": I18n.tr("Navidrome, Subsonic, Jellyfin", "add library dialog, the servers the Server card stands for"),
                "taken": false
            });
        for (const k of OnlineCatalogService.sessionKinds) {
            if (PlayerService.libraryKinds.indexOf(k.kind) < 0)
                continue;
            out.push({
                "step": "login",
                "kind": k.kind,
                "icon": OnlineCatalogService.serviceIcon,
                "label": PlayerService.kindLabel(k.kind),
                // a kind that allows one library refuses a second one
                "taken": (k.single ?? false) && PlayerService.libraries.some(l => l.kind === k.kind)
            });
        }
        return out;
    }

    function focusFirst() {
        for (let i = 0; i < cards.count; i++) {
            const card = cards.itemAt(i) as KindCard;
            if (card && !card.modelData.taken) {
                card.forceActiveFocus();
                return;
            }
        }
    }

    function refit() {
        let tallest = 0;
        for (let i = 0; i < cards.count; i++)
            tallest = Math.max(tallest, cards.itemAt(i)?.implicitHeight ?? 0);
        cardHeight = tallest;
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingM

    component KindCard: DListItem {
        id: card

        required property var modelData

        implicitHeight: cardContent.height + Theme.spacingXL * 2
        text: modelData.label
        objectName: "kindCard-" + modelData.kind
        enabled: !modelData.taken
        surfaceColor: SettingsMetrics.rowColor
        Accessible.name: text
        Accessible.description: modelData.taken ? takenLabel.text : modelData.note ?? ""

        Column {
            id: cardContent
            x: Theme.spacingL
            y: Theme.spacingXL
            width: card.width - Theme.spacingL * 2
            spacing: Theme.spacingXS
            opacity: card.modelData.taken ? Theme.disabledOpacity : 1

            Rectangle {
                width: Theme.buttonHeightM
                height: Theme.buttonHeightM
                radius: Theme.fullRadius(width, height)
                color: Theme.primaryContainer

                DIcon {
                    anchors.centerIn: parent
                    name: card.modelData.icon
                    size: Theme.iconSize
                    color: Theme.onPrimaryContainer
                }
            }

            Item {
                width: 1
                height: Theme.spacingM - Theme.spacingXS
            }

            StyledText {
                width: parent.width
                text: card.modelData.label
                font.pixelSize: Theme.fontSizeLarge
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                visible: text !== "" && !card.modelData.taken
                text: card.modelData.note ?? ""
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                id: takenLabel
                width: parent.width
                visible: card.modelData.taken
                text: I18n.tr("Already added", "add library dialog, a kind that allows one library and has one")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }
    }

    Repeater {
        id: cards
        model: root.choices
        onItemAdded: root.refit()
        onItemRemoved: root.refit()

        KindCard {
            width: (root.width - root.spacing * (cards.count - 1)) / Math.max(1, cards.count)
            height: root.cardHeight
            onImplicitHeightChanged: root.refit()
            // clicked() still reaches a disabled card from code and accessibility tools
            onClicked: {
                if (!modelData.taken)
                    root.chosen(modelData);
            }
        }
    }
}
