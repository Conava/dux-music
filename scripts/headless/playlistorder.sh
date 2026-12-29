# headless-timeout: 420
# A playlist's custom order: while the list is sorted by the playlist's own order, unsearched and editable, the number
# of each row is its drag grip (grab cursor, tooltip) and the rows lay out as in any other sort. Dragging a number moves
# the row and saves the order (local playlist and the fake server's), Ctrl+Up and Ctrl+Down move the focused row, a
# search or another sort takes the grips away, and the order holds after the page is opened again. A click on a number or
# a title plays the track. A hovered or keyboard-focused row that a click would play shows a play icon over its cover or
# in place of its number; a grip, a checkbox, the current track, a held Ctrl or a drag (a playlist's tile too) show
# none. Checkboxes never show on hover: Select in the right-click and the ⋮ menu turns the numbers into checkboxes, and
# Escape turns them back. When the server's playlist changed on another device since the window read it, a drag and a
# removal leave it alone, say so and show what the server has. An Undo whose place can't be told any more, after such a
# change or a move of one's own, brings the track back at the end. Needs SERVER=1.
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
# the number cells' x and the titles' places: the same in every sort
numbers() { ask trackRows | awk -F'|' 'NF { printf "%s ", $4 }'; }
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
# what the player has loaded, without the position
playing() { dp status | head -1 | sed 's/ [0-9]*:[0-9][0-9] \/.*//'; }
queue_size() { rpc queue.list '{}' | jsonq 'len(d["items"])'; }
plays() { [ "$(rpc player.status '{}' | jsonq 'd["state"] + " " + (d.get("track") or {}).get("title", "")')" = "playing $1" ]; }
# the play icons showing on rows
hints() { ask countObjects rowPlay; }
# the pointer off the list, onto the window's top strip
away() {
    local wx wy
    read -r wx wy < <(winat)
    pointer m "$((wx + 300))" "$((wy + 8))"
    settle 0.5
}
stored() { # LOCAL_ID: the stored track ids, in order
    rpc localPlaylists.get "{\"id\":\"$1\"}" | jsonq '",".join(t["id"] for t in d.get("tracks", d.get("items", [])))'
}

library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print([l["id"] for l in d if l.get("kind", "local") == "local"][0])')
go tracks
settle 2

# rows with a cover. The restored queue differs by run, so the fifth row is made the current one.
fifth=$(row 5 1)
wclick "$(($(row 5 4) + 50))" "$(row 5 5)"
wait_until "the fifth track to play" 8 plays "$fifth"
dp pause >/dev/null
settle 1
hover 5
expect "the current cover row shows no play icon" "$(hints)" 0
hover 1
shot play-cover
expect "a hovered cover row shows the play icon" "$(hints)" 1
away
expect "and loses it when the pointer leaves" "$(hints)" 0
wtype -M ctrl
hover 2
expect "no play icon while Ctrl is held" "$(hints)" 0
keys_drop
hover 3
expect "the icon is back once Ctrl is released" "$(hints)" 1
for color in white black; do
    magick -size 64x64 "xc:$color" "$W/$color.png"
    ui coverGap "file://$W/$color.png"
    hover 1
    shot "play-on-$color"
    look light
    hover 1
    shot "play-on-$color-light"
    look dark
done
# a cover dragged over other rows
hover 1
read -r wx wy < <(winat)
hx=$((wx + $(row 1 4)))
hy=$((wy + $(row 1 5)))
ty=$((wy + $(row 3 5)))
pointer m "$hx" "$hy"
sleep 0.2
pointer d
sleep 0.2
for step in 1 2 3 4 5 6; do
    pointer m "$((hx + step * 8))" "$((hy + (ty - hy) * step / 6))"
    sleep 0.08
done
settle 0.5
shot play-cover-drag
expect "no play icon while a track is dragged" "$(hints)" 0
pointer u
settle 1
away

# a search result reached with the arrows
go search
ui focusSearch
settle 1
wtype "Test Album"
settle 1.5
# the top result, then the first two tracks
for _ in 1 2 3; do
    wtype -k Down
    settle 0.5
done
shot play-keyboard
expect "the arrows reached the second result" "$(ask focusName | tr -d '\n')" "Track 2, Test Artist"
expect "a row focused with the keys shows the play icon" "$(hints)" 1
wtype -k Escape
wtype -k Escape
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
grid=$(numbers)
hover 2
shot number-hover
expect "a row whose number is a grip shows no play icon" "$(hints)" 0
# the pointer on the number of the nth row
on_number() { # N
    local wx wy
    read -r wx wy < <(winat)
    pointer m "$((wx + $(row "$1" 4) - 10))" "$((wy + $(row "$1" 5)))"
    sleep 0.1
    pointer m "$((wx + $(row "$1" 4)))" "$((wy + $(row "$1" 5)))"
    settle 0.5
}
layer_round() { # the hover layer on the grip: shown once, as wide as high, fully round
    local rect radius
    rect=$(ask rect gripLayer)
    radius=$(ask objectProp gripLayer radius | tr -d '[:space:]')
    read -r _ _ gw gh _ <<<"$rect"
    [ -n "$gw" ] && awk -v w="$gw" -v h="$gh" -v r="$radius" 'BEGIN { exit !(w == h && r * 2 >= w - 0.5) }' && echo round || echo "not round: $rect radius $radius"
}
on_number 2
shot grip-hover
expect "the hovered grip shows a round hover layer" "$(layer_round)" round
expect "the hovered row shows the grip icon" "$(ask props DIcon name | python3 -I -c 'import json, sys; print(json.load(sys.stdin).count("drag_indicator"))')" 1
expect "no checkbox shows on hover" "$(ask props TrackRow selecting | tr -d '[]' | tr ',' '\n' | grep -c true)" 0
expect "the tooltip says what the number does" "$(ask mainShown "Drag to reorder" | tr -d '\n' | awk '{ print ($1 > 0) ? "shown" : "missing" }')" shown

# a plain click plays the row, on its number as on its title
clicked_plays() { # NAME TITLE: whether the click just made starts the track
    for _ in $(seq 1 60); do
        plays "$2" && break
        sleep 0.05
    done
    expect "$1" "$(plays "$2" && echo plays || echo nothing)" plays
}
wclick "$(row 3 4)" "$(row 3 5)"
clicked_plays "a click on a number plays its track" "Track 3"
wclick "$(($(row 5 4) + 50))" "$(row 5 5)"
clicked_plays "a click on a title plays its track" "Track 5"
rpc player.stop '{}' >/dev/null
settle 1

# a drag of the first row's number to the lower half of the fourth
ids_before=$(stored "$local")
playing_before=$(playing)
drag 1 4 number-held
expect "a grip drag plays nothing" "$(playing)" "$playing_before"
expect "the rows show the drop" "$(titles)" "Track 2,Track 3,Track 4,Track 1,Track 5,Track 6"
shot number-dropped
after=$(stored "$local")
expect "the daemon holds the new order" "$after" "$(python3 -I -c 'import sys; a = sys.argv[1].split(","); a.insert(3, a.pop(0)); print(",".join(a))' "$ids_before")"

hover 6
expect "after a drag, hovering another row shows the icon on that row only" "$(ask props DIcon name | python3 -I -c 'import json, sys; print(json.load(sys.stdin).count("drag_indicator"))')" 1
shot icon-after-drop
on_number 5
expect "after a drag, the hover layer on the next grip is round too" "$(layer_round)" round
on_number 3
expect "and on any later hover" "$(layer_round)" round
# nothing stays in a held state: the numbers are still grips and the cells where they were
expect "the grips are all there after a drag" "$(handles)" 6
expect "the number cells stay in place after a drag" "$(numbers)" "$grid"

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
wtype -M ctrl -k Down -m ctrl
settle 1
expect "Ctrl+Down twice moves it down two" "$(titles)" "Track 2,Track 3,Track 4,Track 5,Track 1,Track 6"
shot keys-moved
expect "the keys save the order too" "$(stored "$local")" "$(python3 -I -c 'import sys; a = sys.argv[1].split(","); print(",".join(a[i] for i in [1, 2, 3, 4, 0, 5]))' "$ids_before")"
wtype -M ctrl -k Up -m ctrl
wtype -M ctrl -k Up -m ctrl
wtype -M ctrl -k Up -m ctrl
wtype -M ctrl -k Up -m ctrl
wtype -M ctrl -k Up -m ctrl
settle 1
expect "Ctrl+Up stops at the first row" "$(titles)" "Track 1,Track 2,Track 3,Track 4,Track 5,Track 6"

# a search or another sort takes the grips away; going back to the playlist's order brings them back
clicknamed "Search in Mix"
settle 0.5
wtype "Track"
settle 1.5
shot searching
hover 2
expect "no grip while a search narrows the list" "$(handles)" 0
wtype -M ctrl -k a -m ctrl
wtype -k BackSpace
settle 1.5
hover 2
expect "the grips are back once the search is empty" "$(handles)" 6
clicknamed Title
settle 1.5
hover 2
expect "no grip while sorted by title" "$(handles)" 0
shot sorted-by-title
expect "a hovered numbered row shows the play icon" "$(hints)" 1
away
current=$(rpc player.status '{}' | jsonq 'd["track"]["title"]')
at=$(titles | tr , '\n' | grep -nx "$current" | cut -d: -f1)
hover "$at"
expect "the playing row shows no play icon" "$(hints)" 0
dp pause >/dev/null
settle 1
expect "nor while it is paused" "$(hints)" 0
rpc player.stop '{}' >/dev/null
# a queue row dragged over the list
ui act pane queue
settle 1.5
read -r x y w h <<<"$(row 1 2)"
read -r wx wy < <(winat)
# the queue row's drag handle goes by the track's title
read -r hx hy < <(ask namedAll "$(rpc queue.list '{}' | jsonq 'd["items"][0]["track"]["title"]')" |
    awk -v edge="$((x + w))" '$1 >= edge' | sort -n | awk 'NR == 1 { print int($1 + $3 / 2), int($2 + $4 / 2) }')
[ -n "$hx" ] || fail "no queue row to drag"
pointer m "$((wx + hx))" "$((wy + hy))"
sleep 0.2
pointer d
sleep 0.2
# down first: the handle drags vertically only, then on over the list
for dy in 8 16 30 50 80; do
    pointer m "$((wx + hx))" "$((wy + hy + dy))"
    sleep 0.08
done
for step in 1 2 3 4 5 6; do
    pointer m "$((wx + hx + (x + w / 2 - hx) * step / 6))" "$((wy + hy + 80 + (y + h * 2 - hy - 80) * step / 6))"
    sleep 0.08
done
settle 0.5
shot queue-row-drag
expect "the queue row is being dragged" "$(ask props DDragHandle dragging | tr -d '[]' | tr ',' '\n' | grep -c true)" 1
expect "no play icon while a queue row is dragged" "$(hints)" 0
pointer u
settle 1
ui act pane queue
settle 1.5
expect "the numbers stand where they do in the playlist's order" "$(numbers)" "$grid"
clicknamed "#"
settle 1.5
hover 2
expect "the grips are back in the playlist's order" "$(handles)" 6

# Select: from the right-click menu and from the ⋮ menu; the numbers turn into checkboxes, grips go, Escape ends it
selecting_rows() { ask props TrackRow selecting | tr -d '[]' | tr ',' '\n' | grep -c true; }
selected_rows() { ask props TrackRow selected | tr -d '[]' | tr ',' '\n' | grep -c true; }
read -r x y w h <<<"$(row 3 2)"
read -r wx wy < <(winat)
rclick "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle 1
fact "right-click menu: $(ask menuEntries | python3 -I -c 'import json, sys; print([e["text"] for e in json.load(sys.stdin)])')"
shot select-menu
expect "Select sits right above the entries that take the track away" "$(ask menuEntries | python3 -I -c 'import json, sys; ids = [e["id"] for e in json.load(sys.stdin)]; print(*ids[ids.index("select") + 1:][:2] if "select" in ids else ["none"])')" "hide removeFromPlaylist"
expect "the right-click menu offers Select" "$(ask menuEntries | python3 -I -c 'import json, sys; print(any(e["text"] == "Select" for e in json.load(sys.stdin)))')" True
ask menuTrigger Select >/dev/null
settle 1
shot select-mode
expect "every row shows a checkbox once Select ran" "$(selecting_rows)" 6
expect "only the chosen row is selected" "$(selected_rows)" 1
expect "no grips while selecting" "$(handles)" 0
hover 5
expect "no play icon while selecting" "$(hints)" 0
expect "the numbers stand where they did" "$(numbers)" "$grid"
wtype -k Escape
settle 1
expect "Escape turns the checkboxes back into numbers" "$(selecting_rows)" 0
expect "and the grips come back" "$(handles)" 6
# the ⋮ menu, opened with the Menu key on a focused row
read -r x y w h <<<"$(row 2 2)"
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
pointer c
settle 1
wtype -k Menu
settle 1
expect "the ⋮ menu offers Select" "$(ask menuEntries | python3 -I -c 'import json, sys; print(any(e["text"] == "Select" for e in json.load(sys.stdin)))')" True
ask menuTrigger Select >/dev/null
settle 1
expect "Select from the ⋮ menu selects that row" "$(selected_rows)" 1
expect "and the Select entry is gone while selecting" "$(selecting_rows)" 6
wtype -k Escape
settle 1

# the last row is a place to drop on
drag 1 6 number-last
expect "a drop on the last row moves the track to the end" "$(titles)" "Track 2,Track 3,Track 4,Track 5,Track 6,Track 1"
expect "and the daemon holds it" "$(stored "$local")" "$(python3 -I -c 'import sys; a = sys.argv[1].split(","); a.append(a.pop(0)); print(",".join(a))' "$ids_before")"

# the title of a gripped row still drags the track out, onto the queue
ui act pane queue
settle 1.5
read -r qx qy qw qh _ <<<"$(ask rect queueMore)"
[ -n "$qx" ] || fail "no queue pane to drop on"
read -r wx wy < <(winat)
read -r x y w h <<<"$(row 2 2)"
queued=$(queue_size)
tx=$((wx + x + 160))
ty=$((wy + y + h / 2))
pointer m "$((tx - 5))" "$ty"
sleep 0.2
pointer m "$tx" "$ty"
sleep 0.2
pointer d
sleep 0.2
for step in 1 2 3 4 5 6 7 8; do
    pointer m "$((tx + (wx + qx + qw / 2 - tx) * step / 8))" "$((ty + (wy + qy + 160 - ty) * step / 8))"
    sleep 0.08
done
sleep 0.4
shot title-drag-out
expect "no play icon while a title is dragged out" "$(hints)" 0
pointer u
settle 1.5
expect "dragging a title onto the queue adds the track" "$(queue_size)" "$((queued + 1))"
expect "and the playlist keeps its order" "$(titles)" "Track 2,Track 3,Track 4,Track 5,Track 6,Track 1"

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
remove_row 2
refused "a removal" "$other,$expected"
expect "a refused removal offers no Undo" "$(offers_undo && echo offered || echo none)" none

elsewhere "$expected"
drag 1 4 server-stale-held
refused "a move" "$expected"

remove_row 2
wait_until "the removal" 8 ask_is "$without_second" playlistOrder "$pl"
undo
wait_until "the track back in its place" 8 ask_is "$expected" playlistOrder "$pl"
expect "Undo put $second back on the server" "$(server_rows)" "$expected"

settle 1
remove_row 2
wait_until "the second removal" 8 ask_is "$without_second" playlistOrder "$pl"
elsewhere "$other,$without_second"
undo
wait_until "the track at the end of the changed playlist" 8 ask_is "$other,$without_second,$second" playlistOrder "$pl"
settle 1
shot undo-after-elsewhere
expect "Undo only appended to the changed playlist" "$(server_rows)" "$other,$without_second,$second"
expect "and reports no failure" "$(says_so && echo said || echo quiet)" quiet

now=$(server_rows)
gone=$(cut -d, -f2 <<<"$now")
left=$(cut -d, -f1,3- <<<"$now")
remove_row 2
wait_until "the removal before a move" 8 ask_is "$left" playlistOrder "$pl"
# moved with a key: a drag with its pauses can outlast the Undo toast on a loaded machine
moved=$(python3 -I -c 'import sys; a = sys.argv[1].split(","); a.insert(1, a.pop(0)); print(",".join(a))' "$left")
wclick "$(($(row 1 4) + 50))" "$(row 1 5)"
wtype -M ctrl -k Down -m ctrl
wait_until "the move after a removal" 8 ask_is "$moved" playlistOrder "$pl"
undo
wait_until "the track back at the end" 8 ask_is "$moved,$gone" playlistOrder "$pl"
settle 1
shot undo-after-move
expect "Undo after a move of one's own appends the track" "$(server_rows)" "$moved,$gone"

# a playlist's tile dragged over track rows: the search page lists both once there is a folder to drop on
box=$(rpc localPlaylists.create "{\"name\":\"Track Box\",\"tracks\":$refs}" | jsonq 'd["id"]')
rpc playlistFolders.create "{\"name\":\"Shelved\",\"playlist\":\"$box\"}" >/dev/null
go search
ui focusSearch
settle 1
wtype "Track"
settle 2
# "X Y" of the middle of the playlist's tile, in window points
box_tile() { ask tiles | awk '$1 == "playlist" && /Track Box$/ { print int($2 + $4 / 2), int($3 + $5 / 2); exit }'; }
read -r wx wy < <(winat)
read -r _ wh <<<"$(hyprctl clients -j | python3 -I -c 'import json, sys; print(*next(c["size"] for c in json.load(sys.stdin) if c["title"] == "Dux Music"))')"
pointer m "$((wx + 500))" "$((wy + wh / 2))"
for _ in $(seq 1 12); do
    read -r bx by <<<"$(box_tile)"
    [ -n "$by" ] && [ "$by" -lt "$((wh - 120))" ] && break
    pointer w 1
    settle 0.5
done
shot playlist-tile
row_y=$(ask trackRows | awk -F'|' -v top=80 -v tile="$by" '{ split($2, r, " "); m = r[2] + int(r[4] / 2) } NF && m > top && m < tile - 80 { y = m } END { print y }')
if [ -n "$bx" ] && [ -n "$row_y" ]; then
    pointer m "$((wx + bx))" "$((wy + by))"
    sleep 0.2
    pointer d
    sleep 0.2
    for step in 1 2 3 4 5 6; do
        pointer m "$((wx + bx + step * 10))" "$((wy + by + (row_y - by) * step / 6))"
        sleep 0.08
    done
    settle 0.5
    shot playlist-over-rows
    expect "the dragged playlist is over a track row" "$(ask props TrackRow hovering | tr -d '[]' | tr ',' '\n' | grep -c true)" 1
    expect "no play icon while a playlist is dragged" "$(hints)" 0
    pointer u
    settle 1
    hover_y=$((row_y - 1))
    pointer m "$((wx + bx + 61))" "$((wy + hover_y))"
    settle 0.5
    expect "the play icon is back after the drop" "$(hints)" 1
else
    fail "no playlist tile and track row in one view"
fi
wtype -k Escape
wtype -k Escape
ui open playlist ":$local"
settle 2

# a narrow window has no columns, and a right-to-left language puts the number at the other end
ui open playlist ":$local"
settle 2
hyprctl dispatch "hl.dsp.window.resize({x=700,y=900})" >/dev/null
settle 2
hover 2
shot number-narrow
expect "the numbers are grips in a narrow window" "$(handles)" 6
ui pref language '"ar"'
settle 2.5
hover 2
shot number-rtl
expect "the numbers are grips right to left" "$(handles)" 6
read -r x _ w _ <<<"$(row 2 2)"
expect "right to left puts the number at the right end, where the row starts" "$([ "$(row 2 4)" -gt "$((x + w / 2))" ] && echo right || echo left)" right
ui pref language '""'
exit $failed
