import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// The sort of an artist's songs or releases: a tonal button whose menu picks one of two sorts.
DButton {
    id: root

    // [{id, text}], two of them
    property var sorts: []
    property string sort: ""
    signal picked(string id)

    readonly property int current: Math.max(0, sorts.findIndex(s => s.id === sort))

    text: sorts[current]?.text ?? ""
    // the other label's width too, so the button doesn't resize when the sort changes
    reserveText: sorts[1 - current]?.text ?? ""
    iconName: "sort"
    backgroundColor: Theme.secondaryContainer
    textColor: Theme.onSecondaryContainer
    tooltipText: I18n.tr("Sort by", "view options section")
    Accessible.name: I18n.tr("Sort by: %1", "track list sort button, %1 is the sort key").arg(text)
    onClicked: menu.open(root)

    DMenu {
        id: menu
        model: root.sorts.map(s => ({
                    "id": s.id,
                    "text": s.text,
                    "checked": s.id === root.sort
                }))
        onTriggered: id => root.picked(id)
    }
}
