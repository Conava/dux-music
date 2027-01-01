import QtQuick

// One of ServiceOfferModel's shelf switches; greyed out while "YouTube Music home" holds its shelf.
ServiceToggleRow {
    id: root

    required property ServiceOfferModel offer
    required property string modelData
    readonly property var row: offer.rows.find(r => r.key === modelData) ?? null

    objectName: "offer-" + modelData
    // New from followed artists is put together by the app
    tagged: row?.type !== "suggested"
    text: row ? offer.label(row) : ""
    note: row ? offer.note(row) : ""
    enabled: row !== null && !row.included
    checked: row?.on ?? false
    onToggled: value => root.offer.setShelf(root.modelData, value)
}
