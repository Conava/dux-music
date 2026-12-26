# The device picker with cast devices of every kind: CAST=1 make headless SCENARIO=scripts/headless/castdevices.sh
# Checks the search row, the notes below the names, a device that connects and one that doesn't, and that the picker
# stays open meanwhile.
status=0
expect() { # what, seconds, a text the picker shows
    wait_until "$1" "$2" shows "$3" || status=1
}
shows() { [ -n "$(ask namedAll "$1")" ]; }
sent() { grep -q "$1" "$W/cast/commands"; }

dp play "$W/music" >/dev/null 2>&1
settle
touch "$W/cast/none"
element device main
expect "the search row" 5 "Searching for devices…"
settle "" 200
shot 01-searching
rm "$W/cast/none"
expect "the Sonos group" 5 "Living room + Hallway"
settle
shot 02-found
shows "Searching for devices…" && { echo "still searching next to the devices"; status=1; }

clicknamed "Living room + Hallway"
wait_until "the cast to start" 10 sent '"cmd":"queue"' || status=1
settle 1 200
shot 03-connecting
playing() { rpc cast.status '{}' | grep -q '"phase":"casting"'; }
wait_until "the cast to play" 10 playing || status=1
settle
shot 04-playing

failed() { rpc cast.status '{}' | grep -q '"code":"deviceLost"'; }
rpc devices.select '{"outputs":["default"]}' >/dev/null
settle
clicknamed "Attic radio"
wait_until "the failure" 15 failed || status=1
settle
shot 05-failed
clicknamed Close
settle
touch "$W/cast/none"
element device main
expect "the search row again" 5 "Searching for devices…"
searched() { ! shows "Searching for devices…"; }
wait_until "the search row to go" 10 searched || status=1
settle
shot 06-none
[ "$status" = 0 ]
