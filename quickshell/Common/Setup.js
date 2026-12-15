.pragma library

// Rules of the first-run setup: when it shows, which steps can be reached, and how the Appearance choice maps
// to the stored style keys. Pure; the window reads and writes the settings.

const steps = ["libraries", "pages", "appearance", "dependencies", "playback"];

function wanted(loaded, libraryCount) {
    return loaded === true && libraryCount === 0;
}

// Back is always allowed; going forward needs a library, since the later steps work on one.
function reachable(from, to, libraryCount) {
    const inRange = i => Number.isInteger(i) && i >= 0 && i < steps.length;
    if (!inRange(from) || !inRange(to) || from === to)
        return false;
    return to < from || libraryCount > 0;
}

function modeOf(themeMode) {
    return themeMode === "light" || themeMode === "dark" ? themeMode : "auto";
}

function styleOf(detected, followShell, styleGroups, themeMode) {
    if (!detected)
        return { style: "custom", mode: modeOf(themeMode) };
    if (followShell)
        return { style: "shell", mode: "auto" };
    const groups = styleGroups || {};
    return {
        style: groups.colors === "shell" ? "shell" : "custom",
        mode: groups.mode === "shell" ? "auto" : modeOf(themeMode)
    };
}

// Follow Dux Shell (shell, auto) is today's default and writes only followShell. Every other choice leaves it
// off and takes font, transparency and motion from the shell.
function stylePatch(detected, style, mode, colorScheme) {
    if (!detected)
        return { themeMode: mode };
    if (style === "shell" && mode === "auto")
        return { followShell: true };
    const custom = style !== "shell";
    const patch = {
        followShell: false,
        styleGroups: { colors: custom ? "custom" : "shell", mode: "custom", font: "shell", transparency: "shell", motion: "shell" },
        themeMode: mode
    };
    if (custom && colorScheme === "")
        patch.colorScheme = "stock";
    return patch;
}
