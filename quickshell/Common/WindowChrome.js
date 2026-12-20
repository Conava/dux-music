.pragma library

// What the window draws at its top, from the shell's values or the app's own.
// The layouts are those of the shared picker (DCommon/Common/WindowLayout.js).

var layouts = ["integrated", "handle", "hidden"];

// source: {titleBars, layout}, raw. A bar at the top stands in the title bar, so it keeps the header, whatever is stored.
// Without title bars the compositor draws the chrome and the layout doesn't apply, as in the shell's own windows.
// {titleBars, layout, header}: header is whether the window draws its own title row.
function resolve(source, topBar) {
    var titleBars = topBar || source.titleBars !== false;
    var layout = !titleBars || topBar || layouts.indexOf(source.layout) < 0 ? "integrated" : source.layout;
    return {
        "titleBars": titleBars,
        "layout": layout,
        "header": titleBars && layout === "integrated"
    };
}
