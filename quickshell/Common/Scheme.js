.pragma library
.import "../DCommon/Common/Hct.js" as Hct

// Material schemes from one hue or seed color, in the custom-theme key names (primary, primaryText,
// surface, surfaceContainer, …) that Dux themes use: Tonal spot, with more chroma than Material's.
const PRIMARY_CHROMA = 48;

function scheme(hue, isLight) {
    const h = d => (hue + d) % 360;
    const palette = (paletteHue, chroma) => (d, l) => Hct.fromHct(paletteHue, chroma, isLight ? l : d).toString();
    const p = palette(hue, PRIMARY_CHROMA), s = palette(hue, 16), t = palette(h(60), 24), n = palette(hue, 4), nv = palette(hue, 8);
    return {
        "primary": p(80, 40),
        "primaryText": p(20, 100),
        "primaryContainer": p(30, 90),
        "onPrimaryContainer": p(90, 10),
        "secondary": s(80, 40),
        "secondaryContainer": s(30, 90),
        "onSecondaryContainer": s(90, 10),
        "tertiary": t(80, 40),
        "tertiaryContainer": t(30, 90),
        "onTertiaryContainer": t(90, 10),
        "surface": n(6, 98),
        "surfaceText": n(90, 10),
        "background": n(6, 98),
        "backgroundText": n(90, 10),
        "surfaceVariant": nv(30, 90),
        "surfaceVariantText": nv(80, 30),
        "surfaceTint": p(80, 40),
        "outline": nv(60, 50),
        "outlineVariant": nv(30, 80),
        "surfaceContainerLowest": n(4, 100),
        "surfaceContainerLow": n(10, 96),
        "surfaceContainer": n(12, 94),
        "surfaceContainerHigh": n(17, 92),
        "surfaceContainerHighest": n(22, 90),
        "inverseSurface": n(90, 20),
        "inverseOnSurface": n(20, 95),
        "inversePrimary": p(40, 80)
    };
}

// seed: a color or "#rrggbb" string
function fromSeed(seed, isLight) {
    return scheme(Hct.toHct(Qt.color(seed)).hue, isLight);
}

// fromSeed's primaryContainer alone. neutralAware lets a near-grey seed give a near-grey result (its chroma
// times 2, up to the scheme's own) instead of a saturated colour on an arbitrary hue.
function primaryContainer(seed, isLight, neutralAware) {
    const hct = Hct.toHct(Qt.color(seed));
    const chroma = neutralAware ? Math.min(PRIMARY_CHROMA, hct.chroma * 2) : PRIMARY_CHROMA;
    return Hct.fromHct(hct.hue, chroma, isLight ? 90 : 30).toString();
}
