pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Every play, newest first, grouped by day.
Item {
    id: root

    readonly property var entries: {
        const today = new Date();
        today.setHours(0, 0, 0, 0);
        const dayMs = 86400000;
        return PlayerService.history.map(h => {
            const t = PlayerService.track(h);
            if (!t)
                return null;
            const at = new Date(h.playedAt * 1000);
            const day = new Date(at);
            day.setHours(0, 0, 0, 0);
            const ago = Math.round((today - day) / dayMs);
            const label = ago === 0 ? I18n.tr("Today", "history day header") : ago === 1 ? I18n.tr("Yesterday", "history day header") : at.toLocaleDateString(I18n.locale, Locale.LongFormat);
            return Object.assign({}, t, {
                "day": label
            });
        }).filter(t => t !== null);
    }

    readonly property var options: UiConfig.pageOptions("history", "")
    readonly property bool editing: Router.editing
    // the page editor while editing; it stands in the list's header, the header's Reset reaches it from here
    property PageEditor editorItem: null

    Component.onCompleted: PlayerService.loadHistory(false)

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: I18n.tr("History", "navigation destination")
        subtitle: PlayerService.historyEnd ? Phrases.plays(root.entries.length) : ""
        editable: true
        editing: root.editing
        onEditRequested: Router.editing = true
        onDone: Router.editing = false
        onResetRequested: root.editorItem?.reset()

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            text: UiConfig.pageLabel("stats")
            iconName: UiConfig.pageIcon("stats")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: Router.go("stats")
        }
    }

    TrackList {
        anchors.top: header.bottom
        anchors.topMargin: Theme.spacingS
        anchors.bottom: parent.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        tracks: root.entries
        context: ({
                "type": "history"
            })
        lines: root.options.lines
        lineOptions: root.options.lineOptions ?? ({})
        sectionProperty: "day"
        onEndReached: PlayerService.loadHistory(true)
        header: Component {
            Column {
                width: parent?.width ?? 0
                spacing: Theme.spacingS
                bottomPadding: root.editing ? Theme.spacingM : 0

                // built only while editing
                Loader {
                    width: parent.width
                    active: root.editing
                    visible: active

                    sourceComponent: PageEditor {
                        id: editor
                        sheetHost: root
                        kind: "history"
                        type: "tracks"
                        itemType: "track"
                        Component.onCompleted: root.editorItem = editor
                        Component.onDestruction: {
                            if (root.editorItem === editor)
                                root.editorItem = null;
                        }
                    }
                }

                EmptyState {
                    width: parent.width
                    visible: PlayerService.historyEnd && root.entries.length === 0
                    iconName: "history"
                    text: I18n.tr("Nothing played yet.", "history and most played empty state")
                }
            }
        }
    }
}
