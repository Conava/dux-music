# A server library's page: rename through the Name dialog, the scrobbling switch and Back. Add source refuses a
# missing folder. The Sources tab opens a source, plays its folder and goes back up. Needs SERVER=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
# until_one COMMAND...: the command's output is 1 within 30 s
until_one() {
    for _ in $(seq 1 60); do
        [ "$("$@")" = 1 ] && return 0
        sleep 0.5
    done
    return 1
}

lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi
ui settings libraries
settle 2
fact "list row opens the page" "$(ask press Server 0)" 1
settle 2
shot library-server

fact "Name row found" "$(ask press Name 0)" 1
settle 1
shot library-name-dialog
wtype Renamed
settle 0.5 150
wtype -k Return
named() { [ "$(rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['id'] == '$lib'][0]")" = Renamed ] && echo 1; }
until_one named
fact "renamed through the Name dialog" "$(rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['id'] == '$lib'][0]")" Renamed

off() { rpc scrobble.status '{}' | jsonq "int('$lib' in (d.get('noServerLibraries') or []))"; }
fact "plays reported to the server" "$(off)" 0
sleep 1
fact "scrobble switch found" "$([ "$(ask press "Report plays to Renamed" 0)" -ge 1 ] && echo 1)" 1
until_one off
fact "plays no longer reported to the server" "$(off)" 1
shot library-scrobble-off

fact "header Back found" "$(ask press Back 0)" 1
settle 1
fact "header Back goes back" "$(ask settingsSub | tr -d '\n')" ""

# the Add source dialog keeps itself open on a refusal and names what it refused
fact "Add source found" "$([ "$(ask press "Add source" 0)" -ge 1 ] && echo 1)" 1
settle 1
fact "Music folder card found" "$([ "$(ask press "Music folder" -1)" -ge 1 ] && echo 1)" 1
settle 0.5 150
wtype "$W/nope"
settle 0.5 150
ask press Add -1 >/dev/null
refusal() { [ "$(ask shown "$1")" -ge 1 ] && echo 1; }
until_one refusal "Folder not found: $W/nope"
fact "a missing folder is named" "$(refusal "Folder not found: $W/nope")" 1
shot library-add-refused
wtype -k Escape
settle 1

# ---- the Library's Sources tab and a source's folders, on a drive of its own
road() { # road DIR/FILE TITLE TRACK
    mkdir -p "$W/drive/${1%/*}"
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((300 + $3 * 40)):duration=30" -metadata title="$2" \
        -metadata artist=Driver -metadata album="${1%/*}" -metadata track="$3" "$W/drive/$1" </dev/null || exit 1
}
road Trip/1.flac "Trip One" 1
road Trip/2.flac "Trip Two" 2
road Walk/1.flac "Walk One" 1
ui closeSettings
drive=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Drive\",\"folders\":[\"$W/drive\"]}" | jsonq 'd["id"]')
drive_in() { [ "$(rpc browse.tracks "{\"library\":\"$drive\",\"limit\":1}" | jsonq 'd["total"]')" = 3 ] && echo 1; }
until_one drive_in
folder_at() { ask props SourcesPage path | jsonlist 'd[0]'; }
jsonlist() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }
queue() { rpc queue.list '{}' | jsonq "$1"; }
ui go collection
settle 1.5
clickunder pageTabs Sources
settle 2
shot sources
clickunder sourcesPage Drive
settle 2
fact "a local source with one folder opens in it" "$(folder_at)" drive
clickunder sourcesPage Play
settle 2
fact "Play takes everything below" "$(queue '"%d %s" % (len(d["items"]), d["origin"]["kind"])')" "3 folder"
shot folders
wtype -k BackSpace
settle 1.5
fact "Backspace goes up to the sources" "$(folder_at)" ""

[ "$failed" = 0 ]
