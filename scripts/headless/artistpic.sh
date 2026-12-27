# A YouTube Music artist page's picture against the fake server: the header's address with the long option list
# loads, and a picture that shows stays when the one the live answer names can't be fetched. Needs YTM=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
synced() { [ "$(rpc libraries.list '{}' | jsonq 'any(l.get("synced") for l in d if l["kind"] == "ytmusic")')" = True ]; }
picture() { ask objectProp artistPicture "$1"; }
shows() { [ "$(picture showsCover)" = true ]; }
live_done() { [ "$(ask props ArtistPage liveDone)" = "[true]" ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the first sync" 120 synced
lib=$(library)

# 1. a picture that fails: the one already showing stays
touch "$W/ytm/badpic"
echo UCheadlessAurora0001 >"$W/ytm/hold"
ui go search
ui open artist "$lib:UCheadlessAurora0001"
wait_until "the picture the library knows" 30 shows
before=$(picture source)
rm "$W/ytm/hold"
wait_until "the live artist answer" 30 live_done
settle 3
fact "the picture still shows" "$(picture showsCover)" true
fact "and is the one from before" "$(picture source)" "$before"
shot artist-failed-picture
rm "$W/ytm/badpic"
# 2. the long option list: the picture the live answer names loads
touch "$W/ytm/widepic"
ui go search
ui open artist "$lib:UCheadlessViolet0003"
wait_until "the live artist answer" 30 live_done
wait_until "the artist's picture" 20 shows
settle 1.5
fact "the live picture has no options left" "$(ask props ArtistPage live | python3 -I -c 'import json, sys; print("=" in json.load(sys.stdin)[0]["artist"]["coverId"])')" False
fact "the picture shows" "$(picture showsCover)" true
shot artist-wide-picture
rm "$W/ytm/widepic"

exit $failed
