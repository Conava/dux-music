pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/NavFit.js" as NavFit

// The navigation rail with its menu button, Search and Settings, and the surface it opens over a narrow window's
// page. It fills the area the page stands in.
Item {
    id: rail
    objectName: "navRail"

    required property bool railNav
    required property bool compact
    // the pages' height, which decides the folding
    required property real pageHeight

    readonly property real currentWidth: labelRail.width
    readonly property bool folded: labelRail.fit.folded

    // The rail stands beside the page, or on a narrow window keeps its narrow place there and opens over the page
    // ("over"), which is never remembered. "" without a rail.
    readonly property string place: !railNav ? "" : compact ? "over" : "beside"
    // place once the rail has moved there; the rail lands there at its width instead of animating a resize
    property string placed: ""
    property bool moving: false
    onPlaceChanged: {
        moving = true;
        open = false;
        placed = place;
        moving = false;
    }
    readonly property bool over: placed === "over"
    property bool open: false
    readonly property bool labelsChosen: over ? open : SettingsData.railExpanded
    // the rail's width beside the page
    readonly property real railWidth: Theme.navigationRailWidth * (labelsChosen && !over ? 2 : 1)
    // 0 rail, 1 rail with labels
    property real mix: labelsChosen ? 1 : 0
    // a pick, or any other way to a page
    readonly property string shownRoute: Router.route
    onShownRouteChanged: open = false
    // a rail shows Search and Settings at its bottom, apart from the destinations; the bar keeps them as entries
    readonly property var railEntries: railPart(Router.navEntries)
    readonly property int railIndex: railEntries.indexOf(Router.navEntries[Router.navIndex])
    readonly property var railModel: UiConfig.entriesModel(railEntries)
    // Search as an entry, null while the header has the search field. From the whole list, which the rail's height
    // decides the folding of, so this can't depend on it.
    readonly property var searchEntry: UiConfig.shownNavigation.find(isSearch) ?? null
    readonly property bool searchSelected: searchEntry !== null && Router.navEntries[Router.navIndex]?.key === searchEntry.key
    readonly property var searchModel: UiConfig.entriesModel(searchEntry ? [searchEntry] : [])
    readonly property bool railSearchShown: railNav && searchEntry !== null
    // the room the rail keeps for Search: the entry as high as it gets with labels chosen, and the gap above it
    readonly property real railSearchRoom: railSearchShown ? (UiConfig.railLabels ? labelSearch.labelledHeight : labelSearch.plainHeight) + labelSearch.ringRoom * 2 + Theme.spacingL : 0
    // one Settings entry, whether or not the navigation holds one (it does only with the title bars off)
    readonly property var settingsModel: UiConfig.entriesModel([
        {
            "kind": "settings",
            "target": ""
        }
    ])

    function isSearch(entry) {
        return entry.kind === "page" && entry.target === "search";
    }

    function railPart(entries) {
        return entries.filter(e => e.kind !== "settings" && !isSearch(e));
    }

    // the arrows leave the pages for Search and come back from it, on the first or last page
    function focusSearchRail() {
        Router.openEntry(searchEntry);
        labelSearch.forceActiveFocus();
    }

    function focusPagesRail(direction) {
        const entry = railEntries[direction < 0 ? railEntries.length - 1 : 0];
        if (!entry)
            return;
        Router.openEntry(entry);
        labelRail.forceActiveFocus();
    }

    // the wide rail's Settings entry stands in for the button once the rail leaves its narrow width; the keyboard
    // focus goes along
    property bool settingsEntryShown: mix > 0
    function swapSettings() {
        const entry = mix > 0;
        if (entry === settingsEntryShown)
            return;
        const focused = (entry ? railSettings : labelSettings).activeFocus;
        settingsEntryShown = entry;
        if (focused)
            (entry ? labelSettings : railSettings).forceActiveFocus();
    }
    onMixChanged: swapSettings()

    // while a bar shows, this only remembers the rail's labels
    function toggleRailLabels() {
        if (over)
            open = !open;
        else
            SettingsData.railExpanded = !SettingsData.railExpanded;
    }

    // on the way to the wide rail the labels under the icons fade out first; the edge then uncovers the labels beside them
    Behavior on mix {
        enabled: Theme.animationsEnabled && rail.railNav && !rail.moving
        SequentialAnimation {
            PauseAnimation {
                duration: rail.labelsChosen ? Theme.expressiveDurations.expressiveFastEffects : 0
            }
            NumberAnimation {
                duration: Theme.expressiveDurations.large
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasized
            }
        }
    }

    readonly property EscapeLayer _railLayer: EscapeLayer {
        owner: labelRail
        active: rail.open
        onEscaped: rail.open = false
    }

    // the menu button stays put on the rail's centre line, with the destinations' icons below it
    Column {
        id: railTop
        visible: rail.railNav
        x: I18n.isRtl ? parent.width - width : 0
        width: labelRail.implicitWidth
        height: rail.railNav ? implicitHeight + Theme.spacingM : 0
        z: 2

        DIconButton {
            id: railMenu
            objectName: "railMenu"
            readonly property real start: (Theme.navigationRailWidth - width) / 2
            x: I18n.isRtl ? railTop.width - start - width : start
            iconName: rail.labelsChosen ? "menu_open" : "menu"
            iconColor: Theme.hostTextVariant
            rotation: I18n.isRtl ? 180 : 0
            Accessible.role: Accessible.Button
            Accessible.name: I18n.tr("Show labels", "rail menu button")
            Accessible.checkable: true
            Accessible.checked: rail.labelsChosen
            onClicked: rail.toggleRailLabels()
        }
    }

    DExpandedRail {
        id: labelRail
        objectName: "railDestinations"
        z: 2
        // the height once a sliding player has its place
        readonly property var fit: NavFit.rail(rail.railPart(UiConfig.shownNavigation), rail.railPart(UiConfig.foldedNavigation), UiConfig.railLabels, rail.pageHeight - railTop.height - labelSettings.height - rail.railSearchRoom, {
            "entry": plainHeight,
            "labelled": labelledHeight,
            "spacing": entrySpacing,
            "ends": ringRoom * 2
        })
        collapsedLabels: fit.labels
        visible: rail.railNav
        anchors.left: parent.left
        anchors.top: railTop.bottom
        anchors.bottom: labelSearch.top
        anchors.bottomMargin: rail.railSearchShown ? Theme.spacingL : 0
        width: implicitWidth
        mutedColor: Theme.hostTextVariant
        selectedLabelColor: Theme.hostSelectedText
        pillColor: Theme.hostSelectedContainer
        expansion: rail.mix
        expanded: rail.labelsChosen
        model: rail.railModel
        currentIndex: rail.railIndex
        // the arrows go on to Search past the last page, which then no longer wraps
        wrapping: !rail.railSearchShown
        onEdged: direction => rail.focusSearchRail()
        onActivated: index => {
            rail.open = false;
            Router.openEntry(rail.railEntries[index]);
        }
    }

    // Search stands above Settings, apart from the pages; it comes and goes without moving them
    DExpandedRail {
        id: labelSearch
        objectName: "railSearchEntry"
        z: 2
        visible: rail.railSearchShown
        anchors.left: parent.left
        anchors.bottom: labelSettings.top
        width: implicitWidth
        height: rail.railSearchShown ? (collapsedLabels ? labelledHeight : plainHeight) + ringRoom * 2 : 0
        collapsedLabels: labelRail.fit.labels
        mutedColor: Theme.hostTextVariant
        selectedLabelColor: Theme.hostSelectedText
        pillColor: Theme.hostSelectedContainer
        expansion: rail.mix
        expanded: rail.labelsChosen
        model: rail.searchModel
        currentIndex: rail.searchSelected ? 0 : -1
        wrapping: false
        onEdged: direction => rail.focusPagesRail(direction)
        onActivated: {
            rail.open = false;
            Router.openEntry(rail.searchEntry);
        }
    }

    // Settings apart from the pages; it opens its own window, so it never shows as selected. The button
    // stands in for the narrow rail and swaps with the entry while the rail is wider, on the same spot.
    DExpandedRail {
        id: labelSettings
        objectName: "railSettingsEntry"
        z: 2
        visible: rail.railNav && rail.settingsEntryShown
        Accessible.role: Accessible.Button
        Accessible.name: railSettings.tooltipText
        anchors.left: parent.left
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.windowInset
        width: implicitWidth
        height: Theme.navigationHeight + ringRoom * 2
        collapsedLabels: false
        mutedColor: Theme.hostTextVariant
        selectedLabelColor: Theme.hostSelectedText
        pillColor: Theme.hostSelectedContainer
        expansion: rail.mix
        expanded: rail.labelsChosen
        model: rail.settingsModel
        onActivated: Router.openSettings("")
    }

    // a one-entry rail can't be activated from the keyboard while nothing is selected
    DIconButton {
        id: railSettings
        objectName: "railSettings"
        z: 2
        readonly property real start: (Theme.navigationRailWidth - width) / 2
        visible: rail.railNav && !rail.settingsEntryShown
        x: I18n.isRtl ? parent.width - start - width : start
        Accessible.role: Accessible.Button
        Accessible.name: tooltipText
        anchors.verticalCenter: labelSettings.verticalCenter
        iconName: "settings"
        iconColor: Theme.hostTextVariant
        tooltipText: I18n.tr("Settings", "the settings window")
        tooltipSide: I18n.isRtl ? "left" : "right"
        onClicked: Router.openSettings("")
    }

    // the narrow window's rail opened over the page: what it covers, then the surface it stands on
    Rectangle {
        objectName: "railScrim"
        anchors.fill: parent
        anchors.leftMargin: rail.railWidth
        anchors.rightMargin: Theme.windowInset
        anchors.bottomMargin: Theme.windowInset
        z: 1
        visible: rail.over && rail.mix > 0
        radius: PlayerMetrics.paneRadius
        color: Theme.scrimColor
        opacity: Theme.scrimAlpha * rail.mix

        MouseArea {
            anchors.fill: parent
            enabled: rail.open
            hoverEnabled: true
            onClicked: rail.open = false
            onWheel: wheel => wheel.accepted = true
        }
    }

    Rectangle {
        objectName: "railSurface"
        anchors.left: parent.left
        anchors.top: parent.top
        // an edge above the menu button, over the header's free end
        anchors.topMargin: -Theme.windowInset
        anchors.bottom: parent.bottom
        z: 1
        width: labelRail.width
        visible: rail.over && rail.mix > 0
        topLeftRadius: I18n.isRtl ? PlayerMetrics.paneRadius : 0
        bottomLeftRadius: topLeftRadius
        topRightRadius: I18n.isRtl ? 0 : PlayerMetrics.paneRadius
        bottomRightRadius: topRightRadius
        color: Theme.hostChipSurface
        opacity: Math.min(1, rail.mix / PlayerMetrics.railSurfaceShare)

        // the page under it gets no clicks, hovers or wheel turns
        MouseArea {
            anchors.fill: parent
            hoverEnabled: true
            onWheel: wheel => wheel.accepted = true
        }
    }
}
