import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// The Add button at the end of a section title's line (SectionLabel `actions`, SettingsCard `headerActions`).
DButton {
    // what it adds, for screen readers: "Add rule"
    property string accessibleName: ""

    text: I18n.tr("Add", "dialog confirm button")
    iconName: "add"
    buttonHeight: Theme.buttonHeightXS
    Accessible.name: accessibleName !== "" ? accessibleName : text
}
