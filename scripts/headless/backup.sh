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
ask press "Back up…" 0 >/dev/null
settle 2
shot picker-save
wtype -k Return
file="$HOME/dux-music-$(date +%F).dmbackup"
wait_until "the backup file" 20 test -s "$file"
settle 1
shot card-backed-up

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

# a new machine: empty folders, then the CLI
ui closeSettings
dmusic-dev quit >/dev/null 2>&1
gone() { [ -z "$(sock)" ]; }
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
dmusic-dev restore "$HOME/nothing.dmbackup" >>"$W/out/cli-restore.log" 2>&1
[ $? != 0 ] && fact "ok   a missing file is an error" || fail "restoring a missing file succeeded"
cp "$XDG_STATE_HOME/dmusic/daemon.log" "$W/out/daemon.log" 2>/dev/null
[ "$failed" = 0 ]
