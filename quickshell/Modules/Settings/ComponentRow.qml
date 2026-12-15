import QtQuick
import qs.Common
import qs.Services

// One installed component: what it is for, or what is unavailable without it.
SettingsRow {
    required property var modelData
    readonly property bool ok: modelData.status === "ok"
    // a missing optional entry reads as neutral: its use stays and the badge says it is not installed
    property bool optional: false
    readonly property bool neutral: optional && !ok
    readonly property color stateColor: ok ? Theme.primary : neutral ? Theme.surfaceVariantText : Theme.warning

    title: Phrases.componentName(modelData.id)
    subtitle: Phrases.componentText(neutral ? {
        "id": modelData.id,
        "status": "ok"
    } : modelData)
    subtitleColor: ok || neutral ? Theme.surfaceVariantText : stateColor
    iconName: ok ? "check_circle" : neutral ? "do_not_disturb_on" : "warning"
    iconColor: stateColor
    trailingBadge: ok ? modelData.version || I18n.tr("Installed", "about page: a component is installed") : neutral ? I18n.tr("Not installed", "about page: a component is missing") : ""
    searchable: false
}
