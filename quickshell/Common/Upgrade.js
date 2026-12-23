.pragma library
.import "LayoutMigrations.js" as Migrations
.import "Layouts.js" as Layouts
.import "NavLayout.js" as NavLayout
.import "StockTheme.js" as StockTheme

// What a parsed ui-settings.json means to this version. set: the settings that replace what the file holds;
// layout: the file's own object when it needs no upgrade; railExpanded: the rail's remembered state, or null to keep
// the stored one.
function settingsFile(raw) {
    const set = {};
    // the old artColors keys stay in the file as unknown keys, so an older version still reads them
    const mode = Migrations.artColorMode(raw);
    if (raw.artColorMode !== mode)
        set.artColorMode = mode;
    if (typeof raw.presetTheme === "string" && StockTheme.migratedPreset(raw.presetTheme) !== raw.presetTheme)
        set.presetTheme = StockTheme.migratedPreset(raw.presetTheme);
    const layout = NavLayout.upgrade(Migrations.needsMigration(raw) ? Migrations.migrate(raw) : raw.layout, raw, Layouts.defaultSurface("home").zones.shelves);
    const nav = NavLayout.navState(raw);
    if (nav.navStyle !== raw.navStyle)
        set.navStyle = nav.navStyle;
    if (nav.navBarPosition !== null)
        set.navBarPosition = nav.navBarPosition;
    const labels = NavLayout.navLabelMode(raw);
    if (labels !== null)
        set.navLabelMode = labels;
    return {
        "set": set,
        "layout": layout,
        "railExpanded": nav.railExpanded
    };
}
