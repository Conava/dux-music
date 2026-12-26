# headless-timeout 560
# Backup and restore on Settings > General: back up through the window, remove the playlist, the favorite, the library and a
# UI setting, restore them through the window (Escape first), undo that, write an automatic backup, then restore from the CLI into empty
# XDG folders. Shots go to out/.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() {
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
playlists() { rpc localPlaylists.list '{}' | jsonq '"|".join(p["name"] for p in (d if isinstance(d, list) else d.get("playlists") or []))'; }
libs() { rpc libraries.list '{}' | jsonq '"|".join(l["name"] for l in d)'; }
favs() { rpc marks.favorites '{}' | jsonq 'sum(len(v) for v in d.values() if isinstance(v, list))'; }
density() { ask prefValue density | tr -d '"\n'; }
sock() { ls "$socket_dir"/dmusic-*.sock 2>/dev/null | head -1; }
status() { rpc backup.status '{}' | jsonq "$1"; }
# the Cancel button shows only while a dialog is open
asking() { [ "$(ask shown Cancel | tr -d "\n")" != 0 ]; }
# restarted OLD: a new daemon serves and its window answers
restarted() { [ -n "$(sock)" ] && [ "$(sock)" != "$1" ] && ask route; }
card() {
    ui settings general
    settle 2
    ask settingsReveal "${1:-backupCreate}" >/dev/null
    settle 1
}

album=$(rpc browse.albums "{\"library\":\"$test_library\"}" | jsonq '(d if isinstance(d, list) else d["albums"])[0]["id"]')
rpc localPlaylists.create '{"name":"Roadtrip"}' >/dev/null
rpc marks.setFavorite "{\"library\":\"$test_library\",\"kind\":\"album\",\"id\":\"$album\",\"favorite\":true}" >/dev/null
ui pref density '"compact"'
ui flushSettings
settle 1
expect "setup: playlist" "$(playlists)" Roadtrip
had=$(favs)
[ "$had" -gt 0 ] && fact "ok   setup: favorites $had" || fail "setup: no favorite: $(rpc marks.favorites '{}')"

card
expect "no undo before a restore" "$(ask shown "Undo" | tr -d '\n')" 0
shot card-before
# a settings file that can't be read is named, and one play still waits for Last.fm
echo '{"bro' >"$XDG_CONFIG_HOME/dmusic/devices.json"
echo '{"version":1,"items":[{"target":"lastfm","library":"x","id":"1","title":"Waiting","artist":"A","startedAt":1}]}' >"$XDG_STATE_HOME/dmusic/scrobble-queue.json"
ask press "Back up…" 0 >/dev/null
settle 2
shot picker-save
wtype -k Return
file="$HOME/dux-music-$(date +%F).dmbackup"
wait_until "the backup file" 20 test -s "$file"
settle 1
shot card-backed-up
rm "$XDG_CONFIG_HOME/dmusic/devices.json"

rpc localPlaylists.delete "{\"id\":$(rpc localPlaylists.list '{}' | jsonq 'json.dumps((d if isinstance(d, list) else d["playlists"])[0]["id"])')}" >/dev/null
rpc marks.setFavorite "{\"library\":\"$test_library\",\"kind\":\"album\",\"id\":\"$album\",\"favorite\":false}" >/dev/null
ui pref density '"comfortable"'
ui flushSettings
rpc libraries.remove "{\"library\":\"$test_library\"}" >/dev/null
settle 2
expect "removed: playlist" "$(playlists)" ""
expect "removed: library" "$(libs)" ""

card
ask press "Restore…" 0 >/dev/null
settle 2
# the file's row, then Open
click 1258 575
click 1655 991
wait_until "the restore dialog" 20 asking
settle 1
shot restore-dialog
ask press "Add" 0 >/dev/null
settle 1
shot restore-dialog-add
ask press "Replace" 0 >/dev/null
settle 1
# Escape closes the dialog and restores nothing
wtype -k Escape
settle 1.5
expect "Escape closes the restore dialog" "$(ask shown Cancel | tr -d "\n")" 0
expect "Escape restores nothing" "$(playlists)" ""
ask press "Restore…" 0 >/dev/null
settle 2
click 1258 575
click 1655 991
wait_until "the restore dialog again" 20 asking
settle 1
old=$(sock)
ask press "Restore" -1 >/dev/null
wait_until "the player to come back after the restore" 60 restarted "$old"
settle 1 100
shot restored-toast
settle 3
expect "restored: result" "$(status '(d["result"].get("error", ""), bool(d["canUndo"]))')" "('', True)"
expect "restored: playlist" "$(playlists)" Roadtrip
expect "restored: library" "$(libs)" Test
expect "restored: favorites" "$(favs)" "$had"
expect "restored: UI setting" "$(density)" compact
scanned() { [ "$(rpc browse.albums "{\"library\":\"$test_library\"}" | jsonq 'len(d if isinstance(d, list) else d["albums"])')" -gt 0 ]; }
wait_until "the restored library to be read" 30 scanned
shot restored
expect "restored: reported once" "$(status 'd["result"]["seen"]')" True

card backupUndo
expect "undo says from when" "$(status 'd["undoFrom"] > 0')" True
shot card-undo
ask press "Undo" 0 >/dev/null
wait_until "the undo confirmation" 10 asking
settle 1
shot undo-dialog
old=$(sock)
ask press "Undo" -1 >/dev/null
wait_until "the player to come back after the undo" 60 restarted "$old"
settle 3
expect "undone: playlist" "$(playlists)" ""
expect "undone: library" "$(libs)" ""
expect "undone: UI setting" "$(density)" comfortable
kept="$XDG_DATA_HOME/dmusic/before-undo.dmbackup"
[ -s "$kept" ] && fact "ok   what the undo replaced is kept" || fail "no backup of what the undo replaced"
card
shot undone

# with three copies for undo, the dialog says which one the next restore deletes. Here, before folders in the home
# folder move the file's row in the picker.
for _ in 1 2 3; do
    dmusic-dev restore "$file" --only playlists >>"$W/out/cli-copies.log" 2>&1
done
expect "three copies for undo" "$(status 'd.get("dropsFrom", 0) > 0')" True
dmusic-dev show -c "$W/tree" >>"$W/out/cli-copies.log" 2>&1
settle 2
card
ask press "Restore…" 0 >/dev/null
settle 2
click 1258 575
click 1655 991
wait_until "the restore dialog with three copies" 20 asking
settle 1
shot restore-dialog-drops
wtype -k Escape
settle 1.5

# a damaged database is not replaced by adding to it, and the card says what to tick. One bad page: the app still
# opens the file, and only a whole copy of it fails.
db="$XDG_DATA_HOME/dmusic/playlists.db"
python3 -I - "$db" "$W/playlists.good" "$W/playlists.bad" <<'PY'
import sqlite3, sys
src, good, bad = sys.argv[1:]
for dst in (good, bad):
    a, b = sqlite3.connect(src), sqlite3.connect(dst)
    a.backup(b)
    b.execute("PRAGMA journal_mode = DELETE")
    a.close()
    b.close()
db = sqlite3.connect(bad)
size = db.execute("PRAGMA page_size").fetchone()[0]
page = db.execute("SELECT rootpage FROM sqlite_schema WHERE name = 'item_artists'").fetchone()[0]
db.close()
with open(bad, "r+b") as f:
    f.seek((page - 1) * size)
    f.write(b"\xfe" * size)
PY
rm -f "$db-wal" "$db-shm"
mv "$W/playlists.bad" "$db"
card
ask press "Restore…" 0 >/dev/null
settle 2
click 1258 575
click 1655 991
wait_until "the restore dialog for the damaged database" 20 asking
ask press "Add" 0 >/dev/null
settle 1
old=$(sock)
ask press "Restore" -1 >/dev/null
wait_until "the player to come back after the refusal" 60 restarted "$old"
settle 1 100
card
shot refused
expect "refused: reason" "$(status 'd["result"].get("reason", "")')" damaged
damage() { python3 -I -c 'import sqlite3, sys
print(sqlite3.connect(sys.argv[1]).execute("PRAGMA integrity_check(1)").fetchone()[0] != "ok")' "$db" 2>/dev/null || echo True; }
expect "refused: the damaged file stays" "$(damage) $([ -e "$db.unreadable" ] && echo moved)" "True "

# and a backup of it is refused with the part named
mkdir -p "$HOME/auto-unreadable"
rpc settings.set "{\"backupFolder\":\"$HOME/auto-unreadable\"}" >/dev/null
rpc settings.set '{"backupInterval":"daily"}' >/dev/null
unreadable() { status 'd["auto"].get("error", "")' | grep -q "^playlists on this device can't be read"; }
wait_until "the automatic backup to be refused" 20 unreadable
card backupFolder
shot card-auto-unreadable
expect "unreadable: the card names the part" "$(ask shown "Couldn't back up. Playlists can't be read." | tr -d '\n')" 1
rpc settings.set '{"backupInterval":"off"}' >/dev/null
rm -f "$db-wal" "$db-shm"
mv "$W/playlists.good" "$db"

mkdir -p "$HOME/auto"
rpc settings.set "{\"backupFolder\":\"$HOME/auto\"}" >/dev/null
rpc settings.set '{"backupInterval":"daily"}' >/dev/null
written() { [ "$(find "$HOME/auto" -name 'dux-music-auto-*.dmbackup' | wc -l)" = 1 ]; }
wait_until "an automatic backup" 20 written
card backupFolder
shot card-auto
rpc settings.set "{\"backupFolder\":\"$HOME/gone\"}" >/dev/null
sleep 2
settle 1
shot card-auto-failed
expect "a missing folder is reported" "$(status 'd["auto"].get("error", "")')" "the backup folder doesn't exist"
[ -e "$HOME/gone" ] && fail "the missing folder was made" || fact "ok   the missing folder stays missing"

# an unreadable playlists file: the player starts without playlists, leaves the file alone and takes a restore
ui closeSettings
old=$(sock)
dmusic-dev quit >/dev/null 2>&1
gone() { [ -z "$(sock)" ]; }
wait_until "the daemon to quit" 20 gone
db="$XDG_DATA_HOME/dmusic/playlists.db"
rm -f "$db-wal" "$db-shm"
printf 'not a database %.0s' $(seq 100) >"$db"
sum=$(sha256sum <"$db")
dmusic-dev show -c "$W/tree" >"$W/out/cli-damaged.log" 2>&1
expect "damaged playlists: the player starts" "$?" 0
told() { [ "$(ask notices | grep -c "Playlists are damaged. Restore a backup to get them back.")" = 1 ]; }
wait_until "the window to say the playlists are damaged" 30 told
settle 0.5
shot playlists-damaged
expect "damaged playlists: the file is left alone" "$(sha256sum <"$db")" "$sum"
dmusic-dev restore "$file" --only playlists >>"$W/out/cli-damaged.log" 2>&1
expect "damaged playlists: CLI restore" "$?" 0
expect "damaged playlists: brought back" "$(playlists)" Roadtrip

# a new machine: empty folders, then the CLI
ui closeSettings
dmusic-dev quit >/dev/null 2>&1
wait_until "the daemon to quit" 20 gone
for dir in "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME"; do
    mv "$dir/dmusic" "$dir/dmusic.old"
done
dmusic-dev restore "$file" >"$W/out/cli-restore.log" 2>&1
expect "CLI restore into empty folders" "$?" 0
expect "new machine: playlist" "$(playlists)" Roadtrip
expect "new machine: library" "$(libs)" Test
expect "new machine: favorites" "$(favs)" "$had"
dmusic-dev backup "$HOME/cli.dmbackup" >>"$W/out/cli-restore.log" 2>&1
expect "CLI backup" "$?" 0
dmusic-dev restore "$HOME/cli.dmbackup" --only playlists --add >>"$W/out/cli-restore.log" 2>&1
expect "CLI restore of one part" "$?" 0
dmusic-dev restore --undo >>"$W/out/cli-restore.log" 2>&1
expect "CLI undo" "$?" 0
expect "after the CLI undo: playlist" "$(playlists)" Roadtrip
expect "a copy for undo is left" "$(status 'd["canUndo"]')" True

# a damaged library.db stops the start; the CLI still stages a restore, which the next start applies
dmusic-dev quit >/dev/null 2>&1
wait_until "the daemon to quit" 20 gone
db="$XDG_DATA_HOME/dmusic/library.db"
rm -f "$db-wal" "$db-shm"
printf 'not a database %.0s' $(seq 100) >"$db"
dmusic-dev status >"$W/out/cli-nolibrary.log" 2>&1
dmusic-dev restore "$file" >>"$W/out/cli-nolibrary.log" 2>&1
expect "damaged library: CLI restore without a start" "$?" 0
grep -q "daemon exited during startup: library.db: .*dmusic restore <backup file>" "$W/out/cli-nolibrary.log"
expect "damaged library: the failed start says why and what still works" "$?" 0
dmusic-dev show -c "$W/tree" >>"$W/out/cli-nolibrary.log" 2>&1
expect "damaged library: brought back" "$(libs)" Test
rpc history.clear '{}' >/dev/null
dropped() { [ "$(status 'd["canUndo"]')" = False ] && [ ! -e "$XDG_DATA_HOME/dmusic/before-undo.dmbackup" ]; }
wait_until "delete local data to remove the copies for undo" 10 dropped
dmusic-dev restore "$HOME/nothing.dmbackup" >>"$W/out/cli-restore.log" 2>&1
[ $? != 0 ] && fact "ok   a missing file is an error" || fail "restoring a missing file succeeded"
cp "$XDG_STATE_HOME/dmusic/daemon.log" "$W/out/daemon.log" 2>/dev/null
[ "$failed" = 0 ]
