# What lies between the features, in one run: a Spotify export matched against the local, the server and the YouTube
# library goes into a playlist folder and plays from the own files where there are some; a song of that queue is blocked
# and passed over; the mini player with lyrics, a changed shortcut and YouTube Music history; an equalizer preset,
# German, backup, delete local data and restore; the server goes away during playback and comes back.
# Needs SERVER=1 YTM=1.
# headless-timeout: 420
# headless-new-install
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
note() { echo "note $*" >>"$W/out/facts.txt"; }
if [ -z "${SERVER:-}" ] || [ -z "${YTM:-}" ]; then
    echo "FAIL needs SERVER=1 and YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
named() { [ -n "$(ask namedAll "$1")" ]; }
shown() { [ -n "$(ask rect "$1")" ]; }
# at WINDOWPOINT [BUTTON]: clicks a point relative to the window
at() {
    local wx wy px py rest
    [ -n "$1" ] || { fact "a point to click" none some; return 1; }
    read -r wx wy < <(winat)
    read -r px py rest <<<"$1"
    click "$((wx + px))" "$((wy + py))" "${2:-c}"
}
click_menu() {
    wait_until "the menu entry $1" 10 eval "ask menuEntries | grep -qF '\"$1\"'"
    ui menuTrigger "$1"
}
status() { rpc player.status '{}' | jsonq "$1"; }
title_is() { [ "$(status 'd["track"]["title"]')" = "$1" ] && [ "$(status 'd["state"] == "playing" and not d["loading"]')" = True ]; }
plays() { [ "$(status 'd.get("playsFrom", "") or d["track"]["library"]')" = "$1" ]; }
library() { rpc libraries.list '{}' | jsonq "([l['id'] for l in d if l['kind'] == '$1'] or [''])[0]"; }
synced() { [ "$(rpc libraries.list '{}' | jsonq "[l.get('synced', False) for l in d if l['kind'] == '$1'] == [True]")" = True ]; }
# asked ID: how many stream lookups and media requests the fake YouTube got for that song
asked() { ytstate "d['calls'].get('player:$1', 0) + d['calls'].get('media:$1', 0)"; }
reported() { ytstate '" ".join(sorted(set(k + ":" + v for k, v in d["reports"])))'; }
disliked() { ytstate '" ".join(d.get("disliked", []))'; }
heard() { rpc history.list '{}' | grep -qF "\"$1\""; }
folders() { rpc playlistFolders.list '{}' | jsonq '";".join("%s:%d" % (f["name"], len(f["items"])) for f in d)'; }
blocked() { rpc blocked.list '{}' | jsonq '",".join(s["title"] for s in d["songs"])'; }
presets() { python3 -I -c 'import json,sys
print(",".join(json.load(open(sys.argv[1]))["equalizer"].get("presets", {})))' "$XDG_CONFIG_HOME/dmusic/settings.json"; }
pref() { ask prefValue "$1" | tr -d '\n '; }
mini() { ask miniState | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
mini_is() { [ "$(mini "$1")" = "$2" ]; }
sock() { ls "$socket_dir"/dmusic-*.sock 2>/dev/null | head -1; }
# own_file TITLE ARTIST ALBUM SECONDS
own_file() {
    mkdir -p "$W/music/$2/$3"
    ffmpeg -nostdin -loglevel error -f lavfi -i "sine=frequency=440:duration=$4" -metadata "title=$1" -metadata "artist=$2" \
        -metadata "album=$3" -y "$W/music/$2/$3/$1.flac"
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
look dark
ui pref settingsWindow '"inline"'

# ---- the three libraries
own_file "Dawn Chorus" "Aurora Vale" "First Light" 52
own_file "First Light 1" "Server Artist One" "First Light" 43
own_file "Paper Boats" "Harbour Lights" "Low Water" 36
n=0
for line in "Salt on the window, morning slow" "We count the boats that never go" "Hold the line where the water bends" \
    "A little light before it ends" "Carry me over, tide by tide"; do
    printf '[00:%02d.00]%s\n' "$((n * 10))" "$line"
    n=$((n + 1))
done >"$W/music/Aurora Vale/First Light/Dawn Chorus.lrc"
rpc services.confirm '{}' >/dev/null
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the first sync" 90 synced ytmusic
disk=$(library local)
server=$(library subsonic)
ytm=$(library ytmusic)
rpc libraries.scan "{\"library\":\"$disk\"}" >/dev/null
# nothing may be queued behind the songs played here; a play counts after half the song, so twice as fast
rpc settings.set '{"autoContinue":"off","onlineSearch":true,"speed":2}' >/dev/null

# ---- 1. import, folder, play
mkdir -p "$W/imports"
python3 -I - "$W/imports/Playlist1.json" <<'PY'
import json, sys
def song(title, artist, album):
    return {"track": {"trackName": title, "artistName": artist, "albumName": album, "trackUri": "spotify:track:x"}, "episode": None, "localTrack": None}
items = [song("Dawn Chorus", "Aurora Vale", "First Light"), song("First Light 1", "Server Artist One", "First Light"),
         song("Paper Boats", "Harbour Lights", "Low Water"), song("First Light 2", "Server Artist One", "First Light"),
         song("Open Window", "Aurora Vale", "First Light"), song("Slow Sunrise", "Aurora Vale", "First Light")]
json.dump({"playlists": [{"name": "Late drive", "items": items}]}, open(sys.argv[1], "w"))
PY
go playlists
settle 1
clicknamed Import
wait_until "the path prompt" 10 named Cancel
settle 0.6
wtype -M ctrl -k a -m ctrl
wtype "$W/imports/Playlist1.json"
wtype -k Return
wait_until "the check page" 60 named "Import 6 songs"
settle 1
shot 01-import-check
clicknamed "Import 6 songs"
imported() { [ "$(rpc localPlaylists.list '{}' | jsonq '",".join("%s:%d" % (p["name"], p["trackCount"]) for p in d)')" = "Late drive:6" ]; }
wait_until "the playlist" 30 imported
go playlists
settle 1.5
at "$(ask tilePoint playlist "Late drive")" r
click_menu "Move to folder…"
wait_until "the folder dialog" 10 named "Create and move"
settle 0.6
wtype "Road trips"
wtype -k Return
wait_until "the folder" 20 named "Folder Road trips, 1 playlist"
settle 1
shot 02-folder
fact "the playlist is in the folder" "$(folders)" "Road trips:1"

clicknamed "Folder Road trips, 1 playlist"
wait_until "the folder's page" 10 eval 'ask route | grep -q "^playlistFolder/"'
settle 1
at "$(ask tilePoint playlist "Late drive")" r
click_menu "Play"
wait_until "the first song" 30 title_is "Dawn Chorus"
fact "the YouTube library's song with a file plays the file" "$(plays "$disk" && echo file)" file
wait_until "Dawn Chorus to count" 30 heard "Dawn Chorus"
rpc player.next '{}' >/dev/null
wait_until "the second song" 20 title_is "First Light 1"
fact "the server song with a file plays the file" "$(plays "$disk" && echo file)" file
wait_until "First Light 1 to count" 30 heard "First Light 1"
rpc player.next '{}' >/dev/null
wait_until "the third song" 20 title_is "Paper Boats"
wait_until "Paper Boats to count" 30 heard "Paper Boats"
dawn_id=$(rpc browse.album "{\"library\":\"$ytm\",\"id\":\"MPREb_headlessFirstLight\"}" | jsonq '[t["id"] for t in d["tracks"] if t["title"] == "Dawn Chorus"][0]')
fact "no stream asked of YouTube for the song with a file" "$(asked "$dawn_id")" 0
rpc player.next '{}' >/dev/null
wait_until "the server's own song" 20 title_is "First Light 2"
fact "the server-only song plays from the server" "$(plays "$server" && echo server)" server
wait_until "First Light 2 to count" 30 heard "First Light 2"
fact "statistics: songs" "$(rpc history.list '{}' | jsonq '",".join(sorted((p.get("track") or p)["title"] for p in d))')" "Dawn Chorus,First Light 1,First Light 2,Paper Boats"
fact "statistics: artists" "$(rpc history.stats '{}' | jsonq '",".join(sorted(a["artist"]["name"] for a in d["topArtists"]))')" "Aurora Vale,Harbour Lights,Server Artist One"
go stats
settle 1.5
shot 03-statistics

# ---- 2. block, mini player, shortcut, YouTube Music history
open_id=$(rpc browse.album "{\"library\":\"$ytm\",\"id\":\"MPREb_headlessFirstLight\"}" | jsonq '[t["id"] for t in d["tracks"] if t["title"] == "Open Window"][0]')
slow_id=$(rpc browse.album "{\"library\":\"$ytm\",\"id\":\"MPREb_headlessFirstLight\"}" | jsonq '[t["id"] for t in d["tracks"] if t["title"] == "Slow Sunrise"][0]')
list_id=$(rpc localPlaylists.list '{}' | jsonq 'json.dumps(d[0]["id"])')
ui open playlist ":$(rpc localPlaylists.list '{}' | jsonq 'd[0]["id"]')"
settle 2
settle 1
at "$(ask rowPoint "Open Window" 0)" r
click_menu "Block song"
wait_until "the song to be blocked" 10 eval '[ "$(blocked)" = "Open Window" ]'
wait_until "the dislike in the account" 15 eval '[ "$(disliked)" = "$open_id" ]'
settle 1
shot 04-blocked
rpc player.next '{}' >/dev/null
wait_until "the blocked song to be passed over" 30 title_is "Slow Sunrise"
fact "nothing reported before history is on" "$(reported)" ""

rpc player.play "{\"tracks\":$(rpc localPlaylists.get "{\"id\":$list_id}" | jsonq 'json.dumps([{"library": t["library"], "id": t["id"]} for t in d["tracks"]])'),\"index\":0}" >/dev/null
wait_until "Dawn Chorus again" 30 title_is "Dawn Chorus"
wtype -M ctrl -k m -m ctrl
wait_until "the mini player" 10 mini_is shown True
wait_until "the main window to hide" 10 mini_is mainShown False
win='window="title:^Mini player$"'
hyprctl dispatch "hl.dsp.window.float({action=\"set\", $win})" >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=420, y=640, $win})" >/dev/null
hyprctl dispatch "hl.dsp.window.center({$win})" >/dev/null
wait_until "the mini player at its size" 10 mini_is width 420
sleep 0.8
read -r x y w h < <(ask miniRect miniLyrics)
wclick "$((x + w / 2))" "$((y + h / 2))" "Mini player"
wait_until "lyrics over the cover" 10 mini_is panel lyrics
sleep 1.5
shot 05-mini-lyrics
wtype -M ctrl -k m -m ctrl
wait_until "Ctrl+M back to the main window" 10 mini_is mainShown True
settle 1

ui settings general
wait_until "the general page" 10 eval 'ask settingsReveal shortcutsLink | grep -q .'
settle 1
ask press "Keyboard shortcuts" 0 >/dev/null
wait_until "the shortcuts page" 10 shown shortcut-miniPlayer
ask settingsReveal shortcut-miniPlayer >/dev/null
settle 1
clickrect shortcut-miniPlayer
settle 0.6
wtype n
wait_until "the new shortcut" 10 eval '[ "$(pref shortcuts)" = "{\"miniPlayer\":\"N\"}" ]'
settle 1
shot 06-shortcut
ui closeSettings
settle 1
go albums
wtype n
wait_until "the new key to open the mini player" 10 mini_is shown True
wait_until "the main window to hide again" 10 mini_is mainShown False
sleep 0.5
wtype n
wait_until "the new key to lead back" 10 mini_is mainShown True
settle 1

ui settings online
wait_until "the online page" 10 shown allOnlineRow
ask settingsReveal reportPlaysRow >/dev/null
settle 1.5
clickrect reportPlaysRow
wait_until "history to be on" 10 eval '[ "$(rpc settings.get "{}" | jsonq "d[\"settings\"][\"reportPlays\"]")" = True ]'
settle 1
shot 07-history-on
ui closeSettings
rpc player.play "{\"tracks\":[{\"library\":\"$ytm\",\"id\":\"$slow_id\"}]}" >/dev/null
wait_until "the streamed song" 30 title_is "Slow Sunrise"
wait_until "the play to reach the account" 40 eval '[[ "$(reported)" == *playback:* && "$(reported)" == *watchtime:* ]]'
dp pause >/dev/null
fact "only the streamed song is reported" "$(reported)" "playback:$slow_id watchtime:$slow_id"
fact "only the blocked song is disliked" "$(disliked)" "$open_id"
fact "nothing liked" "$(ytstate 'd["calls"].get("like/like", 0)')" 0
fact "no session on anonymous requests" "$(ytstate 'd["calls"].get("sessionInAnonymous", 0) + d["calls"].get("searchSigned", 0)')" 0

# ---- 3. preset, German, backup, delete local data, restore
rpc settings.set '{"equalizer":{"enabled":true,"bands":[4,3,0,0,0,0,0,0,0,0]}}' >/dev/null
rpc settings.set '{"equalizer":{"save":"Kitchen speaker"}}' >/dev/null
fact "the preset is saved" "$(presets)" "Kitchen speaker"
ui pref language '"de"'
ui settings playback
wait_until "the playback page" 10 eval 'ask settingsReveal eqCorrectionRow | grep -q .'
settle 1.5
shot 08-equalizer-german
ui closeSettings
ui flushSettings
settle 1
backup="$HOME/together.dmbackup"
dp backup "$backup" >"$W/out/cli-backup.log" 2>&1
fact "backup" "$?" 0
rpc history.clear '{}' >/dev/null
fact "delete local data empties the statistics" "$(rpc history.stats '{}' | jsonq 'd["plays"]')" 0
go stats
settle 1.5
shot 09-statistics-deleted-german
# delete local data keeps the rest, so it is taken away by hand for the restore to bring back
rpc blocked.removeSong "$(rpc blocked.list '{}' | jsonq 'json.dumps({"library": d["songs"][0]["library"], "id": d["songs"][0]["id"]})')" >/dev/null
rpc playlistFolders.delete "{\"folder\":$(rpc playlistFolders.list '{}' | jsonq 'json.dumps(d[0]["id"])')}" >/dev/null
rpc settings.set '{"equalizer":{"delete":"Kitchen speaker"}}' >/dev/null
ui pref shortcuts '{}'
ui pref language '"en"'
ui flushSettings
settle 1
fact "taken away" "$(blocked)|$(folders)|$(presets)|$(pref shortcuts)|$(pref language)" '|||{}|"en"'
old=$(sock)
dp restore "$backup" >"$W/out/cli-restore.log" 2>&1
fact "restore" "$?" 0
restarted() { [ -n "$(sock)" ] && [ "$(sock)" != "$old" ]; }
wait_until "the player to come back" 60 restarted
dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_until "the window" 30 ask route
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
wait_until "the catalog" 30 ask_is true catalogLoaded
fact "restored: block" "$(blocked)" "Open Window"
fact "restored: folder" "$(folders)" "Road trips:1"
fact "restored: preset" "$(presets)" "Kitchen speaker"
fact "restored: shortcut" "$(pref shortcuts)" '{"miniPlayer":"N"}'
fact "restored: language" "$(pref language)" '"de"'
# the toast can be told before the window has loaded its catalog, and then reads English
expect "the toast after a restore is in German" "$(ask notices | grep -c "Backup wiederhergestellt\|Sicherung wiederhergestellt")" 1
note "statistics after the restore: $(rpc history.stats '{}' | jsonq 'd["plays"]') plays"
go playlists
settle 2
shot 10-restored-german
ui pref language '"en"'

# ---- 4. the server goes away
server_id() { rpc browse.tracks "{\"library\":\"$server\",\"limit\":100}" | jsonq "[t['id'] for t in (d['tracks'] if isinstance(d, dict) else d) if t['title'] == '$1'][0]"; }
wait_until "the server's catalog" 60 synced subsonic
wind=$(server_id "Second Wind 1")
one=$(server_id "First Light 1")
three=$(server_id "First Light 3")
boats=$(rpc browse.tracks "{\"library\":\"$disk\",\"limit\":100}" | jsonq "[t['id'] for t in (d['tracks'] if isinstance(d, dict) else d) if t['title'] == 'Paper Boats'][0]")
rpc settings.set "{\"speed\":1,\"preferredLibrary\":\"$server\"}" >/dev/null
rpc player.play "{\"tracks\":[{\"library\":\"$server\",\"id\":\"$wind\"}]}" >/dev/null
wait_until "the server song" 30 title_is "Second Wind 1"
fact "it plays from the server" "$(plays "$server" && echo server)" server
touch "$W/server/down"
rpc libraries.retry "{\"library\":\"$server\"}" >/dev/null
sleep 1
fact "playback goes on as the server goes" "$(status 'd["state"]')" playing
# queued only now, so nothing of theirs was fetched ahead
rpc queue.add "{\"tracks\":[{\"library\":\"$server\",\"id\":\"$one\"},{\"library\":\"$server\",\"id\":\"$three\"},{\"library\":\"$disk\",\"id\":\"$boats\"}]}" >/dev/null
rpc player.next '{}' >/dev/null
wait_until "the song that has a copy" 30 title_is "First Light 1"
fact "it changes to the own file" "$(status 'd.get("playsFrom", "") or d["track"]["library"]')" "$disk"
rpc player.next '{}' >/dev/null
wait_until "playback to go on past the server-only song" 60 title_is "Paper Boats"
settle 1
note "while the server is away: $(ask notices | tr '\n' ' ') error: $(status 'd.get("error", "")')"
shot 11-server-away
rm "$W/server/down"
rpc libraries.retry "{\"library\":\"$server\"}" >/dev/null
available() { [ "$(rpc libraries.list '{}' | jsonq "[l.get('available') for l in d if l['id'] == '$server'][0]")" = True ]; }
wait_until "the server to be back" 60 available
rpc player.play "{\"tracks\":[{\"library\":\"$server\",\"id\":\"$three\"}]}" >/dev/null
wait_until "the server-only song after the return" 30 title_is "First Light 3"
fact "it plays from the server again" "$(plays "$server" && echo server)" server
rpc player.play "{\"tracks\":[{\"library\":\"$server\",\"id\":\"$one\"}]}" >/dev/null
wait_until "the song with a copy after the return" 30 title_is "First Light 1"
fact "the preferred server's copy plays again" "$(plays "$server" && echo server)" server
settle 1
shot 12-server-back
cp "$XDG_STATE_HOME/dmusic/daemon.log" "$W/out/daemon.log" 2>/dev/null
note "scenario took $SECONDS s"
[ "$failed" = 0 ]
