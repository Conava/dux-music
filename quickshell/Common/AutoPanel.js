.pragma library

// "open", "close" or "" for the side panel the window looks after by itself. A panel that was closed for a narrow
// window (returns) needs the slack on top to come back, so resizing around the limit doesn't flicker.
function move(s) {
    if (!s.ready)
        return "";
    if (s.panel !== "")
        return s.auto && (!s.loaded || s.width < s.minWidth) ? "close" : "";
    if (s.closed || s.blocked || !s.loaded || !s.playing && !s.returns)
        return "";
    return s.width >= s.minWidth + (s.returns ? s.slack : 0) ? "open" : "";
}
