.pragma library

// What Cancel in Edit page puts back, out of the stored layout. Everything else in it stays, such as a Now playing
// setting changed meanwhile.
const keys = ["items", "lists", "savedViews", "navigation"];

function isObject(v) {
    return v !== null && typeof v === "object" && !Array.isArray(v);
}

// The layout functions leave empty objects behind when a change is taken back, so one counts as missing.
function blank(v) {
    return v === undefined || isObject(v) && Object.keys(v).every(k => blank(v[k]));
}

function same(a, b) {
    if (blank(a) || blank(b))
        return blank(a) && blank(b);
    if (Array.isArray(a) && Array.isArray(b))
        return a.length === b.length && a.every((v, i) => same(v, b[i]));
    if (isObject(a) && isObject(b))
        return Object.keys(Object.assign({}, a, b)).every(k => same(a[k], b[k]));
    return a === b;
}

function put(target, key, value) {
    if (value === undefined)
        delete target[key];
    else
        target[key] = value;
}

// whether a part Edit page changes differs between two layouts, by content
function changed(a, b) {
    return !same(a?.surfaces?.home, b?.surfaces?.home) || !keys.every(key => same(a?.[key], b?.[key]));
}

// current with the parts Edit page changes as they were in before; current itself when none of them differs
function restore(current, before) {
    if (!changed(current, before))
        return current;
    const now = isObject(current) ? current : {};
    const then = isObject(before) ? before : {};
    const out = Object.assign({}, now);
    keys.forEach(key => put(out, key, then[key]));
    const surfaces = Object.assign({}, now.surfaces);
    put(surfaces, "home", then.surfaces?.home);
    put(out, "surfaces", then.surfaces === undefined && Object.keys(surfaces).length === 0 ? undefined : surfaces);
    return out;
}
