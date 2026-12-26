.pragma library

// The parts of a backup as backup.inspect lists them: [{id, count, current, addable}].

// every part, except one that would only remove what is on this device and the
// unsent scrobbles, which may have been sent since. During setup the backup's
// rules take the place of the seeded one, even when it has none, and leave any
// the device has of its own.
function preselected(parts, setup) {
    const out = {};
    for (const p of parts) {
        if (setup === true && p.id === "rules")
            out[p.id] = p.current === 0 || p.seeded === true;
        else
            out[p.id] = p.id !== "scrobbles" && (p.count > 0 || p.current === 0);
    }
    return out;
}

// the part whose database is a link to a drive that is away, "" for another error
function awayPart(error) {
    return /\b(\w+): \S+ is a link that leads nowhere/.exec(error ?? "")?.[1] ?? "";
}

// backup.restore's modes for the ticked parts; adding leaves out those that can only be replaced
function modes(parts, ticked, add) {
    const out = {};
    for (const p of parts) {
        if (ticked[p.id] !== true || add && !p.addable)
            continue;
        out[p.id] = add ? "add" : "replace";
    }
    return out;
}

// the files a backup had to leave out, without their folders
function fileNames(leftOut) {
    return (leftOut ?? []).map(n => n.slice(n.lastIndexOf("/") + 1)).join(", ");
}

// the part whose data on this device a refused backup names, "" for another error
function unreadablePart(error) {
    return /\b(\w+) on this device can't be read/.exec(error ?? "")?.[1] ?? "";
}
