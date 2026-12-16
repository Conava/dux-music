.pragma library

// The floating player is its own progress bar. The filled part is a smaller player of the same height that starts
// as the circle around the cover and grows to the full width, so the round end's outermost point is the position.

function clamp(value, low, high) {
    return Math.max(low, Math.min(high, value));
}

// the filled part's width for a 0–1 position
function fillWidth(ratio, width, height) {
    return height + clamp(ratio, 0, 1) * Math.max(0, width - height);
}

// the 0–1 position of a track of length seconds; 0 while the length is unknown
function ratioOf(position, length) {
    return length > 0 ? clamp(position / length, 0, 1) : 0;
}

// The fill's left edge as a distance from the player's left edge: the fill starts at the start edge, which is the
// right one in right-to-left layouts.
function fillX(ratio, width, height, rtl) {
    return rtl ? width - fillWidth(ratio, width, height) : 0;
}
