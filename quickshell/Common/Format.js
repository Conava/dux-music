.pragma library

function duration(seconds) {
    const total = Math.max(0, Math.floor(seconds || 0));
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = String(total % 60).padStart(2, "0");
    if (h > 0)
        return h + ":" + String(m).padStart(2, "0") + ":" + s;
    return m + ":" + s;
}

function escapeHtml(text) {
    return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

// An online service's count rounded for display: {value, unit} with unit 0 to 3 for none, thousands, millions and
// billions; one decimal below 10. null for a count that isn't positive (the service didn't send one).
function compactCount(n) {
    if (!(n > 0) || !isFinite(n))
        return null;
    const steps = [1, 1e3, 1e6, 1e9];
    let unit = steps.length - 1;
    while (unit > 0 && n < steps[unit])
        unit--;
    let value = 0;
    for (; unit < steps.length; unit++) {
        const scale = unit > 0 && n / steps[unit] < 10 ? 10 : 1;
        value = Math.round(n / steps[unit] * scale) / scale;
        // 999,950 rounds to 1000K: that is 1M
        if (value < 1000 || unit === steps.length - 1)
            break;
    }
    return {
        "value": value,
        "unit": unit
    };
}
