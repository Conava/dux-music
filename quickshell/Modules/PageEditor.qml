pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.DCommon.Common as DC
import qs.Modules.Settings
import "../Common/Layouts.js" as Layouts

// What a page shows: a bottom sheet the page's pen button opens. Its columns (info lines for other lists), layout,
// tabs or sections are toggles over fixed catalogues, so the order never changes. Edits land in this page's own
// options, which the list reads live. A page puts it among its own children, over the whole page, and sets `shown`
// from Router.editing, which the pen button sets and any navigation clears.
Item {
    id: root
    anchors.fill: parent
    // over the list even where that is declared after it
    z: Theme.zSheet

    // the page is in its options mode (Router.editing on the page that is shown)
    property bool shown: false
    // the owner keeps `shown` itself and clears it on dismissed, apart from the page's edit mode
    property bool standalone: false
    property string kind: ""
    // the playlist, album, artist, genre or library for kinds with many pages
    property string itemId: ""
    // the browse type whose lines and layouts apply
    property string type: "tracks"
    // layout values offered; fewer than two means the layout is fixed
    property var layouts: []
    property bool linesEditable: true
    // lines the page always shows (Plays on Most played), which the list doesn't offer
    property var fixedLines: []
    // offers the cover above or beside the tracks; coverRoom is whether the page is wide enough for beside
    property bool coverChoice: false
    property bool coverRoom: true
    readonly property var coverLayouts: ["stacked", "sideBySide"]
    // the options kind whose sections (tabs) can be shown or hidden; empty for a page without
    property string sectionsKind: ""
    property string sectionsItemId: ""
    property string sectionsTitle: I18n.tr("Tabs", "page options: the list's tabs that can be shown")
    // which sections this page can show right now; null offers all
    property var sectionsAvailable: null
    // the stored list as the page shows it, for sections that follow the window; null shows it as stored
    property var sectionsResolve: null
    // a custom page's record: edits go into it, and it can be renamed and deleted here
    property var savedView: null
    // the page's own rows, after the layout
    default property list<QtObject> extra

    // follows shown once the sheet stands, so it slides in on its first opening too
    property bool opened: false
    onShownChanged: {
        if (shown)
            sheetLoader.wanted = true;
        opened = shown;
    }

    signal dismissed
    signal renameRequested
    signal duplicateRequested
    signal deleteRequested

    readonly property var options: (savedView ? UiConfig.savedViewOptions(savedView) : UiConfig.pageOptions(kind, itemId)) ?? ({})
    readonly property var sectionsOptions: sectionsKind === kind ? options : UiConfig.pageOptions(sectionsKind, sectionsItemId) ?? ({})
    readonly property var allSections: sectionsKind !== "" ? sectionsOptions.sections ?? [] : []
    // no rows while the sheet is closed: a tab switch changes `type` and would rebuild them all in one frame
    readonly property bool built: (sheetLoader.item as DBottomSheet)?.active ?? false
    readonly property var resolvedSections: sectionsResolve ? sectionsResolve(allSections) : allSections
    readonly property var sections: !built ? [] : sectionsAvailable ? resolvedSections.filter(s => sectionsAvailable(s.type)) : resolvedSections
    readonly property int shownSections: sections.filter(s => !s.hidden).length
    readonly property var layoutChoices: !built ? [] : UiConfig.layoutChoices(type).filter(l => layouts.indexOf(l.value) >= 0)
    readonly property bool columnsList: type === "tracks"
    // the lines on offer, once each and in the catalogue's order
    readonly property var lineChoices: !built ? [] : UiConfig.lineChoices(type).filter(l => !(columnsList && (l === "duration" || l === "library")) && fixedLines.indexOf(l) < 0)
    readonly property var lines: options.lines ?? []

    function apply(patch) {
        const next = Object.assign({}, options, patch);
        if (savedView)
            UiConfig.updateSavedView(savedView.id, {
                "options": next
            });
        else
            UiConfig.setPageOptions(kind, itemId, next);
    }

    function setLine(line, on) {
        const keep = line2 => line2 === line ? on : lines.indexOf(line2) >= 0;
        const next = UiConfig.lineChoices(type).filter(l => (fixedLines.indexOf(l) >= 0 || keep(l)));
        apply({
            "lines": next
        });
    }

    // a toggle of a section in `sections`, written into the full list
    function toggleSection(type, hidden) {
        setSections(Layouts.withTab(allSections, type, hidden));
    }

    function setSections(list) {
        if (sectionsKind === kind)
            apply({
                "sections": list
            });
        else
            UiConfig.setPageOptions(sectionsKind, sectionsItemId, Object.assign({}, sectionsOptions, {
                "sections": list
            }));
    }

    // gives the page back its defaults
    function reset() {
        if (savedView) {
            const id = savedView.id;
            Router.confirm(I18n.tr("Reset %1?", "settings pages: reset confirmation title, %1 is the page").arg(savedView.name), I18n.tr("Filters, sort and display options are reset.", "reset custom page confirmation"), I18n.tr("Reset", "button that restores the defaults"), () => UiConfig.updateSavedView(id, {
                    "options": {}
                }));
            return;
        }
        UiConfig.resetPageOptions(kind, itemId);
        if (sectionsKind !== "" && sectionsKind !== kind)
            UiConfig.resetPageOptions(sectionsKind, sectionsItemId);
    }

    // built the first time the options open, then kept: it takes about as long to build as the page itself
    // without a scrim only its shadow sets the sheet off the list behind it
    DC.ElevationShadow {
        readonly property DBottomSheet sheet: sheetLoader.item as DBottomSheet
        x: sheet ? (sheet.width - width) / 2 : 0
        y: sheet?.surfaceTop ?? 0
        width: sheet ? Math.min(sheet.maximumWidth, sheet.width) : 0
        height: sheet ? Math.max(0, sheet.height - y) : 0
        visible: sheet?.active ?? false
        level: Theme.elevationLevel2
        targetRadius: Theme.cornerRadiusXL
        targetColor: Theme.hostSurface
        shadowEnabled: Theme.elevationEnabled
    }

    KeptLoader {
        id: sheetLoader
        anchors.fill: parent
        sourceComponent: DBottomSheet {
            id: sheet
            opened: root.opened
            title: I18n.tr("Page options", "title of the sheet the pen button opens")
            // the list stays as it is behind the sheet; a scrim would also square off the window's corners
            scrimVisible: false
            surfaceColor: Theme.hostSurface
            topMargin: Math.round(root.height * 0.3)
            scrimRadius: PlayerMetrics.paneRadius
            readonly property var hostWindow: Window.window
            onDismissRequested: {
                if (root.standalone)
                    root.dismissed();
                else
                    Router.editing = false;
            }
            onActiveChanged: Router.showSheet(sheet, active)
            Component.onDestruction: Router.showSheet(sheet, false)

            readonly property EscapeLayer _escapeLayer: EscapeLayer {
                owner: sheet
                active: sheet.opened
                handlesKey: true
            }

            Column {
                width: parent.width
                spacing: Theme.spacingM

                SectionLabel {
                    visible: root.sections.length > 1
                    text: root.sectionsTitle
                }

                SettingsGroup {
                    visible: root.sections.length > 1

                    Repeater {
                        model: root.sections

                        SettingsToggleRow {
                            id: sectionRow
                            required property var modelData
                            required property int index
                            readonly property bool last: !modelData.hidden && root.shownSections === 1
                            text: UiConfig.sectionLabel(modelData.type)
                            description: last ? I18n.tr("At least one must stay visible", "page options: why the last shown tab or section can't be hidden") : ""
                            enabled: !last
                            checked: !modelData.hidden
                            onToggled: value => root.toggleSection(sectionRow.modelData.type, !value)
                        }
                    }
                }

                SectionLabel {
                    visible: root.linesEditable && root.lineChoices.length > 0
                    text: root.columnsList ? I18n.tr("Columns", "page options section: the columns of a track list") : I18n.tr("Info lines", "page options section: the facts shown under an item")
                }

                SettingsGroup {
                    visible: root.linesEditable && root.lineChoices.length > 0

                    Repeater {
                        model: root.linesEditable ? root.lineChoices : []

                        SettingsToggleRow {
                            id: lineRow
                            required property string modelData
                            text: UiConfig.lineLabel(modelData)
                            checked: root.lines.indexOf(modelData) >= 0
                            onToggled: value => root.setLine(lineRow.modelData, value)
                        }
                    }
                }

                SectionLabel {
                    visible: layoutGroup.firstRow !== null
                    text: I18n.tr("Layout", "page options section")
                }

                SettingsGroup {
                    id: layoutGroup

                    SettingsButtonGroupRow {
                        visible: root.coverChoice
                        text: I18n.tr("Cover and tracks", "page options: where the cover of an album or playlist page stands")
                        description: root.coverRoom ? "" : I18n.tr("Side by side needs a wider window.", "page options: why the cover still stands above the tracks")
                        model: [I18n.tr("Stacked", "page options: the cover above the tracks"), I18n.tr("Side by side", "page options: the cover beside the tracks")]
                        currentIndex: root.coverLayouts.indexOf(root.options.detailLayout)
                        onSelectionChanged: (index, selected) => {
                            if (selected)
                                root.apply({
                                    "detailLayout": root.coverLayouts[index]
                                });
                        }
                    }

                    SettingsButtonGroupRow {
                        visible: root.layoutChoices.length > 1
                        text: I18n.tr("Layout", "page options section")
                        model: root.layoutChoices
                        currentIndex: root.layoutChoices.findIndex(l => l.value === root.options.layout)
                        onSelectionChanged: (index, selected) => {
                            if (selected)
                                root.apply({
                                    "layout": root.layoutChoices[index].value
                                });
                        }
                    }

                    SettingsButtonGroupRow {
                        visible: root.options.layout === "grid" && root.layouts.indexOf("grid") >= 0
                        text: I18n.tr("Tile size", "page options section")
                        model: [I18n.tr("Small", "size option"), I18n.tr("Medium", "size option"), I18n.tr("Large", "size option")]
                        currentIndex: ["s", "m", "l"].indexOf(root.options.tileSize)
                        onSelectionChanged: (index, selected) => {
                            if (selected)
                                root.apply({
                                    "tileSize": ["s", "m", "l"][index]
                                });
                        }
                    }
                }

                SettingsGroup {
                    data: root.extra
                }

                SectionLabel {
                    visible: root.savedView !== null
                    text: I18n.tr("Custom page", "a custom page: page label, playback context")
                }

                SettingsGroup {
                    visible: root.savedView !== null

                    SettingsRow {
                        title: I18n.tr("Icon", "custom page option: the icon in the navigation")
                        iconName: root.savedView ? (UiConfig.pageIcons.find(i => i.value === (root.savedView.icon ?? "bookmark")) ?? UiConfig.pageIcons[0]).value : ""
                        clickable: true
                        showChevron: true
                        onClicked: (iconSheet.get() as PickerSheet).opened = true
                    }

                    SettingsRow {
                        title: I18n.tr("Rename page", "custom page action")
                        iconName: "edit"
                        clickable: true
                        onClicked: {
                            Router.editing = false;
                            root.renameRequested();
                        }
                    }

                    SettingsRow {
                        title: I18n.tr("Duplicate", "playlist menu action")
                        iconName: "content_copy"
                        clickable: true
                        onClicked: {
                            Router.editing = false;
                            root.duplicateRequested();
                        }
                    }

                    SettingsRow {
                        title: I18n.tr("Delete page", "custom page action")
                        iconName: "delete"
                        clickable: true
                        onClicked: {
                            Router.editing = false;
                            (deleteDialog.get() as ConfirmDialog).ask();
                        }
                    }
                }

                DButton {
                    text: I18n.tr("Reset", "button that restores the defaults")
                    backgroundColor: "transparent"
                    textColor: Theme.primary
                    onClicked: root.reset()
                }
            }
        }
    }

    OnDemand {
        id: iconSheet

        PickerSheet {
            parent: root
            sections: [
                {
                    "title": "",
                    "items": UiConfig.pageIcons.map(i => ({
                                "label": i.label,
                                "icon": i.value,
                                "value": i.value,
                                "done": false
                            }))
                }
            ]
            onPicked: value => UiConfig.updateSavedView(root.savedView.id, {
                    "icon": value
                })
        }
    }

    OnDemand {
        id: deleteDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Delete this page?", "delete custom page confirmation title")
            supportingText: I18n.tr("This will also remove its navigation entry and home shelf. No music is deleted.", "delete custom page confirmation")
            confirmText: I18n.tr("Delete", "confirm button that deletes an item")
            onConfirmed: root.deleteRequested()
        }
    }
}
