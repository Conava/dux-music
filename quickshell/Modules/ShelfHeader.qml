import QtQuick
import QtQuick.Window
import qs.Common
import qs.DCommon.Widgets

// A shelf's title row: the title (a link to the full page when seeAll is set), the trailing items, the carousel's
// page arrows and Shuffle. Bleeds into the page padding like the tiles below it.
Item {
    id: root

    property string title
    // [page, id] or [page, id, Library tab to show first]; null makes the title plain text
    property var seeAll: null
    property bool shuffleShown: false
    // keeps the height the Shuffle button gives, before it shows
    property bool reserveShuffle: false
    // a pill after the title that names where the shelf comes from; "" shows none
    property string tagText: ""
    property string tagIcon: ""
    // items placed before the page arrows
    property alias trailing: trailingSlot.data
    signal shuffleRequested

    // the row the arrows page; null shows no arrows
    property DHorizontalList carousel: null
    // distance between two tiles, so a page keeps the next tile in view
    property real tileStep: 0

    readonly property real maxX: carousel ? Math.max(carousel.originX, carousel.contentWidth - carousel.width + carousel.originX) : 0
    readonly property bool arrowsShown: carousel !== null && carousel.contentWidth > carousel.width && (Window.width ?? 0) >= PlayerMetrics.compactBreakpoint
    readonly property real titleHeight: Math.max(Theme.buttonHeightXS, titleText.implicitHeight + Theme.spacingXS)

    // a mirrored row starts at its highest contentX and ends at the lowest
    readonly property bool atStart: carousel !== null && (I18n.isRtl ? carousel.contentX >= maxX - 1 : carousel.contentX <= carousel.originX + 1)
    readonly property bool atEnd: carousel !== null && (I18n.isRtl ? carousel.contentX <= carousel.originX + 1 : carousel.contentX >= maxX - 1)

    // direction is 1 toward the row's end, -1 toward its start
    function page(direction) {
        const sign = I18n.isRtl ? -1 : 1;
        const target = Math.max(carousel.originX, Math.min(maxX, carousel.contentX + sign * direction * Math.max(tileStep, carousel.width - tileStep)));
        slide.stop();
        if (!Theme.animationsEnabled) {
            carousel.contentX = target;
            return;
        }
        slide.to = target;
        slide.start();
    }

    x: -Theme.spacingS
    width: (parent?.width ?? 0) + Theme.spacingS * 2
    height: Math.max(titleHeight, buttons.height, reserveShuffle ? Theme.buttonHeightS : 0)

    NumberAnimation {
        id: slide
        target: root.carousel
        property: "contentX"
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasized
    }

    // a drag or the wheel takes the row over from a page in progress
    Connections {
        target: root.carousel
        function onMovementStarted() {
            slide.stop();
        }
        function onUserScrolled() {
            slide.stop();
        }
    }

    StyledButton {
        id: titleLink
        visible: root.seeAll !== null
        anchors.left: parent.left
        anchors.verticalCenter: parent.verticalCenter
        width: titleRow.implicitWidth + Theme.spacingS * 2
        height: root.titleHeight
        radius: Theme.fullRadius(width, height)
        color: "transparent"
        Accessible.role: Accessible.Link
        Accessible.name: I18n.tr("%1, see all", "home shelf title link").arg(root.title)
        onClicked: link.open(root.seeAll)

        SeeAllTarget {
            id: link
        }

        StateLayer {
            control: titleLink
            stateColor: Theme.onSurface
        }

        Row {
            id: titleRow
            anchors.centerIn: parent
            spacing: Theme.spacingXXS

            StyledText {
                id: titleText
                anchors.verticalCenter: parent.verticalCenter
                text: root.title
                font.pixelSize: PlayerMetrics.shelfTitleSize
                font.weight: Theme.fontWeightBold
                color: Theme.surfaceText
            }

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: "chevron_right"
                rotation: I18n.isRtl ? 180 : 0
                size: Theme.iconSize
                color: Theme.surfaceText
            }
        }
    }

    StyledText {
        id: plainTitle
        visible: root.seeAll === null
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingS
        anchors.verticalCenter: parent.verticalCenter
        width: Math.min(implicitWidth, root.width - Theme.spacingS * 2 - (buttons.width > 0 ? buttons.width + Theme.spacingS : 0))
        wrapMode: Text.NoWrap
        text: root.title
        font.pixelSize: PlayerMetrics.shelfTitleSize
        font.weight: Theme.fontWeightBold
        color: Theme.surfaceText
    }

    Rectangle {
        id: tag
        readonly property real titleEnd: titleLink.visible ? titleLink.width : Theme.spacingS + plainTitle.width
        readonly property real room: root.width - titleEnd - Theme.spacingS * 3 - (buttons.width > 0 ? buttons.width + Theme.spacingS : 0)
        // a tag that can't show its icon and a few letters is left out
        visible: root.tagText !== "" && room >= height * 2
        anchors.left: titleLink.visible ? titleLink.right : plainTitle.right
        anchors.leftMargin: Theme.spacingS
        anchors.verticalCenter: parent.verticalCenter
        readonly property real iconPart: root.tagIcon !== "" ? Theme.iconSizeMedium + Theme.spacingXS : 0
        width: Math.min(iconPart + tagLabel.implicitWidth + Theme.spacingM * 2, room)
        height: Theme.buttonHeightXS
        radius: Theme.fullRadius(width, height)
        color: Theme.chipSurfaceNested
        Accessible.role: Accessible.StaticText
        Accessible.name: root.tagText

        Row {
            x: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXS

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.tagIcon !== ""
                name: root.tagIcon
                filled: true
                size: Theme.iconSizeMedium
                color: Theme.primary
            }

            StyledText {
                id: tagLabel
                anchors.verticalCenter: parent.verticalCenter
                width: Math.max(0, tag.width - tag.iconPart - Theme.spacingM * 2)
                text: root.tagText
                font.pixelSize: Theme.fontSizeSmall
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
            }
        }
    }

    Row {
        id: buttons
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingS
        anchors.verticalCenter: parent.verticalCenter
        spacing: Theme.spacingXS

        Row {
            id: trailingSlot
            // no visible binding: a hidden slot hides its children, so visibleChildren would never fill; a Row skips
            // it while it has no width
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXS
        }

        DIconButton {
            objectName: "shelfPrev"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.arrowsShown
            buttonSize: Theme.buttonHeightXS
            widthMode: "narrow"
            iconName: I18n.isRtl ? "chevron_right" : "chevron_left"
            variant: "tonal"
            enabled: root.carousel !== null && !root.atStart
            tooltipText: I18n.tr("Previous", "home shelf arrow")
            Accessible.name: tooltipText
            onClicked: root.page(-1)
        }

        DIconButton {
            objectName: "shelfNext"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.arrowsShown
            buttonSize: Theme.buttonHeightXS
            widthMode: "narrow"
            iconName: I18n.isRtl ? "chevron_left" : "chevron_right"
            variant: "tonal"
            enabled: root.carousel !== null && !root.atEnd
            tooltipText: I18n.tr("Next", "home shelf arrow")
            Accessible.name: tooltipText
            onClicked: root.page(1)
        }

        DIconButton {
            id: shuffle
            anchors.verticalCenter: parent.verticalCenter
            visible: root.shuffleShown
            iconName: "shuffle"
            variant: "tonal"
            tooltipText: I18n.tr("Shuffle", "button or mode that plays in random order")
            Accessible.name: tooltipText
            onClicked: root.shuffleRequested()
        }
    }
}
