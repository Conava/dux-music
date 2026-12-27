// Every notice code the daemon sends has its own text where the source's page reads it, else the page shows the
// daemon's English.
const assert = require("assert");
const fs = require("fs");
const path = require("path");

const read = file => fs.readFileSync(path.join(__dirname, "..", "..", file), "utf8");
const codes = [...read("core/internal/source/source.go").matchAll(/^\s*Notice\w+\s*=\s*"(\w+)"/gm)].map(m => m[1]);
const reason = read("quickshell/Common/Phrases.qml").split("function reason(")[1].split("function libraryError(")[0];
const connection = [...read("core/internal/library/reasons.go").matchAll(/^\s*Code\w+\s*=\s*"(\w+)"/gm)].map(m => m[1]).concat([...read("core/internal/source/source.go").matchAll(/^\s*Code\w+\s*=\s*"(\w+)"/gm)].map(m => m[1]));

assert.ok(codes.length >= 9, "the notice codes were found: " + codes);
assert.deepStrictEqual(codes.filter(c => !reason.includes('case "' + c + '":')), [], "notice codes without a text");
// folderMissing means the same as the library error of that name
assert.deepStrictEqual(codes.filter(c => c !== "folderMissing" && connection.includes(c)), [], "notice codes that also name a connection failure");

console.log("notices: ok");
