import QtQuick
import qs.DCommon.Widgets as Up

// The shared DIconButton with press feedback, until the upstream DActionButton has it.
Up.DIconButton {
    id: root

    DPressFeedback {
        control: root
        depth: 0
        rippleColor: root.stateColor
    }
}
