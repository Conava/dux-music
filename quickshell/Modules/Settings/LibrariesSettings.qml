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
    // Opens what Router.addLibrary asked for: kind "any" the add dialog at its cards, a library kind that kind's first
    // step, or the Log in of its library without an account. The request stays until a dialog is there to take it.
    function openWanted() {
        const kind = Router.wantAddLibrary;
        if (kind === "")
            return;
        const taken = () => Router.wantAddLibrary = "";
        const bare = PlayerService.libraries.find(l => l.kind === kind && l.anonymous);
        if (bare) {
            openSubView(bare.id, false);
            (libraryPage.item as LibraryPage).logIn(bare.id, taken);
            return;
        }
        dialog.whenBuilt(add => {
            taken();
            add.add(kind === "any" ? "" : kind);
        });
    }

    // quiet is the settings search reading a library's page; it fetches nothing either way
    function openSubView(id, quiet) {
        subPage = id;
    }

    // the settings search reads and opens the rows of a library's page
    property alias buildAll: page.buildAll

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
                text: I18n.tr("Turning a source off hides its music without removing it.", "libraries settings page intro")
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

                SettingsEmptyRow {
                    visible: PlayerService.libraries.length === 0
                    title: I18n.tr("No sources", "libraries settings empty state")
                }
            }

            SettingsGroup {
                visible: PlayerService.libraries.length >= 2

                SettingsRow {
                    title: I18n.tr("Preferred source", "libraries setting: which library a song in several libraries plays from")
                    subtitle: I18n.tr("For songs in several sources.", "preferred library description")
                    keywords: "duplicate copies quality library libraries"

                    DDropdown {
                        id: preferred
                        readonly property bool known: PlayerService.library(SettingsService.settings.preferredLibrary) !== null

                        dropdownWidth: SettingsMetrics.dropdownWidth
                        options: [I18n.tr("Best quality", "preferred library option")].concat(PlayerService.libraries.map(l => l.name))
                        optionValues: [""].concat(PlayerService.libraries.map(l => l.id))
                        // the "" value shows emptyText, not its option label
                        emptyText: options[0]
                        onValueChanged: value => SettingsService.setSetting("preferredLibrary", value)
                    }

                    Binding {
                        target: preferred
                        property: "currentValue"
                        value: preferred.known ? SettingsService.settings.preferredLibrary : ""
                    }
                }
            }
        }

        // built for the first library shown, then kept for the dialogs that fade out over the list
        KeptLoader {
            id: libraryPage
            width: parent.width
            visible: root.showingLibrary
            wanted: root.showingLibrary || page.buildAll
            sourceComponent: LibraryPage {
                libraryId: root.showingLibrary ? root.subPage : ""
            }
        }
    }

    DFab {
        id: fab
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL
        visible: !root.showingLibrary
        text: I18n.tr("Add source", "libraries settings primary action")
        iconName: "add"
        onClicked: (dialog.get() as LibraryDialog).add("")
    }

    OnDemand {
        id: dialog

        LibraryDialog {
            host: root
        }
    }
}
