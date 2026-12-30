# The connection settings of a server library (the one Connection row, a second address, refused over plain http, the
# header dialog), playback going on at the second address when the first server dies, a server that stops sending,
# and a server whose certificate is accepted by its fingerprint in the Add source dialog. The queue is saved on the
# server, and one another device left there is offered on the continue card and taken over by its button. On a network
# it wasn't confirmed on, a plain first address is held back, which the second address row says, with a button that
# uses it there. Needs SERVER=1 and openssl.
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
here_dir=$(dirname "$LIB")
first=${SERVER_PIDS##* }
python3 -I "$here_dir/fakesubsonic.py" "$W/server/manifest.json" "$W/server/port2" 2>"$W/out/fakesubsonic2.log" &
SERVER_PIDS="$SERVER_PIDS $!"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=home -addext "subjectAltName=IP:127.0.0.1" \
    -keyout "$W/server/key.pem" -out "$W/server/cert.pem" 2>"$W/out/openssl.log"
python3 -I "$here_dir/fakesubsonic.py" "$W/server/manifest.json" "$W/server/port3" "$W/server/cert.pem" "$W/server/key.pem" 2>"$W/out/fakesubsonic3.log" &
SERVER_PIDS="$SERVER_PIDS $!"
wait_for "the second server's port" 30 test -s "$W/server/port2"
wait_for "the https server's port" 30 test -s "$W/server/port3"

lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]')
field() { rpc libraries.list '{}' | jsonq "[l for l in d if l['id'] == '$lib'][0].get('config', {}).get('$1', '')"; }

ui settings "libraries/$lib"
settle 2
shot connection-collapsed
fact "one Connection row until it is used" "$(ask shown "Second address") $([ "$(ask press Connection 0)" -ge 1 ] && echo 1)" "0 1"
settle 1
shot connection-rows
fact "the rows open" "$(ask press "Second address" 0)" 1
settle 1
wtype "http://192.168.1.9:4533"
ask press Save -1 >/dev/null
settle 2
shot connection-plain-refused
fact "a plain second address is refused" "$([ "$(ask shown "A second address has to use https.")" -ge 1 ] && echo 1) $(field secondUrl)" "1 "
wtype -M ctrl -k a -m ctrl
wtype "http://127.0.0.1:1"
ask press Save -1 >/dev/null
settle 3
shot connection-second-dead
fact "a second address that doesn't answer is saved and named" "$([ "$(ask shown "Saved. Server unreachable")" -ge 1 ] && echo 1) $(field secondUrl)" "1 http://127.0.0.1:1"
wtype -M ctrl -k a -m ctrl
wtype "http://127.0.0.1:$(cat "$W/server/port2")"
ask press Save -1 >/dev/null
settle 2
fact "the second address is saved" "$(field secondUrl)" "http://127.0.0.1:$(cat "$W/server/port2")"
ask press "Add header" 0 >/dev/null
settle 1
wtype "X-Access-Key"
wtype -k Return
wtype "s3cret"
shot connection-header-dialog
wtype -k Return
settle 2
shot connection-used
fact "the header is listed by name" "$([ "$(ask shown "X-Access-Key")" -ge 1 ] && echo 1)" 1

track=$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":1}" | jsonq 'd["tracks"][0]["id"]')
rpc player.play "{\"tracks\":\"$lib:$track\"}" >/dev/null
playing() { rpc player.status '{}' | jsonq 'd["state"]'; }
wait_until "the server track plays" 20 eval '[ "$(playing)" = playing ]'
kill "$first"
# a new track after the first server is gone comes from the second
next=$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":2}" | jsonq 'd["tracks"][1]["id"]')
rpc player.play "{\"tracks\":\"$lib:$next\"}" >/dev/null
position() { rpc player.status '{}' | jsonq 'int(d["position"])'; }
wait_until "playback goes on at the second address" 30 eval '[ "$(playing)" = playing ] && [ "$(position)" -ge 2 ]'
fact "playing from the second address" "$(playing)" playing

rpc player.stop '{}' >/dev/null
# a server that answers everything but never sends the song
silent=$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":3}" | jsonq 'd["tracks"][2]["id"]')
name=$(rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['id'] == '$lib'][0]")
touch "$W/server/silent"
rpc player.play "{\"tracks\":\"$lib:$silent\"}" >/dev/null
toast() { ask shown "$name isn't responding"; }
wait_until "the window says that the server isn't responding" 30 eval '[ "$(toast)" -ge 1 ]'
shot server-not-responding
fact "playback stops instead of waiting" "$(playing)" stopped
rm "$W/server/silent"
rpc libraries.retry "{\"library\":\"$lib\"}" >/dev/null

# another server, whose certificate nobody signed
ui settings libraries
settle 2
ask press "Add source" 0 >/dev/null
settle 1
ask press Server -1 >/dev/null
settle 1
ask press "Subsonic" -1 >/dev/null
settle 1
wtype "127.0.0.1:$(cat "$W/server/port3")"
wtype -k Return
settle 3
shot certificate-offer
fact "the fingerprint is offered" "$([ "$(ask press Accept -1)" -ge 1 ] && echo 1)" 1
settle 3
shot certificate-accepted
fact "the sign-in form follows" "$([ "$(ask shown "User name")" -ge 1 ] && echo 1)" 1

# the library's own server again, now at its second address
rpc player.play "{\"tracks\":\"$lib:$next\"}" >/dev/null
wait_until "a track plays again" 20 eval '[ "$(playing)" = playing ]'
ask press Cancel -1 >/dev/null
settle 1
ui closeSettings
settle 1
second="http://127.0.0.1:$(cat "$W/server/port2")/rest"
saved() { curl -sf "$second/getPlayQueue" | python3 -I -c 'import json,sys
q = json.load(sys.stdin)["subsonic-response"].get("playQueue", {})
print(q.get("current", ""))'; }
wait_until "the queue is saved on the server" 20 eval '[ "$(saved)" = "$next" ]'
fact "the queue is saved on the server" "$(saved)" "$next"
rpc player.stop '{}' >/dev/null
# the save that follows the stop must not land on top of the other device's
sleep 5
# another device leaves its queue on the server
curl -sf "$second/savePlayQueue?id=$next&id=$track&current=$track&position=4000" >/dev/null
go tracks
go home
offered() { ask objectText continueRemoteText; }
wait_until "the other device's queue is offered" 20 eval '[ -n "$(offered)" ]'
settle 1
shot queue-offered
fact "nothing plays until asked" "$(playing)" stopped
clickrect continueRemote
wait_until "the other device's queue plays" 30 eval '[ "$(playing)" = playing ]'
settle 1
shot queue-taken
fact "its track, part way in" "$(rpc player.status '{}' | jsonq 'd["track"]["id"], d["index"], d["position"] >= 4')" "('$track', 1, True)"
fact "the offer is gone" "$(offered)" ""
rpc player.stop '{}' >/dev/null
# a plain first address beside an https one is held back on a network it wasn't confirmed on
port2=$(cat "$W/server/port2")
port3=$(cat "$W/server/port3")
other=$(rpc libraries.add "{\"kind\":\"subsonic\",\"url\":\"http://0.0.0.0:$port2\",\"username\":\"elsewhere\",\"password\":\"pw\",\"name\":\"Cabin\"}" | jsonq 'd["id"]')
print=$(openssl x509 -in "$W/server/cert.pem" -noout -fingerprint -sha256 | sed 's/.*=//; s/://g')
rpc libraries.setConnection "{\"library\":\"$other\",\"certificate\":\"127.0.0.1:$port3\",\"fingerprint\":\"$print\"}" >/dev/null
rpc libraries.setConnection "{\"library\":\"$other\",\"secondAddress\":\"https://127.0.0.1:$port3\"}" >/dev/null
state=$(find "$W" -name "$other.reach.json" | head -1)
python3 -I -c 'import json,sys
k = json.load(open(sys.argv[1]))
k["networks"] = ["02:00:00:00:00:01"]
json.dump(k, open(sys.argv[1], "w"))' "$state"
rpc libraries.retry "{\"library\":\"$other\"}" >/dev/null
held() { rpc libraries.list '{}' | jsonq "[l.get('otherNetwork', False) for l in d if l['id'] == '$other'][0]"; }
fact "the first address is held back elsewhere" "$(held)" True
ui settings "libraries/$other"
settle 2
shot connection-held
row=$(printf "https://127.0.0.1:%s\nThe first address isn't used on unknown networks." "$port3")
fact "the row says so" "$(ask shown "$row")" 1
fact "Use here found" "$([ "$(ask press "Use here" 0)" -ge 1 ] && echo 1)" 1
wait_until "the network is confirmed" 20 eval '[ "$(held)" = False ]'
settle 1.5
shot connection-confirmed
fact "the sentence goes" "$(ask shown "$row")" 0
fact "the button goes" "$(ask shown "Use here")" 0

# the Privacy page links to the queue's switch on the source's page
ui settings online
wait_until "the Online services page" 10 eval '[ "$(ask shown "Sync play queue")" -ge 1 ]'
read -r wx wy < <(winat "Dux Music Settings")
pointer m "$((wx + 600))" "$((wy + 500))"
pointer w 30
settle 1.5
shot online-queue
fact "the queue link is listed, without a switch" "$([ "$(ask shown "Saves the play queue to Server, replacing the one stored there.")" -ge 1 ] && ! ask props DToggle text | grep -q "Sync play queue" && echo 1)" 1
ask settingsReveal syncQueueLink >/dev/null
settle 0.5
read -r x y w h _ <<<"$(ask rect syncQueueLink)"
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
wait_until "the source's page" 10 eval '[ "$(ask shown "Sync play queue")" -ge 1 ] && ask props DToggle text | grep -q "Sync play queue"'
settle 1
shot online-queue-source

[ "$failed" = 0 ] || exit 1
