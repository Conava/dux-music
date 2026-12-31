// node quickshell/tests/navfit.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const src = fs.readFileSync(path.join(__dirname, "../Common/NavFit.js"), "utf8").replace(".pragma library", "");
const N = new Function(src + "; return { top, bottom, rail };")();
const same = assert.deepStrictEqual;

// an entry's width with its label: 60 px around it, the label 148 px at most
const entry = label => 60 + Math.min(label, 148);
const five = [38, 58, 44, 46, 48].map(entry);
// Home, Favorites, Tracks, Albums, Artists, Playlists, Library, Explore, Search, and what stays when four of them fold
const nine = [38, 58, 44, 46, 48, 54, 46, 50, 46].map(entry);
const nineFolded = [nine[0], nine[1], nine[6], nine[7], nine[8]];
const eleven = five.concat([80, 90, 100, 110, 120, 130].map(entry));
// the header: the app's name at the start, Settings and two window buttons at the end
const header = { "start": 12, "end": 144, "title": 80, "titleGap": 12, "icon": 48, "spacing": 4 };
const bar = { "wide": 760, "margin": 12, "spacing": 8, "minEntry": 60, "icon": 48 };
const column = { "entry": 64, "labelled": 68, "spacing": 4, "ends": 8 };
// qmlformat off
const top = (full, window, labels = true, folded = full) => N.top(full, folded, labels, window, header);
const bottom = (full, window, labels = true, folded = full) => N.bottom(full, folded, labels, window, bar);
const rail = (full, height, labels = true, folded = full) => N.rail(full, folded, labels, height, column);
// qmlformat on

let ran = 0;
function test(name, fn) {
    fn();
    ran++;
    if (process.env.VERBOSE)
        console.log("ok  " + name);
}

test("labels of the top bar stay while every entry fits", () => {
    const rows = [
        ["five entries, wide", five, 1180, true],
        ["five entries at the width where Automatic changes", five, 760, true],
        ["five entries at the smallest width", five, 640, false],
        ["eleven entries, wide", eleven, 1180, false],
        ["one very long name", five.concat([entry(900)]), 1180, true],
        ["no entry at all", [], 1180, true]
    ];
    for (const [name, widths, window, labels] of rows) {
        same(top(widths, window).labels, labels, name);
        same(top(widths, window, false).labels, false, name + ", icons only");
    }
});

test("the top bar is centered, moves toward the start when it must, and scrolls when nothing helps", () => {
    const icons = n => n * 48 + (n - 1) * 4;
    // 5 entries with labels: 534 + 16
    same(top(five, 1180), { "folded": false, "labels": true, "x": 315, "width": 550, "title": true });
    // centered it would end at 655, beyond the 616 the buttons leave: it ends there instead and covers the name
    same(top(five, 760), { "folded": false, "labels": true, "x": 66, "width": 550, "title": false });
    same(top(five, 640), { "folded": false, "labels": false, "x": 192, "width": icons(5), "title": true });
    // 20 icons need 1036 of the 1024 px there are
    same(top(Array(20).fill(entry(40)), 1180), { "folded": false, "labels": false, "x": 12, "width": 1024, "title": false });
});

test("the bottom bar's form", () => {
    const rows = [
        ["wide and fitting", five, 1180, "inline"],
        ["wide, as narrow as it gets", five, 760, "inline"],
        ["wide and not fitting", eleven, 1180, "stacked"],
        ["narrow", five, 640, "stacked"],
        ["narrow, one pixel below the limit", five, 759, "stacked"],
        ["narrow with just enough room per entry", Array(10).fill(100), 640, "stacked"],
        ["narrow with more entries than fit", eleven, 640, "stackedIcons"],
        ["wide with more entries than fit", Array(20).fill(100), 1180, "stackedIcons"],
        ["no entry at all", [], 640, "stacked"]
    ];
    for (const [name, widths, window, form] of rows) {
        same(bottom(widths, window).form, form, name);
        same(bottom(widths, window, false).form, "stackedIcons", name + ", icons only");
    }
});

test("entries fold into Library before labels go, and labels before the bar scrolls", () => {
    const labelled = (folded, form) => ({ "folded": folded, "form": form });
    // nine entries need 540 px with labels, the five left after folding 300
    same(bottom(nine, 540, true, nineFolded), labelled(false, "stacked"));
    same(bottom(nine, 539, true, nineFolded), labelled(true, "stacked"));
    same(bottom(nine, 300, true, nineFolded), labelled(true, "stacked"));
    same(bottom(nine, 299, true, nineFolded), labelled(true, "stackedIcons"));
    // without labels an entry takes 48 px: 432 + the margins
    same(bottom(nine, 456, false, nineFolded), labelled(false, "stackedIcons"));
    same(bottom(nine, 455, false, nineFolded), labelled(true, "stackedIcons"));
    // six entries in a window of 480 px
    for (const labels of [true, false])
        same(bottom(Array(6).fill(100), 480, labels, Array(5).fill(100)).folded, false);

    const pick = fit => [fit.folded, fit.labels];
    same(pick(top(nine, 1180, true, nineFolded)), [false, true]);
    same(pick(top(nine, 900, true, nineFolded)), [true, true]);
    same(pick(top(nine, 640, true, nineFolded)), [true, false]);
    same(pick(top(nine, 640, false, nineFolded)), [false, false]);
    same(pick(top(nine, 600, false, nineFolded)), [true, false]);
});

test("the rail folds by its height", () => {
    const rows = [
        // nine with labels: 9 * 68 + 8 * 4 + 8
        [652, true, false, true],
        [651, true, true, true],
        // five: 5 * 68 + 4 * 4 + 8
        [364, true, true, true],
        [363, true, true, false],
        // nine without labels: 9 * 64 + 8 * 4 + 8
        [616, false, false, false],
        [615, false, true, false]
    ];
    for (const [height, labels, folded, shown] of rows)
        same(rail(nine, height, labels, nineFolded), { "folded": folded, "labels": shown }, height + (labels ? " labels" : " icons"));
});

test("a list that folding wouldn't shorten stays", () => {
    same(top(nine, 300).folded, false);
    same(bottom(nine, 300).folded, false);
    same(rail(nine, 300).folded, false);
});

test("the result only depends on the size, with one change on the way and never one back", () => {
    for (const labels of [true, false]) {
        for (const [full, folded] of [[five, five], [eleven, eleven], [nine, nineFolded]]) {
            const at = size => [top(full, size, labels, folded), bottom(full, size, labels, folded), rail(full, size, labels, folded)];
            const steps = (pick, from) => {
                let changes = 0;
                for (let size = from; size < 1600; size++)
                    changes += pick(at(size)) !== pick(at(size + 1)) ? 1 : 0;
                return changes;
            };
            for (const i of [0, 1, 2])
                assert(steps(a => a[i].folded, 200) <= 1, "folding");
            for (const i of [0, 2])
                assert(steps(a => a[i].labels, 200) <= 1, "labels");
            assert(steps(a => a[1].form, 200) <= 3, "the bottom bar's form");
        }
    }
});

console.log("navfit: " + ran + " ok");
