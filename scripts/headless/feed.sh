# The YouTube Music page's own shelves: placeholders while the start page loads, then its shelves under Mixes, and a
# click on a song that plays it and queues its radio behind it. Home shows the same shelves. Needs YTM=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
rjq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
library() { rpc libraries.list '{}' | rjq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
synced() { [ "$(rpc libraries.list '{}' | rjq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
titles() { ask props FeedShelves feeds | python3 -I -c 'import json, sys; print([f["id"] for feeds in json.load(sys.stdin) for f in feeds])'; }
titles_are() { [ "$(titles)" = "$1" ]; }
waiting() { [ "$(ask props FeedShelves waiting)" = "$1" ]; }
playing() { [ "$(rpc player.status '{}' | rjq 'd["state"] + " " + d["track"]["title"]')" = "playing $1" ]; }
listed() { ask props Shelf listCount | python3 -I -c 'import json, sys; print(max(n or 0 for n in json.load(sys.stdin)))'; }
queue_is() { [ "$(rpc queue.list '{}' | rjq 'len(d["items"])')" = "$1" ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1200,y=1000})" >/dev/null
settle 2
echo FEmusic_home >"$W/ytm/hold"
: >"$W/ytm/manypicks"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | rjq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 test -n "$(library)"
wait_until "the first sync" 60 synced
lib=$(library)

ui open library "$lib"
wait_until "the library page" 10 ask_is "library/$lib" route
wait_until "the placeholders" 10 waiting "[true]"
settle 1
shot feed-waiting
rm -f "$W/ytm/hold"
wait_until "the start page's shelves" 30 titles_are "['quick-picks', 'albums-for-you', 'sunday-sessions']"
settle 2
fact "every song of the shelf is listed" "$(listed)" 15
shot feed-shelves

clicknamed "Greenhouse, Violet Ember"
wait_until "the clicked song to play" 30 playing Greenhouse
wait_until "its radio behind it" 20 queue_is 15
fact "the queue is the song's radio, from this shelf" "$(rpc queue.list '{}' | rjq '(d["origin"]["kind"], d["origin"]["id"], d["origin"]["shelf"], d["items"][0]["track"]["title"])')" "('radio', 'headless401', 'feed-quick-picks', 'Greenhouse')"
go home
wait_until "the same shelves on Home" 20 titles_are "['quick-picks', 'albums-for-you', 'sunday-sessions']"
settle 2
shot feed-home
expand true
ui act pane queue
settle 1.5
shot feed-radio
[ "$failed" = 0 ]
