# The floating player (⋮ menu, volume, header panel toggle, a click opens the full view without seeking), seeking by
# click and drag in the docked bar and the full view, and the queue's Clear with Undo.
failed=0
SETTLE=0.8
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
holds() { # NAME CONDITION-RESULT(1|0) DETAIL
    if [ "$2" = 1 ]; then fact "ok   $1 ($3)"; else fail "$1 ($3)"; fi
}
# status FIELD: a field of the daemon's player status
status() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"][sys.argv[1]])' "$1"; }
# rectw NAME: "X Y W H" of an item, "" when none shows
rectw() { ask rect "$1" | cut -d' ' -f1-4; }

# a track long enough to seek in
dir="$W/music/Lyric Test/Fixture"
mkdir -p "$dir"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="Long Track" \
    -metadata artist="Lyric Test" -metadata album="Fixture" "$dir/1.flac"
rpc libraries.scan "{\"library\":\"$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')\"}" >/dev/null
known() { [ -n "$(ask albumId Fixture | tr -d '\n')" ]; }
wait_until "the long track" 20 known

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=900})' >/dev/null
settle
ui look dark
go home
dp play "$dir" >/dev/null
dp pause >/dev/null

# 1. Floating
ui playerLook floating
settle
shot floating
on_pill() { ask namedUnder floatingPlayer "$1"; }
open_menu() {
    local x y
    read -r x y < <(on_pill More)
    wclick "$x" "$y"
    wait_until "the pill's menu" 5 menu_open
}
menu_open() { [ "$(ask menuEntries)" != "[]" ]; }
open_menu
expect "floating: the ⋮ menu is the fixed list" "$(ask menuEntries | python3 -I -c 'import json, sys; print(" ".join(e["id"] for e in json.load(sys.stdin)))')" \
    "repeat volume goToArtist goToAlbum addToPlaylist sleep speed device details"
shot floating-menu
# Volume in the ⋮, all by keyboard
level() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(round(json.load(sys.stdin)["result"]["volume"]))'; }
loud=$(level)
wtype -k Down
wtype -k Down
wtype -k Return
panel_shown() { [ -n "$(ask rect volumePanel)" ]; }
wait_until "the volume panel" 5 panel_shown
settle
wtype -k Left
quieter() { [ "$(level)" -lt "$loud" ]; }
wait_until "the arrow to turn it down" 5 quieter
wtype -k Escape
panel_gone() { ! panel_shown; }
wait_until "Escape to close the panel" 5 panel_gone
clickrect headerPanel
wait_until "the header toggle to open the queue" 10 ask_is queue panel
shot header-panel-open
clickrect headerPanel
wait_until "a second click to close it" 10 ask_is "" panel
settle
# a click on the pill's free area opens the full view and seeks nowhere
rpc player.seek '{"position":20}' >/dev/null
settle
before=$(status position)
read -r rx ry rw rh _ < <(ask rect floatingOpen)
read -r wx wy < <(winat)
click "$((wx + rx + 150))" "$((wy + ry + rh / 2))"
wait_until "a click on the pill to open the full view" 5 ask_is true viewOpen
expect "floating: the click leaves the position alone" "$(status position)" "$before"
ui expand false
settle

# 2. Seeking by click and drag
seekdrag() { # FROM TO: a drag along the seekbar, in percent of its width
    local wx wy x y w h i
    read -r wx wy < <(winat)
    read -r x y w h < <(rectw mediaSeekbar)
    pointer m "$((wx + x + w * $1 / 100))" "$((wy + y + h / 2))"
    sleep 0.1
    pointer d
    for i in $(seq 1 8); do
        pointer m "$((wx + x + w * ($1 * (8 - i) + $2 * i) / 800))" "$((wy + y + h / 2))"
        sleep 0.03
    done
    pointer u
    settle 1
}
seekat() { # PERCENT: 1 when the position is there, within 2 percent of the track
    python3 -I -c 'import sys; at, of, want = map(float, sys.argv[1:]); print(1 if abs(at / of * 100 - want) <= 2 else 0)' "$(status position)" "$(status duration)" "$1"
}
ui playerLook card
settle
go tracks
for place in docked full; do
    [ "$place" = full ] && ui expand true && settle
    read -r x y w h < <(rectw mediaSeekbar)
    wclick "$((x + w / 4))" "$((y + h / 2))"
    settle 1
    holds "seekbar $place: a click at 25% seeks" "$(seekat 25)" "position $(status position)"
    seekdrag 25 60
    holds "seekbar $place: a drag to 60% seeks" "$(seekat 60)" "position $(status position)"
    shot "seek-$place"
done
ui expand false
settle

# 3. Queue: Clear keeps the playing entry and offers Undo
dp play "$W/music" >/dev/null
rpc queue.jump '{"index":2}' >/dev/null
dp pause >/dev/null
ui act pane queue
settle
order() { rpc queue.list '{}' | python3 -I -c 'import json, sys; r = json.load(sys.stdin)["result"]; print(r["index"], [i["track"]["id"] for i in r["items"]])'; }
whole=$(order)
count=$(status length)
holds "queue: several entries to clear" "$([ "$count" -gt 3 ] && echo 1)" "$count entries"
clickrect queueMore
wait_until "the queue's menu" 5 menu_open
shot queue-menu
ask menuTrigger "Clear queue" >/dev/null
settle 1
expect "queue: Clear keeps only the current track" "$(status length)" 1
shot queue-cleared
clicknamed Undo
queue_is() { [ "$(status length)" = "$1" ]; }
wait_until "Undo to bring the entries back" 5 queue_is "$count"
expect "queue: Undo restores the order and the current track" "$(order)" "$whole"

[ "$failed" = 0 ]
