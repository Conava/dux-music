pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// The import of another service's export or a CSV list: how far the matching is, then the songs to check, those not
// found and, folded, the ones that matched.
Item {
    id: root

    readonly property var job: ImportService.job
    readonly property string phase: ImportService.state
    readonly property bool checking: phase === "check"
    // the song whose choices show, -1 for none
    property int openRow: -1
    property bool sureShown: false
    // the check page's column, centred
    readonly property real sideMargin: Math.max(PlayerMetrics.pagePadding, (width - SettingsMetrics.contentMaxWidth) / 2)

    // what stands in the list, top down
    readonly property var entries: {
        if (!checking)
            return [];
        const out = [];
        const rows = (list, total, label) => {
            if (total === 0)
                return;
            if (label !== "")
                out.push({
                    "type": "label",
                    "text": label.arg(total)
                });
            (list ?? []).forEach((song, i, all) => out.push({
                    "type": "song",
                    "song": song,
                    "first": i === 0 && label !== "",
                    "last": i === all.length - 1
                }));
            if ((list ?? []).length < total)
                out.push({
                    "type": "more",
                    "rest": total - (list ?? []).length
                });
        };
        rows(job.check, job.toCheck ?? 0, I18n.tr("%1 to check", "import: heading of the songs whose match isn't certain"));
        rows(job.missing, job.notFound ?? 0, I18n.tr("%1 not found", "import: heading of the songs without a match"));
        if ((job.matched ?? 0) > 0) {
            out.push({
                "type": "sure"
            });
            if (sureShown)
                rows(job.sure, job.matched, "");
        }
        return out;
    }

    // why the online search isn't, or wasn't all the way, part of the matching
    readonly property string onlineNote: {
        switch (job.online) {
        case "off":
            return I18n.tr("Online search is off.", "import check page: only the libraries were searched");
        case "failed":
            return I18n.tr("Online search failed. The remaining songs were only searched in the added sources.", "import: the online search kept failing");
        case "skipped":
            return I18n.tr("Online search was skipped.", "import: the user went on without the online search");
        }
        return "";
    }
    readonly property string waitingFor: {
        switch (job.code) {
        case "rateLimited":
            return I18n.tr("Waiting. The service is limiting requests.", "why an import pauses");
        case "noAnswer":
            return I18n.tr("Waiting. The online search isn't answering.", "why an import pauses");
        }
        return I18n.tr("Waiting for a connection.", "why an import pauses");
    }

    readonly property string listNames: (job.lists ?? []).filter(l => l.chosen).map(l => l.name).join(", ")

    // Tab goes on through the rows only if the list follows it, which makes the next ones
    readonly property Item focusItem: Window.activeFocusItem
    // a window that regains the focus hands it back to the same item, which must not scroll again
    property Item revealedItem: null
    onFocusItemChanged: {
        if (!focusItem || focusItem === revealedItem)
            return;
        revealedItem = focusItem;
        for (let p = focusItem; p; p = p.parent) {
            if (p === list.contentItem) {
                const top = focusItem.mapToItem(list.contentItem, 0, 0).y;
                list.revealRange(top, top + focusItem.height + list.bottomMargin);
                return;
            }
        }
    }

    // turning a library off changes the counts, and no import event says so
    readonly property string enabledLibraries: CatalogService.libraries.filter(l => l.enabled).map(l => l.id).join()
    Component.onCompleted: ImportService.refresh()
    onEnabledLibrariesChanged: ImportService.refresh()

    function finish() {
        ImportService.finish(playlists => {
            Router.forget("import", "");
            Router.leave();
            Router.notify(playlists.length === 1 ? I18n.tr("Imported 1 playlist", "toast after an import") : I18n.tr("Imported %1 playlists", "toast after an import").arg(playlists.length));
        });
    }

    function cancel() {
        ImportService.cancel();
        Router.forget("import", "");
        Router.leave();
    }

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.openRow >= 0
        onEscaped: root.openRow = -1
    }

    PageHeader {
        id: pageTop
        x: root.sideMargin
        width: root.width - root.sideMargin * 2
        title: I18n.tr("Import", "button that imports a file")
        subtitle: root.listNames

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.checking
            text: I18n.tr("Cancel import", "button that drops an import that is being checked")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.cancel()
        }
    }

    Column {
        anchors.centerIn: parent
        width: Math.min(parent.width - PlayerMetrics.pagePadding * 2, Theme.fontSizeMedium * 24)
        visible: !root.checking
        spacing: Theme.spacingM

        StyledText {
            width: parent.width
            text: {
                if (root.phase === "")
                    return I18n.tr("No import running", "import page without an import");
                return root.job.total === 1 ? I18n.tr("Matching 1 song", "import progress") : I18n.tr("Matching %1 of %2 songs", "import progress, both are counts").arg(root.job.done ?? 0).arg(root.job.total ?? 0);
            }
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.surfaceText
            horizontalAlignment: Text.AlignHCenter
        }

        DLinearProgress {
            width: parent.width
            visible: root.phase === "matching" || root.phase === "paused"
            value: (root.job.total ?? 0) > 0 ? (root.job.done ?? 0) / root.job.total : 0
        }

        StyledText {
            width: parent.width
            visible: text !== ""
            text: root.phase === "paused" ? root.waitingFor : root.phase === "matching" ? root.onlineNote : ""
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
            horizontalAlignment: Text.AlignHCenter
        }

        DButton {
            anchors.horizontalCenter: parent.horizontalCenter
            visible: (root.phase === "matching" || root.phase === "paused") && root.job.online === "on"
            text: I18n.tr("Continue without online search", "button on a running import: match with the libraries alone")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: ImportService.skipOnline()
        }

        DButton {
            anchors.horizontalCenter: parent.horizontalCenter
            visible: root.phase !== ""
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.cancel()
        }
    }

    DListView {
        id: list
        anchors.top: pageTop.bottom
        anchors.bottom: parent.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: root.sideMargin
        anchors.rightMargin: root.sideMargin
        visible: root.checking
        clip: true
        currentIndex: -1
        spacing: Theme.groupedListGap
        bottomMargin: PlayerMetrics.pagePadding + finishButton.height + Theme.spacingL + (reason.visible ? reason.height + Theme.spacingS : 0)
        readonly property PageScroll _scroll: PageScroll {
            view: list
        }
        model: RowModel {
            rows: root.entries.length
        }
        header: Item {
            width: list.width
            height: offline.visible ? offline.height + (retry.visible ? retry.height : 0) + Theme.spacingM : 0

            DButton {
                id: retry
                anchors.top: offline.bottom
                anchors.left: parent.left
                // a text button: its label lines up with the note above
                anchors.leftMargin: -horizontalPadding
                visible: root.job.online === "failed"
                text: I18n.tr("Try online search again", "button after the online search of an import failed")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: ImportService.retryOnline()
            }

            StyledText {
                id: offline
                width: parent.width
                visible: text !== ""
                text: root.onlineNote
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }
        footer: Item {
            width: list.width
            height: Router.pageEndInset
        }

        delegate: Loader {
            id: slot
            required property int index
            // a shorter list reaches the rows a moment before the count drops
            readonly property var entry: root.entries[index] ?? ({
                    "type": ""
                })
            readonly property string type: entry.type
            width: list.width
            sourceComponent: type === "song" ? songComponent : type === "label" ? labelComponent : type === "sure" ? sureComponent : type === "more" ? moreComponent : null

            Component {
                id: labelComponent

                SectionLabel {
                    text: slot.entry.text ?? ""
                }
            }

            Component {
                id: sureComponent

                DListItem {
                    width: slot.width
                    surfaceColor: PlayerMetrics.listRowColor
                    implicitHeight: Theme.listItemHeight
                    Accessible.name: sureText.text
                    onClicked: root.sureShown = !root.sureShown

                    StyledText {
                        id: sureText
                        anchors.left: parent.left
                        anchors.leftMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        text: I18n.tr("%1 matched", "import: heading of the songs that matched for certain").arg(root.job.matched ?? 0)
                        font.pixelSize: Theme.fontSizeMedium
                        color: parent.contentColor
                    }

                    DIcon {
                        anchors.right: parent.right
                        anchors.rightMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        name: root.sureShown ? "expand_less" : "expand_more"
                        size: Theme.iconSize
                        color: parent.contentColor
                    }
                }
            }

            Component {
                id: moreComponent

                Item {
                    implicitHeight: more.height + Theme.spacingS

                    DButton {
                        id: more
                        anchors.centerIn: parent
                        text: I18n.tr("Show more", "button that shows more of a long list")
                        backgroundColor: "transparent"
                        textColor: Theme.primary
                        onClicked: ImportService.showMore()
                    }
                }
            }

            Component {
                id: songComponent

                ImportSongRow {
                    width: slot.width
                    // gone a moment before the entry is
                    song: slot.entry.song ?? ({
                            "row": -1,
                            "title": "",
                            "artist": "",
                            "candidates": [],
                            "pick": -1
                        })
                    firstInGroup: slot.entry.first === true
                    lastInGroup: slot.entry.last === true
                    open: root.openRow === song.row
                    onToggled: root.openRow = open ? -1 : song.row
                    onPicked: candidate => {
                        ImportService.pick(song.row, candidate);
                        root.openRow = -1;
                    }
                }
            }
        }
    }

    // why the button below is disabled
    Rectangle {
        id: reason
        visible: root.checking && !finishButton.enabled
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: finishButton.top
        anchors.bottomMargin: Theme.spacingS
        width: reasonText.implicitWidth + Theme.spacingL * 2
        height: reasonText.implicitHeight + Theme.spacingS * 2
        radius: Theme.cornerRadius
        color: Theme.surfaceContainerHigh

        StyledText {
            id: reasonText
            anchors.centerIn: parent
            text: (root.job.turnedOff ?? 0) > 0 ? I18n.tr("The matched source is turned off", "toast and reason when an import can't be finished") : I18n.tr("Pick a match to import.", "import: why the import button is disabled")
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
        }
    }

    // the disabled button is see-through, and rows scroll under it
    Rectangle {
        anchors.fill: finishButton
        visible: reason.visible
        radius: finishButton.radius
        color: Theme.surfaceContainer
    }

    PageFab {
        id: finishButton
        visible: root.checking
        enabled: (root.job.toImport ?? 0) > 0
        iconName: "check"
        text: root.job.toImport === 1 ? I18n.tr("Import 1 song", "button that makes the playlists of an import") : I18n.tr("Import %1 songs", "button that makes the playlists of an import").arg(root.job.toImport ?? 0)
        onClicked: root.finish()
    }
}
