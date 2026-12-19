pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

Item {
    id: root

    // "" for the list, a library id for its page
    property string subPage: ""
    readonly property var subViews: PlayerService.libraries.map(l => l.id)
    readonly property bool showingLibrary: subPage !== "" && PlayerService.library(subPage) !== null
    readonly property string subTitle: showingLibrary ? PlayerService.library(subPage).name : ""
    // "any" opens the add dialog at the kind cards, a library kind at that kind's first step
    readonly property bool addWanted: Router.wantAddLibrary !== ""

    onAddWantedChanged: {
        if (!addWanted)
            return;
        // later: clearing the flag from its own change handler is a binding loop
        Qt.callLater(() => {
            const wanted = Router.wantAddLibrary;
            if (wanted === "")
                return;
            Router.wantAddLibrary = "";
            const bare = PlayerService.libraries.find(l => l.kind === wanted && l.anonymous);
            if (bare) {
                openSubView(bare.id, false);
                libraryPage.logIn(bare.id);
                return;
            }
            dialog.add(wanted === "any" ? "" : wanted);
        });
    }

    // quiet is the settings search reading a library's page; it fetches nothing either way
    function openSubView(id, quiet) {
        subPage = id;
    }

    function goBack() {
        subPage = "";
    }

    SettingsPage {
        id: page
        anchors.fill: parent

        bottomPadding: SettingsMetrics.pagePaddingV + (fab.visible ? fab.height + Theme.spacingL : 0)

        Column {
            id: groupColumn
            width: parent.width
            visible: !root.showingLibrary
            spacing: Theme.spacingL

            SettingsPageIntro {
                text: I18n.tr("Turning a library off hides its music without removing it.", "libraries settings page intro")
            }

            SettingsGroup {
                Repeater {
                    model: PlayerService.libraries

                    SettingsRow {
                        id: row
                        required property var modelData
                        readonly property bool remote: PlayerService.isRemote(modelData.id)

                        title: modelData.name
                        subtitle: Phrases.libraryLine(modelData)
                        // its settings hold the scrobbling switches
                        keywords: "scrobble scrobbling listenbrainz last.fm lastfm"
                        showChevron: true
                        clickable: true
                        onClicked: root.openSubView(modelData.id, false)

                        leading: Rectangle {
                            width: Theme.iconButtonSize
                            height: Theme.iconButtonSize
                            radius: Theme.fullRadius(width, height)
                            anchors.verticalCenter: parent.verticalCenter
                            color: row.remote ? Theme.tertiaryContainer : Theme.secondaryContainer

                            DBrandIcon {
                                anchors.centerIn: parent
                                name: UiConfig.entryIcon({
                                    "kind": "library",
                                    "target": row.modelData.id
                                })
                                brand: row.modelData.kind ?? ""
                                size: Theme.iconSizeMedium
                                color: row.remote ? Theme.onTertiaryContainer : Theme.onSecondaryContainer
                            }
                        }

                        body: StyledText {
                            width: parent.width
                            visible: text !== ""
                            text: Phrases.libraryStatus(row.modelData)
                            font.pixelSize: Theme.fontSizeSmall
                            color: row.modelData.scanning ? Theme.primary : Theme.error
                            wrapMode: Text.WordWrap
                            horizontalAlignment: Text.AlignLeft
                        }

                        DToggle {
                            anchors.verticalCenter: parent.verticalCenter
                            hideText: true
                            text: I18n.tr("Enabled", "library row switch")
                            checked: row.modelData.enabled
                            onToggled: value => PlayerService.setLibraryEnabled(row.modelData.id, value)
                        }
                    }
                }
            }

            StyledText {
                width: parent.width
                visible: PlayerService.libraries.length === 0
                text: I18n.tr("No libraries", "libraries settings empty state")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                horizontalAlignment: Text.AlignLeft
            }
        }

        LibraryPage {
            id: libraryPage
            visible: root.showingLibrary
            libraryId: root.showingLibrary ? root.subPage : ""
        }
    }

    DFab {
        id: fab
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL
        visible: !root.showingLibrary
        text: I18n.tr("Add library", "libraries settings primary action")
        iconName: "add"
        onClicked: dialog.add("")
    }

    LibraryDialog {
        id: dialog
        host: root
    }
}
