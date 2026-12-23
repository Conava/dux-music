# Offline rules end to end against the fake server: the Cache and Download to folder cards, the save location (ask, a fixed folder, Open folder, Change picked and cancelled), copies by rule, Add rule for all servers and for a library, delete (after the Undo toast), delete and exclude, Cache again and a second library. A server album saved as files.
# Needs SERVER=1.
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
# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
# until_one COMMAND...: the command's output is 1 within 60 s
until_one() {
    for _ in $(seq 1 120); do
        [ "$("$@")" = 1 ] && return 0
        sleep 0.5
    done
    return 1
}
# eq WANT CMD...: the command's output is WANT, for wait_until
eq() { [ "$("${@:2}")" = "$1" ]; }
folder_of() { rpc save.status '{}' | jsonq 'd["location"]["folder"]'; }
count() { rpc cache.list "{\"library\":\"$lib\"}" 100000 | jsonq 'len(d)'; }
copies() { [ "$(count)" = "$1" ] && echo 1; }
excluded() { rpc cache.tracks "{\"library\":\"$lib\",\"excluded\":true}" 100000 | jsonq 'd["total"]'; }
# rows of the open sub-page, in order: the nth press of "Delete" is the row at that place in cache.tracks
place() { rpc cache.tracks "{\"library\":\"$lib\",\"limit\":500}" 100000 | jsonq "[i['track']['id'] for i in d['items']].index('$1')"; }

lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi

# a new install keeps what was played; the counts below are about the rules added here
fact "the rule of a new install" "$(rpc cache.status '{}' | jsonq '[(r["kind"], r["library"] if "library" in r else "", r["limit"]["bytes"]) for r in d["rules"]]')" "[('played', '', 10000000000)]"
ui settings downloads
settle 2
# the settings window opens small: maximize it so the whole rules list shows
hyprctl dispatch 'hl.dsp.window.fullscreen({mode="maximized"})' >/dev/null
settle 2
shot downloads-new-install
rpc cache.removeRule '{"kind":"played"}' >/dev/null

# two favorites and an album, kept by rules; one track kept by hand
for t in tr-1-1-1 tr-2-1-1; do
    rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"$t\",\"favorite\":true}" >/dev/null
done
rpc cache.addRule '{"kind":"favorites"}' >/dev/null
rpc cache.addRule "{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"al-1-2\"}" >/dev/null
until_one copies 8
fact "copies by rules" "$(count)" 8
rpc cache.keep "{\"tracks\":[\"$lib:tr-1-1-3\"],\"keep\":true}" >/dev/null
until_one copies 9
fact "copy kept by hand" "$(count)" 9

# a server's album is saved as the files it has, and a deleted one comes back when it is saved again
mkdir -p "$W/saved"
item="{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"al-1-1\"}"
save_album() { rpc save.item "${item%\}},\"folder\":\"$W/saved\"}" >/dev/null; }
save_state() { rpc save.state "{\"items\":[$item]}" | jsonq '(lambda i: "%s %s of %s" % (i["state"], i["done"], i["total"]))(d["items"][0])'; }
saved_all() { [[ "$(save_state)" =~ ^done\ ([1-9][0-9]*)\ of\ ([0-9]+)$ && "${BASH_REMATCH[1]}" = "${BASH_REMATCH[2]}" ]]; }
save_album
wait_until "the saved files" 60 saved_all
sums() { find "$@" -type f -exec sha256sum {} + | cut -d' ' -f1 | sort -u; }
fact "saved files that aren't the server's" "$(comm -23 <(sums "$W/saved") <(sums "$W" -path "$W/saved" -prune -o -type f) | wc -l)" 0
first=$(find "$W/saved" -type f | sort | head -1)
rm "$first"
fact "a deleted file shows" "$(saved_all && echo yes || echo no)" no
save_album
wait_until "the deleted file" 60 saved_all
fact "the deleted file is back" "$([ -s "$first" ] && echo yes || echo no)" yes

ui settings downloads
settle 2
shot downloads-rules
# one card per action; the rules of both sit in their own groups
fact "Download to folder card" "$(ask shown "Download to folder")" 1
fact "Cache card" "$(ask shown "Cache")" 1
fact "Cached tracks row" "$(ask shown "Cached tracks")" 1
fact "rule in Cache automatically" "$(ask shown "Album · Second Wind")" 1
fact "the YouTube Music file format is hidden for a server" "$(ask shown "YouTube Music file format")" 0
fact "the old words are gone" "$(( $(ask shown "Clear all downloads") + $(ask shown "Downloaded tracks") + $(ask shown "Download on metered connections") + $(ask shown "Keep automatically") + $(ask shown "Save automatically") ))" 0

# Download location: asking first, a fixed folder after
mode() { rpc save.status '{}' | jsonq 'd["location"]["mode"]'; }
fact "the location asks by default" "$(mode)" ask
fact "Always the same folder found" "$(ask press "Always the same folder" 0)" 1
wait_until "the fixed mode" 10 eq folder mode
settle 1.5
shot downloads-save-fixed
fact "the folder starts as the downloads folder" "$(rpc save.status '{}' | jsonq 'd["location"]["default"]')" True
printf '#!/bin/sh\necho "$1" >>"%s"\n' "$W/out/opened.txt" >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
rm -f "$W/out/opened.txt"
mkdir -p "$W/home/Downloads"
fact "Open folder found" "$(ask press "Open folder" 0)" 1
wait_until "the opener" 10 test -s "$W/out/opened.txt"
fact "Open folder opens the save location" "$(tail -1 "$W/out/opened.txt")" "$(rpc save.status '{}' | jsonq 'd["location"]["folder"]')"
# Change opens the picker; a pick sets the folder, a cancel leaves it
mkdir -p "$W/chosen"
fact "Change found" "$(ask press Change 0)" 1
settle 1.5
pointer m 1280 740
click 1410 492
wtype -M ctrl -k a -m ctrl
wtype "$W/chosen"
wtype -k Return
settle 1.5
click 1627 992
wait_until "the chosen folder" 10 eq "$W/chosen" folder_of
fact "the picked folder is the location" "$(folder_of)" "$W/chosen"
fact "Change found again" "$(ask press Change 0)" 1
settle 1.5
pointer m 1280 740
wtype -k Escape
settle 1.5
fact "a cancelled pick keeps the folder" "$(folder_of)" "$W/chosen"
ask press "Ask every time" 0 >/dev/null
wait_until "the asking mode" 10 eq ask mode
settle 1.5
shot downloads-save-ask
fact "the folder stays while asking" "$(folder_of)" "$W/chosen"

# Add rule: the sheet has a section for all servers and one for the library
rules() { rpc cache.status '{}' | jsonq 'len(d["rules"])'; }
fact "rules before Add" "$(rules)" 2
# the save card's group has an Add of its own, before this one
fact "Add rule found in both groups" "$(ask press "Add" 0)" 2
settle 1
shot downloads-add-sheet
fact "Favorites picked in the sheet" "$(ask pickNth Favorites 0)" true
settle 1
shot downloads-add-taken-scope
# the dialog's Add is the last
dialog_add() { [ "$(ask press Add -1)" -ge 1 ] && echo yes; }
fact "Add found in the rule dialog" "$(dialog_add)" yes
settle 1
# Favorites exists for all servers, so adding it again for All servers is blocked
fact "Add blocked for the taken scope" "$(rules)" 2
fact "rule dialog still open" "$(ask press Cancel 0)" 1
settle 1

# from the library's section the scope is implied; editing a rule offers it
ask press "Add" 0 >/dev/null
settle 1
shot downloads-library-add-sheet
fact "Recently played picked in the library section" "$(ask pickNth "Recently played" -1)" true
settle 1
shot downloads-library-add-dialog
fact "no scope choice when adding" "$(ask shown Scope)" 0
fact "library rule added" "$(dialog_add)" yes
settle_rules() { [ "$(rules)" = "$1" ] && echo 1; }
until_one settle_rules 3
fact "rules after adding from the library section" "$(rpc cache.status '{}' | jsonq '[r["library"] for r in d["rules"] if r["kind"] == "played"]')" "['$lib']"
sleep 1
fact "Edit of the all servers rule found" "$(ask press Edit 0)" 2
settle 1
shot downloads-edit-dialog
fact "scope choice when editing" "$(ask shown Scope)" 1
fact "edit dialog closes" "$(ask press Cancel 0)" 1
settle 1
# Recently played would keep tracks once something plays; the counts below are about the other rules
rpc cache.removeRule "{\"library\":\"$lib\",\"kind\":\"played\",\"id\":\"\"}" >/dev/null

fact "Cached tracks opens its page" "$(ask press "Cached tracks" 0)" 1
settle 2
fact "library page open" "$(ask shown "Remove all cached tracks")" 1
shot downloads-library

# no rule holds it: deleted without a question, once the Undo toast is gone
fact "row of the hand-kept track found" "$(ask press Delete "$(place tr-1-1-3)")" "9"
fact "hand-kept track waits for the Undo toast" "$(count)" 9
until_one copies 8
fact "hand-kept track deleted" "$(count)" 8
fact "no exclusion yet" "$(excluded)" 0

# a rule holds it: the dialog asks
fact "row of the favorite found" "$(ask press Delete "$(place tr-1-1-1)")" "8"
settle 1
shot downloads-delete-dialog
fact "delete dialog drawn" "$(dimmed downloads-library downloads-delete-dialog)" 1
pressed=$(ask press "Delete and exclude" 0)
fact "delete dialog shows its buttons" "$([ "$pressed" = 1 ] && echo 1 || echo "no, got $pressed")" 1
until_one copies 7
fact "copies after delete and exclude" "$(count)" 7
fact "excluded tracks" "$(excluded)" 1

# a sync doesn't fetch it again
rpc libraries.scan "{\"id\":\"$lib\"}" >/dev/null
sleep 8
fact "excluded track not fetched by the next sync" "$(count)" 7
fact "still excluded after the sync" "$(excluded)" 1
fact "status counts the exclusion" "$(rpc cache.status '{}' | jsonq '[l["excluded"] for l in d["libraries"] if l["library"] == "'"$lib"'"][0]')" 1

ui settings downloads
settle 2
shot downloads-rules-excluded
fact "Excluded tracks row opens its page" "$(ask press "Excluded tracks" 0)" 1
settle 2
shot downloads-excluded
fact "Cache again found" "$(ask press "Cache again" 0)" 1
until_one copies 8
fact "copy back after Cache again" "$(count)" 8
fact "no exclusion left" "$(excluded)" 0

# a second server library: its rows are named by it
rpc libraries.add "{\"kind\":\"subsonic\",\"name\":\"Server Two\",\"url\":\"http://127.0.0.1:$(cat "$W/server/port")\",\"username\":\"second\",\"password\":\"headless\",\"auth\":\"token\"}" >/dev/null
ui settings downloads
settle 4
shot downloads-two-servers
fact "each library has its Cached tracks row" "$(ask shown "Cached tracks · Server Two")" 1

# a turned-off library with a rule keeps its row and says it is off
two=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["name"] == "Server Two"][0]')
rpc cache.addRule "{\"library\":\"$two\",\"kind\":\"album\",\"id\":\"al-1-2\"}" >/dev/null
rpc libraries.setEnabled "{\"library\":\"$two\",\"enabled\":false}" >/dev/null
sleep 2
shot downloads-library-off
fact "turned-off row says so" "$(ask shown "Turned off in settings")" 1

# the library's page and its scrobbling rows
ui settings libraries
settle 2
ask press Server 0 >/dev/null
settle 2
shot library-page

[ "$failed" = 0 ]
