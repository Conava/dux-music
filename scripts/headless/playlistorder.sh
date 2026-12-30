# A playlist's custom order: dragging a row's number and Ctrl+Up/Down move it and save the order (local playlist and the
# fake server's), a search takes the grips away, and the order holds after the page is opened again. When the server's
# playlist changed on another device, a drag leaves it alone and says so. Undo brings a removed track back. Needs SERVER=1.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
# the titles of the showing rows, top to bottom, comma separated
titles() { ask trackRows | awk -F'|' 'NF { printf "%s%s", sep, $1; sep = "," } END { print "" }'; }
# FIELD of the nth row: 1 title, 2 "X Y W H", 3 grip (1 when its number moves it), 4 and 5 the number's middle
row() { ask trackRows | sed -n "$1p" | cut -d'|' -f"$2"; }
# how many rows have their number as the drag grip
handles() { ask trackRows | awk -F'|' 'NF && $3 == 1' | wc -l; }
# the pointer on the nth row, coming from the left
hover() { # N
    local x y w h wx wy
    read -r x y w h <<<"$(row "$1" 2)"
    read -r wx wy < <(winat)
    pointer m "$((wx + x + w / 2 - 20))" "$((wy + y + h / 2))"
    sleep 0.1
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
    settle 0.5
}
# drag the number of the nth row to the lower half of the mth row
drag() { # N M SHOT
    local hx hy x y w h wx wy ty
    hover "$1"
    hx=$(row "$1" 4)
    hy=$(row "$1" 5)
    read -r x y w h <<<"$(row "$2" 2)"
    read -r wx wy < <(winat)
    ty=$((y + h * 3 / 4))
    pointer m "$((wx + hx))" "$((wy + hy))"
    sleep 0.2
    pointer d
    sleep 0.2
    for step in 1 2 3 4 5 6; do
        pointer m "$((wx + hx))" "$((wy + hy + (ty - hy) * step / 6))"
        sleep 0.08
    done
    sleep 0.4
    shot "$3"
    pointer u
    settle 1.2
}
stored() { # LOCAL_ID: the stored track ids, in order
    rpc localPlaylists.get "{\"id\":\"$1\"}" | jsonq '",".join(t["id"] for t in d.get("tracks", d.get("items", [])))'
}

library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print([l["id"] for l in d if l.get("kind", "local") == "local"][0])')
refs=$(rpc browse.tracks "{\"library\":\"$library\"}" | python3 -I -c '
import json, sys
t = json.load(sys.stdin)["result"]
t = t.get("tracks", t) if isinstance(t, dict) else t
print(json.dumps([{"library": x["library"], "id": x["id"]} for x in t[:6]]))')
local=$(rpc localPlaylists.create "{\"name\":\"Mix\",\"tracks\":$refs}" | jsonq 'd["id"]')
fact "local playlist $local"
ui open playlist ":$local"
settle 2
shot rest
first=$(titles)
fact "rows: $first"
expect "the rows at rest" "$first" "Track 1,Track 2,Track 3,Track 4,Track 5,Track 6"
expect "every number is a grip" "$(handles)" 6
# a drag of the first row's number to the lower half of the fourth
ids_before=$(stored "$local")
playing_before=$(playing)
drag 1 4 number-held
expect "the rows show the drop" "$(titles)" "Track 2,Track 3,Track 4,Track 1,Track 5,Track 6"
shot number-dropped
after=$(stored "$local")
expect "the daemon holds the new order" "$after" "$(python3 -I -c 'import sys; a = sys.argv[1].split(","); a.insert(3, a.pop(0)); print(",".join(a))' "$ids_before")"

# the opened page again
go home
settle 1
ui open playlist ":$local"
settle 2
expect "the order holds after the page is opened again" "$(titles)" "Track 2,Track 3,Track 4,Track 1,Track 5,Track 6"

# keys: the focused row moves with Ctrl+Up and Ctrl+Down
read -r x y w h <<<"$(row 4 2)"
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
sleep 0.2
pointer c
settle 1
wtype -M ctrl -k Up -m ctrl
settle 1
expect "Ctrl+Up moves the focused row up" "$(titles)" "Track 2,Track 3,Track 1,Track 4,Track 5,Track 6"
wtype -M ctrl -k Down -m ctrl
settle 1
expect "Ctrl+Down moves it back" "$(titles)" "Track 2,Track 3,Track 4,Track 1,Track 5,Track 6"
clicknamed "Search in Mix"
settle 0.5
wtype "Track"
settle 1.5
shot searching
hover 2
expect "no grip while a search narrows the list" "$(handles)" 0
# a playlist on the fake server
pl=$(ask playlistId "Server Mix")
ui open playlist "$pl"
settle 3
for _ in $(seq 1 20); do
    [ -n "$(ask playlistOrder "$pl")" ] && break
    sleep 0.5
done
server_before=$(ask playlistOrder "$pl")
fact "server playlist: $server_before"
shot server-rest
drag 1 4 server-held
shot server-dropped
expected=$(python3 -I -c 'import sys; a = sys.argv[1].split(","); a.insert(3, a.pop(0)); print(",".join(a))' "$server_before")
expect "the server playlist's order is the dropped one" "$(ask playlistOrder "$pl")" "$expected"
sleep 1
lib=${pl%%:*}
raw=${pl#*:}
expect "the server saved it" "$(rpc playlists.get "{\"library\":\"$lib\",\"id\":\"$raw\"}" | jsonq '",".join(t["id"] for t in d.get("tracks", d.get("items", [])))')" "$expected"

# another device changes the playlist: straight on the server, so neither the daemon nor the window hears of it
server_rows() {
    curl -s --noproxy "*" --max-time 10 "http://127.0.0.1:$(cat "$W/server/port")/rest/getPlaylist?id=$raw" |
        python3 -I -c 'import json, sys; print(",".join(s["id"] for s in json.load(sys.stdin)["subsonic-response"]["playlist"]["entry"]))'
}
elsewhere() { # IDS, comma separated
    curl -s --noproxy "*" --max-time 10 "http://127.0.0.1:$(cat "$W/server/port")/rest/createPlaylist?playlistId=$raw&songId=${1//,/"&songId="}" >/dev/null
    expect "another device changed the playlist" "$(server_rows)" "$1"
}
says_so() { [ "$(ask mainShown "Couldn't change the playlist" | tr -d '\n')" -gt 0 ]; }
offers_undo() { [ -n "$(ask buttonPoint Undo | tr -d '\n')" ]; }
undo() {
    wait_until "the Undo button" 5 offers_undo
    clicknamed Undo
}
refused() { # WHAT WANTED: the message shows, the server keeps its rows and the window shows them
    wait_until "the message after $1" 8 says_so
    wait_until "the server's rows after $1" 8 ask_is "$2" playlistOrder "$pl"
    settle 1
    shot "refused-${1// /-}"
    expect "the page shows them all after $1" "$(ask trackRows | awk 'NF' | wc -l)" "$(tr , '\n' <<<"$2" | wc -l)"
    expect "$1 left the server's playlist alone" "$(server_rows)" "$2"
}
remove_row() { # N
    local x y w h wx wy
    read -r x y w h <<<"$(row "$1" 2)"
    read -r wx wy < <(winat)
    rclick "$((wx + x + w / 2))" "$((wy + y + h / 2))"
    settle 1
    ask menuTrigger "Remove from playlist" >/dev/null
}
other=$(rpc browse.tracks "{\"library\":\"$lib\"}" | python3 -I -c '
import json, sys
have = sys.argv[1].split(",")
print([t["id"] for t in json.load(sys.stdin)["result"]["tracks"] if t["id"] not in have][-1])' "$expected")
second=$(cut -d, -f2 <<<"$expected")
without_second=$(cut -d, -f1,3- <<<"$expected")

elsewhere "$other,$expected"
drag 1 4 server-stale-held
refused "a move" "$other,$expected"

removed=$(cut -d, -f2 <<<"$other,$expected")
without=$(cut -d, -f1,3- <<<"$other,$expected")
remove_row 2
wait_until "the removal" 8 ask_is "$without" playlistOrder "$pl"
undo
wait_until "the track back in its place" 8 ask_is "$other,$expected" playlistOrder "$pl"
expect "Undo put $removed back on the server" "$(server_rows)" "$other,$expected"
exit $failed
