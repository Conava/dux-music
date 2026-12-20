// node quickshell/tests/windowchrome.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, file), "utf8").replace(".pragma library", "");
const C = new Function(read("../Common/WindowChrome.js") + "; return { layouts, resolve };")();
const Shared = new Function(read("../DCommon/Common/WindowLayout.js") + "; return { values, normalize, effective };")();

const same = assert.deepStrictEqual;
const own = (titleBars, layout) => ({ titleBars, layout });
const shape = r => [r.titleBars, r.layout, r.header].join(" ");

let ran = 0;
const test = (name, fn) => {
    try {
        fn();
    } catch (e) {
        e.message = name + ": " + e.message;
        throw e;
    }
    ran++;
};

test("the layouts are the ones the shared picker offers", () => {
    same(C.layouts, Shared.values);
});

test("the defaults are the shell's: title bars on, integrated", () => {
    same(shape(C.resolve(own(true, "integrated"), false)), "true integrated true");
    same(shape(C.resolve(own(undefined, undefined), false)), "true integrated true");
});

test("each layout shows with title bars on, and only the integrated one has the header", () => {
    for (const [layout, header] of [["integrated", true], ["handle", false], ["hidden", false]]) {
        const r = C.resolve(own(true, layout), false);
        same([r.layout, r.header], [layout, header]);
    }
});

test("title bars off leave the compositor's and keep the layout out of play", () => {
    for (const layout of C.layouts)
        same(shape(C.resolve(own(false, layout), false)), "false integrated false");
});

test("a bar at the top forces title bars and the integrated layout, whatever is stored", () => {
    for (const layout of C.layouts)
        for (const titleBars of [true, false])
            same(shape(C.resolve(own(titleBars, layout), true)), "true integrated true");
});

test("a value the shell's file got wrong falls back to its default", () => {
    same(shape(C.resolve(own("yes", "floating"), false)), "true integrated true");
    same(shape(C.resolve(own(null, 7), false)), "true integrated true");
});

test("the result agrees with the shared effective layout", () => {
    for (const layout of C.layouts.concat(["", "x"]))
        for (const titleBars of [true, false])
            same(C.resolve(own(titleBars, layout), false).layout, Shared.effective(layout, titleBars));
});

console.log("windowchrome: " + ran + " ok");
