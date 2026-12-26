.pragma library

// The parts of a backup as backup.inspect lists them: [{id, count, current, addable}].

// every part, except one that would only remove what is on this device
function preselected(parts) {
    const out = {};
    for (const p of parts)
        out[p.id] = p.count > 0 || p.current === 0;
    return out;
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
