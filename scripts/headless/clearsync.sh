# Sync now on a server library that suddenly lists nothing: the sync removes nothing and asks first ("No tracks left on the server", what it clears, including that the favorites' downloads go), Cancel keeps everything and shows no failure toast, Remove tracks empties the library, its favorites and the downloads kept for its favorites (the Cached tracks row then shows 0), and a library that is back syncs again with no question. Needs SERVER=1.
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
eq() { [ "$("${@:2}")" = "$1" ]; }

lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi
tracks() { rpc browse.tracks "{\"library\":\"$lib\",\"limit\":1}" | jsonq 'd["total"]'; }
hearts() { rpc marks.favorites '{}' | jsonq "sum(1 for t in d.get('tracks', []) if t['library'] == '$lib')"; }
lastscan() { rpc libraries.list '{}' | jsonq "[l['lastScan'] for l in d if l['id'] == '$lib'][0]"; }

# two hearts on the server, so the dialog has favorites to count
ids=$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":2}" | jsonq '" ".join(t["id"] for t in d["tracks"])')
for id in $ids; do
    rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"$id\",\"favorite\":true}" >/dev/null
done
hearted=$(date +%s)
wait_until "two favorites" 20 eq 2 hearts
# the badge of the page's "Cached tracks" row once nothing is cached
no_cached() { ask shown "0 tracks · 0 MB"; }
copies() { rpc cache.list "{\"library\":\"$lib\"}" 100000 | jsonq 'len(d)'; }
rpc cache.addRule '{"kind":"favorites"}' >/dev/null
downloaded=2
wait_until "the favorites' downloads" 60 eq "$downloaded" copies
full=$(tracks)
fact "the library holds its tracks" "$([ "$full" -gt 0 ] && echo 1)" 1

ui settings "libraries/$lib"
settle 3
syncs=$(lastscan)
# A sync leaves hearts of its own second alone, and only one it has seen on the server counts in the dialog.
wait_until "a second after the hearts" 5 eval '[ "$(date +%s)" -gt "$hearted" ]'
fact "Sync now found" "$([ "$(ask press "Sync now" -1)" -ge 1 ] && echo 1)" 1
wait_until "a sync that ends" 20 eval '[ "$(lastscan)" != "$syncs" ]'
settle 1
fact "no question while the server lists everything" "$(ask shown "No tracks left on the server")" 0

touch "$W/server/empty"
ask press "Sync now" -1 >/dev/null
wait_until "the question" 20 eval '[ "$(ask shown "No tracks left on the server")" -ge 1 ]'
settle 1
shot clearsync-dialog
fact "Cached tracks counts the copies before the clear" "$(no_cached)" 0
fact "the dialog counts what goes and says the favorites' cached tracks go" "$(ask shown "This will remove $full tracks and 2 favorites from this device. Cached copies of these favorites are also deleted.")" 1
fact "nothing is removed before the answer" "$(tracks) $(hearts) $(copies)" "$full 2 $downloaded"
fact "Remove tracks is offered" "$([ "$(ask shown "Remove tracks")" -ge 1 ] && echo 1)" 1

ask press Cancel 0 >/dev/null
settle 1
fact "Cancel closes the dialog" "$(ask shown "Cancel")" 0
fact "Cancel keeps the library" "$(tracks) $(hearts) $(copies)" "$full 2 $downloaded"
fact "no failure toast" "$(ask mainShown "Couldn't scan Server")" 0
shot clearsync-cancelled

ask press "Sync now" -1 >/dev/null
wait_until "the question again" 20 eval '[ "$(ask shown "Cancel")" -ge 1 ]'
settle 1
fact "Remove tracks found" "$(ask press "Remove tracks" 0)" 1
wait_until "the library emptied" 20 eq 0 tracks
settle 1.5
fact "the favorites go with it" "$(hearts)" 0
wait_until "the favorites' downloads gone" 30 eq 0 copies
fact "no question after the answer" "$(ask shown "Cancel")" 0
wait_until "Cached tracks to show 0" 10 eq 1 no_cached
fact "Cached tracks shows 0 after Remove tracks" "$(ask shown "Cached tracks") $(no_cached)" "1 1"
shot clearsync-cleared

# the server is back: the next sync fills the library again, with no question
rm "$W/server/empty"
ask press "Sync now" -1 >/dev/null
wait_until "the library filled again" 30 eq "$full" tracks
fact "no question when the server is back" "$(ask shown "Cancel")" 0

[ "$failed" = 0 ]
