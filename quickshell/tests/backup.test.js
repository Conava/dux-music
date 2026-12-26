// node quickshell/tests/backup.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const B = new Function(fs.readFileSync(path.join(__dirname, "../Services/Backup.js"), "utf8").replace(".pragma library", "") + "; return { preselected, modes, fileNames, unreadablePart, awayPart };")();

const parts = [
    { "id": "settings", "count": 3, "current": 3, "addable": false },
    { "id": "playlists", "count": 0, "current": 4, "addable": true },
    { "id": "history", "count": 9, "current": 0, "addable": true },
    { "id": "rules", "count": 0, "current": 0, "addable": false }
];

// a part that would only remove what is here starts unticked
assert.deepStrictEqual(B.preselected(parts), { "settings": true, "playlists": false, "history": true, "rules": true });

// unsent scrobbles may have gone out since
assert.deepStrictEqual(B.preselected([{ "id": "scrobbles", "count": 2, "current": 0 }]), { "scrobbles": false });

assert.strictEqual(B.fileNames(["settings/ui-settings.json", "lyrics"]), "ui-settings.json, lyrics");
assert.strictEqual(B.fileNames(undefined), "");

// replacing takes every ticked part
assert.deepStrictEqual(B.modes(parts, { "settings": true, "playlists": true }, false), { "settings": "replace", "playlists": "replace" });

// adding leaves out what can only be replaced
assert.deepStrictEqual(B.modes(parts, { "settings": true, "history": true }, true), { "history": "add" });

assert.deepStrictEqual(B.modes(parts, {}, false), {});

// which part of this device's data a refused backup names
assert.strictEqual(B.unreadablePart("playlists on this device can't be read: damaged data/playlists.db"), "playlists");
assert.strictEqual(B.unreadablePart("history on this device can't be read: copy history.db: malformed"), "history");
assert.strictEqual(B.unreadablePart("the disk is full"), "");
// as it reads when the written file fails its own check
assert.strictEqual(B.unreadablePart("the backup couldn't be restored: playlists on this device can't be read: the backup is damaged: playlists/playlists.db isn't a Dux Music database"), "playlists");

// on a new device the setup takes the backup's rules, even none, over the seeded one
const seeded = [{ "id": "rules", "count": 0, "current": 1, "seeded": true }];
assert.deepStrictEqual(B.preselected(seeded), { "rules": false });
assert.deepStrictEqual(B.preselected(seeded, true), { "rules": true });

// rules of this device's own stay unless ticked
assert.deepStrictEqual(B.preselected([{ "id": "rules", "count": 2, "current": 1 }], true), { "rules": false });
assert.deepStrictEqual(B.preselected([{ "id": "rules", "count": 2, "current": 0 }], true), { "rules": true });

// a database that is a link to a drive that is away
assert.strictEqual(B.awayPart("playlists: playlists.db is a link that leads nowhere"), "playlists");
assert.strictEqual(B.awayPart("copy the current data: history: history.db is a link that leads nowhere"), "history");
assert.strictEqual(B.awayPart("the disk is full"), "");

console.log("backup.test.js ok");
