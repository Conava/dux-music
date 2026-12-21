import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Stands in for Home's service shelves until a library of the service exists; on the library's own page it offers
// the log in of a library without an account.
Rectangle {
    id: root

    // the session kind to add: {kind, defaultName, ...}
    required property var sessionKind
    signal removeRequested
    // the library page's card has nothing to remove and words of its own
    property bool removable: true
    property string heading: I18n.tr("Set up %1", "home card that offers to add an online library, %1 is the service").arg(serviceName)
    property string blurb: I18n.tr("Adds mixes and new releases to Home.", "home card that offers to add an online library")
    property string cardName: "serviceSetupCard"

    readonly property string serviceName: sessionKind?.defaultName ?? ""
    // a library page's loader shows the card only when it can say which service
    readonly property bool hasContent: sessionKind !== null

    objectName: cardName
    width: parent?.width ?? 0
    implicitHeight: Math.max(badge.height, lines.height, logIn.height) + Theme.spacingM * 2
    radius: Theme.cornerRadiusXL
    color: Theme.hostChipSurface
    Accessible.role: Accessible.Grouping
    Accessible.name: title.text

    Rectangle {
        id: badge
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        width: Theme.buttonHeightS
        height: width
        radius: Theme.fullRadius(width, height)
        color: Theme.tertiaryContainer

        DIcon {
            anchors.centerIn: parent
            name: OnlineCatalogService.serviceIcon
            filled: true
            size: Theme.iconSize
            color: Theme.onTertiaryContainer
        }
    }

    Column {
        id: lines
        anchors.left: badge.right
        anchors.leftMargin: Theme.spacingL
        anchors.right: logIn.left
        anchors.rightMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter

        StyledText {
            id: title
            width: parent.width
            text: root.heading
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            elide: Text.ElideRight
        }

        StyledText {
            width: parent.width
            text: root.blurb
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
        }
    }

    DButton {
        id: logIn
        objectName: "serviceSetupLogIn"
        anchors.right: root.removable ? close.left : parent.right
        anchors.rightMargin: root.removable ? Theme.spacingXS : Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        variant: "tonal"
        text: I18n.tr("Log in", "button that starts adding an online library by signing in")
        onClicked: Router.addLibrary(root.sessionKind?.kind ?? "")
    }

    DIconButton {
        id: close
        visible: root.removable
        objectName: "serviceSetupRemove"
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        iconName: "close"
        tooltipText: I18n.tr("Remove", "button that removes an item")
        Accessible.name: tooltipText
        onClicked: root.removeRequested()
    }
}
