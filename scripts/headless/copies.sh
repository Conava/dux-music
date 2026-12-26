# A song that several libraries have. A YouTube Music song with an own file plays the file and asks the fake YouTube
# for no stream; its menu lists both under "Also in", picking the other goes on there at the same place, the file's
# removal leaves the stream, and the preferred library decides where nothing was picked. A server song with an own
# file plays the file too. With the rules of a new install, a song playing from its file is not downloaded from the
# service, and with the service out of reach the file plays also where the service was preferred. Shots: copies-menu,
# copies-picked, copies-setting. Needs SERVER=1 YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
# headless-timeout: 500
# headless-new-install
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
if [ -z "${YTM:-}" ] || [ -z "${SERVER:-}" ]; then
    fail "needs SERVER=1 YTM=1"
    exit 1
fi
rjq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
library() { rpc libraries.list '{}' | rjq "([l['id'] for l in d if l['kind'] == '$1'] or [''])[0]"; }
synced() { [ "$(rpc libraries.list '{}' | rjq "[l.get('synced', False) for l in d if l['kind'] == 'ytmusic'] == [True]")" = True ]; }
status() { rpc player.status '{}' | rjq "$1"; }
plays_from() { [ "$(status 'd.get("playsFrom", "")')" = "$1" ] && [ "$(status 'd["state"] == "playing" and not d["loading"]')" = True ]; }
# asked: how many streams the fake YouTube was asked for
asked() { ytstate 'd["calls"].get("player", 0) + d["calls"].get("media", 0)'; }
# copies LIBRARY ID: "library:plays ..." as the daemon lists them
copies() { rpc tracks.copies "{\"library\":\"$1\",\"id\":\"$2\"}" | rjq '" ".join(c["library"] + ":" + str(int(c["plays"])) for c in d["copies"])'; }
has_copies() { [ -n "$(copies "$1" "$2")" ]; }
# own_file TITLE ARTIST ALBUM SECONDS
own_file() {
    mkdir -p "$W/music/$2/$3"
    ffmpeg -nostdin -loglevel error -f lavfi -i "sine=frequency=440:duration=$4" -metadata "title=$1" -metadata "artist=$2" \
        -metadata "album=$3" -y "$W/music/$2/$3/$1.flac"
}
play() { rpc player.play "{\"tracks\":[{\"library\":\"$1\",\"id\":\"$2\"}]}" >/dev/null; }
# menu_on TITLE: right-clicks the track row titled TITLE
menu_on() {
    local x y wx wy
    read -r x y < <(ask rowPoint "$1" 0)
    [ -n "$x" ] || { fail "no row $1"; return 1; }
    read -r wx wy < <(winat)
    rclick "$((wx + x))" "$((wy + y))"
    settle 2
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | rjq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the first sync" 120 synced
# nothing may be queued or looked up behind the songs played here
rpc settings.set '{"autoContinue":"off"}' >/dev/null
disk=$(library local)
ytm=$(library ytmusic)
server=$(library subsonic)
ytm_name=$(rpc libraries.list '{}' | rjq "[l['name'] for l in d if l['id'] == '$ytm'][0]")

# The server's first song gets an own file with the same names and length.
read -r sid title artist album seconds < <(rpc browse.tracks "{\"library\":\"$server\",\"limit\":1}" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)["result"]
t = (d["tracks"] if isinstance(d, dict) else d)[0]
print("\t".join(str(t[k]) for k in ("id", "title", "artist", "album", "duration")).replace(" ", "\u00a0").replace("\t", " "))')
sp=$'\u00a0'
title=${title//$sp/ } artist=${artist//$sp/ } album=${album//$sp/ }
own_file "Dawn Chorus" "Aurora Vale" "First Light" 52
own_file "$title" "$artist" "$album" "$seconds"
rpc libraries.scan "{\"library\":\"$disk\"}" >/dev/null
ui open album "$ytm:MPREb_headlessFirstLight"
settle 2
song=$(rpc browse.album "{\"library\":\"$ytm\",\"id\":\"MPREb_headlessFirstLight\"}" | rjq '[t["id"] for t in d["tracks"] if t["title"] == "Dawn Chorus"][0]')
wait_until "the own file of the YouTube song" 30 has_copies "$ytm" "$song"
fact "copies of the YouTube song: $(copies "$ytm" "$song")"

before=$(asked)
play "$ytm" "$song"
wait_until "the own file to play" 30 plays_from "$disk"
# The default rule downloads what starts playing, unless it plays from a copy.
sleep 5
[ "$(asked)" = "$before" ] || fail "the fake YouTube was asked for a stream or a download ($before -> $(asked): $(ytstate 'd["calls"]'))"
[ "$(status 'd["track"]["library"]')" = "$ytm" ] || fail "the queue entry is no longer the YouTube song"
menu_on "Dawn Chorus"
shot copies-menu
at=$(status 'd["position"]')
# the menu ends with the two libraries, the file's last
wtype -k Up -k Up -k Return
wait_until "the stream to take over" 30 plays_from "$ytm"
shot copies-picked
[ "$(status "d['position'] >= $at - 1")" = True ] || fail "the pick went back from $at to $(status 'd["position"]')"
[ "$(asked)" != "$before" ] || fail "the picked stream was not asked for"
fact "after the pick: $(copies "$ytm" "$song"), position $at -> $(status 'd["position"]')"

# A changed preference forgets the pick; then the file goes.
rpc settings.set "{\"preferredLibrary\":\"$disk\"}" >/dev/null
play "$ytm" "$song"
wait_until "the preferred file to play" 30 plays_from "$disk"
ui settings libraries
settle 3
shot copies-setting
ui closeSettings >/dev/null 2>&1 || true

# Out of reach, the preferred service gives way to the file, for a song queued behind another. The song was never
# streamed, so nothing of the service's is on this device.
read -r song2 title2 seconds2 < <(rpc browse.album "{\"library\":\"$ytm\",\"id\":\"MPREb_headlessFirstLight\"}" | python3 -I -c 'import json, sys
t = [t for t in json.load(sys.stdin)["result"]["tracks"] if t["title"] != "Dawn Chorus"][0]
print(t["id"], t["title"].replace(" ", "_"), t["duration"])')
own_file "${title2//_/ }" "Aurora Vale" "First Light" "$seconds2"
rpc libraries.scan "{\"library\":\"$disk\"}" >/dev/null
wait_until "the own file of the second song" 30 has_copies "$ytm" "$song2"
rpc settings.set "{\"preferredLibrary\":\"$ytm\"}" >/dev/null
touch "$W/ytm/down"
rpc libraries.retry "{\"library\":\"$ytm\"}" >/dev/null
rpc player.play "{\"tracks\":[{\"library\":\"$server\",\"id\":\"$sid\"},{\"library\":\"$ytm\",\"id\":\"$song2\"}]}" >/dev/null
rpc player.next '{}' >/dev/null
queued() { [ "$(status 'd["track"]["id"]')" = "$song2" ] && plays_from "$disk"; }
wait_until "the queued song's file while the service is down" 30 queued
rm "$W/ytm/down"
rpc libraries.retry "{\"library\":\"$ytm\"}" >/dev/null
rm "$W/music/Aurora Vale/First Light/Dawn Chorus.flac"
play "$ytm" "$song"
wait_until "the stream once the file is gone" 30 plays_from "$ytm"

rpc settings.set '{"preferredLibrary":""}' >/dev/null
play "$server" "$sid"
wait_until "the server song's own file to play" 30 plays_from "$disk"
fact "copies of the server song: $(copies "$server" "$sid")"
rpc settings.set "{\"preferredLibrary\":\"$server\"}" >/dev/null
play "$server" "$sid"
wait_until "the preferred server to play" 30 plays_from "$server"

fact "scenario took $SECONDS s"
[ "$failed" = 0 ]
