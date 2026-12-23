pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets

Item {
    id: root

    // "" for the overview, a server library id for its cached tracks, "excluded:<id>" for its excluded ones;
    // openSubView also takes "library:<id>", the overview with that library's Cached tracks row in view
    property string subPage: ""
    // the settings search reading a sub-page: it fetches nothing
    property bool quiet: false
    readonly property var servers: CatalogService.libraries.filter(l => CatalogService.isRemote(l.id))
    readonly property var subViews: servers.map(l => l.id)
    readonly property string noServerReason: I18n.tr("Add a server or YouTube Music library first.", "why the offline settings are hidden")
    readonly property var ruleKinds: ["everything", "favorites", "played", "mostPlayed", "playlist", "album", "artist"]
    // General adds rules for all servers, and local playlists
    readonly property var generalKinds: ["everything", "favorites", "played", "mostPlayed"].filter(k => servers.some(l => l.enabled && supports(l.id, k))).concat(["playlist"])
    // the scope Add rule was opened for: a server library, "" for all servers
    property string addScope: ""
    readonly property string excludedPrefix: "excluded:"
    readonly property string libraryPrefix: "library:"
    readonly property string subTitle: subPage === "" ? "" : subPage.startsWith(excludedPrefix) ? I18n.tr("Excluded tracks", "tracks no rule may cache") : I18n.tr("Cached tracks", "library offline overview section")
    // the card to bring into view, polled while the page lays out until it stays put
    property string revealLibrary: ""
    property int revealTries: 0
    property real revealLastY: -1
    readonly property int revealPollInterval: 50
    readonly property int revealMaxTries: 20
    readonly property real gigabyte: 1e9

    readonly property int saveLibraryCount: CatalogService.libraries.filter(l => l.enabled && OnlineCatalogService.saveCapable(l.id)).length
    // save rules removed with an Undo toast pending, by id
    property var hiddenSaveRules: ({})
    readonly property var saveRules: SaveService.rules.filter(r => !hiddenSaveRules[r.id])
    readonly property var keepRules: subPage === "" ? SettingsService.cacheRules() : []

    CacheWatch {
        active: root.visible && root.enabled && !root.quiet && (root.Window.window?.visible ?? false)
    }

    function supports(libraryId, kind) {
        const cap = SettingsService.ruleCapability(kind);
        const online = ["album", "artist", "playlist"].indexOf(kind) >= 0 && CatalogService.hasCapability(libraryId, "onlineCatalog");
        return cap === "" || online || CatalogService.hasCapability(libraryId, cap);
    }

    function libraryKinds(libraryId) {
        return ruleKinds.filter(k => supports(libraryId, k));
    }

    // the rule kinds offered by Add rule; a playlist, album or artist is picked next
    function kindLabel(kind) {
        switch (kind) {
        case "playlist":
            return I18n.tr("Playlist…", "offline rule kind that asks which playlist");
        case "album":
            return I18n.tr("Album…", "offline rule kind that asks which album");
        case "artist":
            return I18n.tr("Artist…", "offline rule kind that asks which artist");
        }
        return Phrases.offlineRule(kind);
    }

    // local playlists have library ""
    function ruleLabel(rule) {
        return Phrases.offlineRule(rule.kind, (rule.library ?? "") + ":" + rule.id, rule.name || rule.id);
    }

    function ruleIcon(kind) {
        switch (kind) {
        case "everything":
            return "select_all";
        case "favorites":
            return "favorite";
        case "played":
            return "history";
        case "mostPlayed":
            return "trending_up";
        case "playlist":
            return "queue_music";
        case "album":
            return "album";
        }
        return "artist";
    }

    // where a rule applies: a local playlist, every server, or one library (named only when there are several)
    function ruleScope(rule) {
        if (rule.local)
            return I18n.tr("Local playlist", "playlist kind label");
        if ((rule.library ?? "") === "")
            return I18n.tr("All servers", "offline rule scope: every server library");
        return servers.length > 1 ? CatalogService.libraryName(rule.library) : "";
    }

    function limitText(limit) {
        return (limit?.bytes ?? 0) > 0 ? Phrases.size(limit.bytes) : Phrases.tracks(limit?.songs ?? 0);
    }

    // what a rule holds: "412 tracks · 1.6 GB", "400 of 412 tracks · 1.6 GB"; dynamic rules lead with their limit
    function ruleFacts(rule) {
        const held = rule.cached < rule.tracks ? I18n.tr("%1 of %2", "offline rule progress: cached of all, %2 is a track count").arg(rule.cached).arg(Phrases.tracks(rule.tracks)) : Phrases.tracks(rule.cached);
        const facts = Phrases.join(held, Phrases.size(rule.size ?? 0));
        if (rule.kind === "played" || rule.kind === "mostPlayed")
            return Phrases.join(I18n.tr("Limit %1", "dynamic offline rule, %1 is its limit").arg(limitText(rule.limit)), facts);
        return facts;
    }

    function addItem(scope, kind) {
        return {
            "label": kindLabel(kind),
            "icon": ruleIcon(kind),
            "value": scope + "|" + kind
        };
    }

    function addRule(kind) {
        switch (kind) {
        case "playlist":
        case "album":
        case "artist":
            (itemPicker.get() as OfflineItemPicker).open(kind, addScope);
            return;
        }
        (ruleDialog.get() as OfflineRuleDialog).open(null, kind, addScope);
    }

    // The removal waits for the Undo toast; meanwhile the rule is hidden.
    function removeRule(rule) {
        const label = ruleLabel(rule);
        const library = rule.library ?? "";
        SettingsService.hideRule(library, rule.key, true);
        Router.offerUndo(I18n.tr("Removed %1", "toast after removing an offline rule, %1 is the rule").arg(label), () => SettingsService.hideRule(library, rule.key, false), done => SettingsService.removeCacheRule(library, rule.kind, rule.id, () => {
                SettingsService.hideRule(library, rule.key, false);
                done?.();
            }));
    }

    function openSubView(id, quiet) {
        root.quiet = quiet === true;
        if (!id.startsWith(libraryPrefix)) {
            subPage = id;
            return;
        }
        subPage = "";
        revealLibrary = id.substring(libraryPrefix.length);
        revealTries = 0;
        revealLastY = -1;
        revealTimer.restart();
    }

    // the settings search reads and opens the rows of the cached tracks' page
    property bool buildAll: false
    onBuildAllChanged: downloadedTracks.active = true
    onSubPageChanged: {
        if (subPage !== "")
            downloadedTracks.active = true;
    }

    function goBack() {
        openSubView("", false);
    }

    function revealCard() {
        const card = keptRows.itemAt(servers.findIndex(l => l.id === revealLibrary));
        if (++revealTries >= revealMaxTries)
            revealTimer.stop();
        if (!card)
            return;
        const y = card.mapToItem(page.contentItem, 0, 0).y;
        page.revealRange(y, y + card.height);
        if (y === revealLastY)
            revealTimer.stop();
        revealLastY = y;
    }

    PathPicker {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "save"
        folderMode: true
        onFileSelected: path => SaveService.setLocation({
                "folder": path
            })
    }

    SettingsPage {
        id: page
        anchors.fill: parent

        SettingsPageIntro {
            visible: root.servers.length === 0 && !SaveService.available
            text: I18n.tr("Add a server or YouTube Music library to cache or download its tracks.", "downloads settings page without a server library")
        }

        SettingsCard {
            visible: root.subPage === "" && root.servers.length > 0
            unavailableReason: root.noServerReason
            title: I18n.tr("Cache", "downloads settings section: copies stored in the app")
            description: I18n.tr("Stored in the app for offline playback.", "downloads settings section: what the cache does")

            SettingsRow {
                title: I18n.tr("Space used", "offline storage usage row")
                keywords: "keep on this device offline download storage disk"
                subtitle: I18n.tr("%1 of %2", "storage usage: used of limit").arg(Phrases.size(SettingsService.cache.used ?? 0)).arg(Phrases.size(SettingsService.cache.limit ?? 0))
                iconName: "hard_drive"

                body: Rectangle {
                    width: parent.width
                    height: SettingsMetrics.usageBarHeight
                    radius: Theme.fullRadius(width, height)
                    color: Theme.secondaryContainer
                    Accessible.role: Accessible.ProgressBar
                    Accessible.name: I18n.tr("Space used", "offline storage usage row")

                    Rectangle {
                        width: parent.width * Math.min(1, (SettingsService.cache.used ?? 0) / Math.max(1, SettingsService.cache.limit ?? 0))
                        height: parent.height
                        radius: parent.radius
                        color: SettingsService.cache.full || SettingsService.cache.pinnedOverLimit ? Theme.error : Theme.primary
                    }
                }
            }

            SettingsRow {
                visible: SettingsService.cache.pinnedOverLimit === true || SettingsService.cache.full === true
                searchable: false
                title: SettingsService.cache.pinnedOverLimit ? I18n.tr("Cached tracks exceed the size limit", "offline warning title") : I18n.tr("Cache is full", "offline warning title")
                subtitle: SettingsService.cache.pinnedOverLimit ? I18n.tr("Cached tracks use %1, over the %2 limit. Caching is paused.", "offline warning: pinned songs exceed the size limit").arg(Phrases.size(SettingsService.cache.pinned ?? 0)).arg(Phrases.size(SettingsService.cache.limit ?? 0)) : I18n.tr("Caching is paused. Raise the size limit or remove a rule.", "offline warning: the cache is full")
                subtitleColor: Theme.error
                iconName: "warning"
                iconColor: Theme.error
            }

            SettingsRow {
                visible: (SettingsService.cache.waiting ?? "") !== ""
                searchable: false
                title: I18n.tr("Caching paused", "state of caching tracks")
                subtitle: Phrases.waiting(SettingsService.cache.waiting ?? "")
                iconName: "schedule"
            }

            SettingsSliderRow {
                text: I18n.tr("Size limit", "offline storage limit slider")
                keywords: "keep offline download storage disk"
                description: I18n.tr("Recently played and Most played tracks are removed first.", "offline storage limit description")
                // fine steps where a gigabyte matters; the saved size is always one of the stops
                stops: {
                    const sizes = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 16, 18, 20, 25, 30, 35, 40, 45, 50, 60, 70, 80, 90, 100, 125, 150, 175, 200];
                    if (value > 0 && sizes.indexOf(value) < 0)
                        sizes.push(value);
                    return sizes.sort((a, b) => a - b);
                }
                minimum: 0
                maximum: stops.length - 1
                unit: I18n.tr(" GB", "unit suffix for gigabytes with a space")
                value: Math.round((SettingsService.cache.limit ?? 0) / root.gigabyte)
                onSliderDragFinished: finalValue => SettingsService.setCacheLimit(finalValue * root.gigabyte / 1e6)
            }

            SettingsToggleRow {
                text: I18n.tr("Cache on metered connections", "offline setting: cache tracks on a metered connection")
                keywords: "keep offline mobile data download"
                checked: SettingsService.settings.prefetchOnMetered
                onToggled: value => SettingsService.setSetting("prefetchOnMetered", value)
            }

            SettingsRow {
                title: I18n.tr("Remove all cached tracks", "offline action")
                keywords: "kept offline delete clear download"
                subtitle: (SettingsService.cache.count ?? 0) > 0 ? I18n.tr("Rules and downloaded files stay.", "offline clear action description") : I18n.tr("No cached tracks", "why clearing the cache is disabled")
                iconName: "delete_sweep"

                DButton {
                    anchors.verticalCenter: parent.verticalCenter
                    text: I18n.tr("Remove", "button that removes an item")
                    backgroundColor: Theme.secondaryContainer
                    textColor: Theme.onSecondaryContainer
                    enabled: (SettingsService.cache.count ?? 0) > 0
                    onClicked: SettingsService.clearCache("")
                }
            }
        }

        Column {
            // read by the settings search
            property string unavailableReason: root.noServerReason
            width: parent.width
            visible: root.subPage === "" && root.servers.length > 0

            SectionLabel {
                id: keepLabel
                text: I18n.tr("Cache automatically", "downloads settings section: rules that cache tracks")
                keywords: "add rule keep offline"
                actions: SectionAddButton {
                    accessibleName: Phrases.named(I18n.tr("Add rule", "offline action that caches more of a library"), keepLabel.text)
                    onClicked: addSheet.opened = true
                }
            }

            SettingsGroup {
                Repeater {
                    model: root.keepRules

                    RuleRow {
                        subtitle: Phrases.joinAll([root.ruleScope(modelData), root.ruleFacts(modelData)])
                    }
                }

                SettingsEmptyRow {
                    visible: root.keepRules.length === 0
                    title: I18n.tr("No rules", "empty list of offline rules")
                }
            }

            Item {
                width: parent.width
                height: Theme.spacingM
            }

            SettingsGroup {
                Repeater {
                    id: keptRows
                    model: root.subPage === "" ? root.servers : []

                    SettingsRow {
                        id: keptRow
                        required property var modelData
                        readonly property var usage: SettingsService.cacheLibrary(modelData.id)
                        title: root.servers.length > 1 ? Phrases.join(I18n.tr("Cached tracks", "library offline overview section"), modelData.name) : I18n.tr("Cached tracks", "library offline overview section")
                        searchable: false
                        subtitle: modelData.enabled ? Phrases.join(Phrases.tracks(usage.count ?? 0), Phrases.size(usage.used ?? 0)) : I18n.tr("Turned off in settings", "library card status")
                        iconName: "offline_pin"
                        showChevron: true
                        clickable: true
                        onClicked: root.openSubView(modelData.id, false)
                    }
                }

                Repeater {
                    model: root.subPage === "" ? root.servers.filter(l => (SettingsService.cacheLibrary(l.id).excluded ?? 0) > 0) : []

                    SettingsRow {
                        id: excludedRow
                        required property var modelData
                        title: root.servers.length > 1 ? Phrases.join(I18n.tr("Excluded tracks", "tracks no rule may cache"), modelData.name) : I18n.tr("Excluded tracks", "tracks no rule may cache")
                        searchable: false
                        subtitle: Phrases.tracks(SettingsService.cacheLibrary(modelData.id).excluded ?? 0)
                        iconName: "block"
                        showChevron: true
                        clickable: true
                        onClicked: root.openSubView(root.excludedPrefix + modelData.id, false)
                    }
                }
            }
        }

        SettingsCard {
            visible: root.subPage === "" && SaveService.available
            unavailableReason: root.noServerReason
            title: I18n.tr("Download to folder", "downloads settings section: tracks written as files")
            description: I18n.tr("Music files for any app or device.", "downloads settings section: what Download to folder does")

            SettingsButtonGroupRow {
                text: I18n.tr("Download location", "Download to folder setting: where the files go")
                keywords: "save to folder ask export files"
                model: [I18n.tr("Ask every time", "Download location option"), I18n.tr("Always the same folder", "Download location option")]
                currentIndex: SaveService.location.mode === "folder" ? 1 : 0
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SaveService.setLocation({
                            "mode": index === 1 ? "folder" : "ask"
                        });
                }
            }

            SettingsRow {
                id: folderRow
                readonly property bool fixed: SaveService.location.mode === "folder"
                title: I18n.tr("Folder", "library dialog folder field")
                keywords: "save change"
                subtitle: fixed ? FilesService.label(SaveService.location.folder) : I18n.tr("Turn on Always the same folder first.", "why the Folder setting is disabled")
                iconName: "folder"
                opacity: fixed ? 1 : Theme.disabledOpacity

                DActionButton {
                    anchors.verticalCenter: parent.verticalCenter
                    enabled: folderRow.fixed
                    iconName: "folder_open"
                    tooltipText: I18n.tr("Open folder", "button that shows a folder in the file manager")
                    Accessible.name: tooltipText
                    onClicked: SaveService.openFolder(null)
                }

                DButton {
                    anchors.verticalCenter: parent.verticalCenter
                    enabled: folderRow.fixed
                    text: I18n.tr("Change", "button that changes a setting's folder")
                    backgroundColor: Theme.secondaryContainer
                    textColor: Theme.onSecondaryContainer
                    onClicked: {
                        // one left open sits behind this window, so it is closed first to come back on top
                        if (folderPicker.visible) {
                            folderPicker.close();
                            Qt.callLater(() => folderPicker.open());
                        } else {
                            folderPicker.open();
                        }
                    }
                }
            }

            SettingsButtonGroupRow {
                visible: SaveService.formatAvailable
                text: I18n.tr("YouTube Music file format", "Download to folder setting: the codec of YouTube Music files")
                keywords: "save opus aac m4a codec"
                model: [I18n.tr("Opus", "audio file format"), I18n.tr("AAC", "audio file format")]
                currentIndex: SaveService.format === "aac" ? 1 : 0
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SaveService.setFormat(index === 1 ? "aac" : "opus");
                }
            }

            SettingsRow {
                readonly property string waiting: SaveService.running?.waiting ?? ""
                visible: SaveService.running !== null
                searchable: false
                title: waiting !== "" ? I18n.tr("Downloading paused", "state of downloading tracks to a folder") : I18n.tr("Downloading tracks", "state of downloading tracks to a folder")
                subtitle: Phrases.joinAll([I18n.tr("%1 of %2", "storage usage: used of limit").arg(SaveService.running?.done ?? 0).arg(SaveService.running?.total ?? 0), waiting !== "" ? Phrases.waiting(waiting) : ""])
                iconName: waiting !== "" ? "schedule" : "download"
            }
        }

        Column {
            // read by the settings search
            property string unavailableReason: I18n.tr("Add a server or YouTube Music library first.", "why the offline settings are hidden")
            width: parent.width
            visible: root.subPage === "" && SaveService.available

            SectionLabel {
                id: saveLabel
                text: I18n.tr("Download automatically", "downloads settings section: rules that download tracks to folders")
                keywords: "add rule save"
                actions: SectionAddButton {
                    accessibleName: Phrases.named(I18n.tr("Add rule", "offline action that caches more of a library"), saveLabel.text)
                    onClicked: (saveRuleDialog.get() as SaveRuleDialog).add()
                }
            }

            SettingsGroup {
                Repeater {
                    model: root.saveRules

                    SaveRuleRow {}
                }

                SettingsEmptyRow {
                    visible: root.saveRules.length === 0
                    title: I18n.tr("No rules", "empty list of offline rules")
                }
            }
        }

        // built for the first list opened, then kept
        Loader {
            id: downloadedTracks
            width: parent.width
            visible: root.subPage !== ""
            active: false
            sourceComponent: DownloadedTracks {
                excludedOnly: root.subPage.startsWith(root.excludedPrefix)
                libraryId: excludedOnly ? root.subPage.substring(root.excludedPrefix.length) : root.subPage
                flickable: page
                quiet: root.quiet
            }
        }
    }

    function saveRuleLabel(rule) {
        switch (rule.kind) {
        case "favorites":
            return I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature");
        case "everything":
            return I18n.tr("Whole library", "download rule: every track of a library");
        case "playlist":
            return Phrases.join(I18n.tr("Playlist", "home shelf source kind"), rule.name || rule.itemId);
        case "album":
            return Phrases.join(I18n.tr("Album", "an album: page label, list column, ReplayGain mode"), rule.name || rule.itemId);
        }
        return Phrases.join(I18n.tr("Artist", "track list column"), rule.name || rule.itemId);
    }

    function saveRuleIcon(kind) {
        switch (kind) {
        case "favorites":
            return "favorite";
        case "everything":
            return "select_all";
        case "playlist":
            return "queue_music";
        case "album":
            return "album";
        }
        return "artist";
    }

    // Like removeRule: a toast with Undo holds the removal back
    function removeSaveRule(rule) {
        const label = saveRuleLabel(rule);
        const hide = hidden => {
            const next = Object.assign({}, hiddenSaveRules);
            if (hidden)
                next[rule.id] = true;
            else
                delete next[rule.id];
            hiddenSaveRules = next;
        };
        hide(true);
        Router.offerUndo(I18n.tr("Removed %1", "toast after removing an offline rule, %1 is the rule").arg(label), () => hide(false), done => {
            SaveService.removeRule(rule.id);
            hide(false);
            done?.();
        });
    }

    component SaveRuleRow: SettingsRow {
        id: saveRow
        required property var modelData

        title: root.saveRuleLabel(modelData)
        subtitle: root.saveLibraryCount > 1 ? Phrases.join(CatalogService.libraryName(modelData.library), FilesService.label(modelData.folder)) : FilesService.label(modelData.folder)
        searchable: false
        iconName: root.saveRuleIcon(modelData.kind)

        DActionButton {
            anchors.verticalCenter: parent.verticalCenter
            iconName: "close"
            tooltipText: I18n.tr("Remove", "button that removes an item")
            Accessible.name: Phrases.named(tooltipText, saveRow.title)
            onClicked: root.removeSaveRule(saveRow.modelData)
        }
    }

    component RuleRow: SettingsRow {
        id: ruleRow
        required property var modelData
        // the kinds whose scope or limit can change
        readonly property bool editable: !modelData.local && ["everything", "favorites", "played", "mostPlayed"].indexOf(modelData.kind) >= 0

        title: root.ruleLabel(modelData)
        searchable: false
        iconName: root.ruleIcon(modelData.kind)
        clickable: editable
        onClicked: (ruleDialog.get() as OfflineRuleDialog).open(modelData, modelData.kind, "")

        DActionButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: ruleRow.editable
            iconName: "edit"
            tooltipText: I18n.tr("Edit", "offline rule action: change its scope or limit")
            Accessible.name: Phrases.named(tooltipText, ruleRow.title)
            onClicked: ruleRow.clicked()
        }

        DActionButton {
            anchors.verticalCenter: parent.verticalCenter
            iconName: "close"
            tooltipText: I18n.tr("Remove", "button that removes an item")
            Accessible.name: Phrases.named(tooltipText, ruleRow.title)
            onClicked: root.removeRule(ruleRow.modelData)
        }
    }

    Timer {
        id: revealTimer
        interval: root.revealPollInterval
        repeat: true
        onTriggered: root.revealCard()
    }

    OnDemand {
        id: saveRuleDialog

        SaveRuleDialog {
            host: root
        }
    }

    // one section for all servers and one per library, each with the kinds it supports; a value is "scope|kind"
    PickerSheet {
        id: addSheet
        title: I18n.tr("Add rule", "offline action that caches more of a library")
        sections: [
            {
                "title": I18n.tr("All servers", "offline rule scope: every server library"),
                "items": root.generalKinds.map(k => root.addItem("", k))
            }
        ].concat(root.servers.filter(l => l.enabled).map(l => ({
                    "title": l.name,
                    "items": root.libraryKinds(l.id).map(k => root.addItem(l.id, k))
                })))
        onPicked: value => {
            const cut = value.indexOf("|");
            root.addScope = value.substring(0, cut);
            root.addRule(value.substring(cut + 1));
        }
    }

    OnDemand {
        id: ruleDialog

        OfflineRuleDialog {
            host: root
        }
    }

    OnDemand {
        id: itemPicker

        OfflineItemPicker {
            host: root
        }
    }
}
