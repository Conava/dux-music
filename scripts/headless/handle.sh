# With title bars on, the full view keeps the window's top bar and has no handle; a drag on the bar moves the window.
# With title bars off the header is gone everywhere: the handle sits above every page and the full view, and Search and
# Settings are navigation entries (a rail shows Search among its destinations and Settings at its bottom). Shots of
# every state go to out/; fails when a drag sends no move request, the handle shows with title bars on or an entry is
# missing.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
origin() {
    hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "'"${WT:-Dux Player}"'")
print(c["at"][0], c["at"][1], c["size"][0])'
}

L="$XDG_STATE_HOME/dplayer/ui.log"
# The protocol log shows the move request and the hand cursors (set_shape 16 grab, 17 grabbing); the nested
# compositor may not act on the request from a virtual pointer, so the window's own position isn't evidence.
dp quit >/dev/null 2>&1
sleep 2
WAYLAND_DEBUG=client dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
SHOW=$!
sleep 1
wait_for_daemon
sleep 5
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1
dp play "$W/music" >/dev/null
sleep 2
for style in bento m3e; do
    look dark "$style"
    expand true
    shot "topbar-$style"
done

# drag FROM_Y NAME [DX]: press at the window's top centre, DX px aside (the header's search field fills the centre),
# move down-right in steps, release; prints nothing, sets x1 y1
drag() {
    read -r x0 y0 w0 <<<"$(origin)"
    cx=$((x0 + w0 / 2 + ${3:-0}))
    pointer m "$((cx - 2))" "$((y0 + $1))"
    sleep 0.3
    pointer m "$cx" "$((y0 + $1))"
    sleep 0.3
    from=$(logmark "$L")
    pointer d
    sleep 0.2
    for i in 1 2 3 4 5 6 7 8; do
        pointer m "$((cx + i * 20))" "$((y0 + $1 + i * 10))"
        sleep 0.1
    done
    shot "$2"
    pointer u
    settle 0.5 150
    read -r x1 y1 _ <<<"$(origin)"
    logsince "$L" "$from" >"$W/out/$2.wl"
}
# seen LOG PATTERN WHAT
seen() {
    if grep -qE "$2" "$W/out/$1.wl"; then fact "ok   $3"; else fail "$3: no $2 in $1.wl"; fi
}
expect() {
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
expect "title bars on: the full view has no handle" "$(ask rect windowHandle)" ""
if [ -n "$(ask rect headerSearchField)" ]; then fact "ok   title bars on: the full view keeps the top bar"; else fail "title bars on: no top bar in the full view"; fi
drag 22 header-dragging -400
seen header-dragging 'xdg_toplevel[@#][0-9]+\.move\(' "title bars on: a drag on the top bar moves the window"
fact "window position $x0 $y0 -> $x1 $y1"

# title bars off: no header, the handle on every page, Search and Settings in the navigation
nav() { ask navEntries | tr -d '\n'; }
expect "title bars on: the stored navigation" "$(nav | grep -c 'search\|settings')" 0
ui titleBars false
settle 1
expect "title bars off: Search and Settings close the navigation" "$(nav | tr ' ' '\n' | grep -c '^page:search$\|^settings:$')" 2
expect "title bars off: Settings is last" "$(nav | tr ' ' '\n' | tail -1)" "settings:"
expand false
go home
shot titlebars-home

# a rail shows Search among its destinations and Settings at its bottom, below them
read -r wx wy _ <<<"$(origin)"
read -r ex ey _ <<<"$(ask namedUnder railDestinations Search)"
if [ -n "$ex" ]; then
    click $((wx + ex)) $((wy + ey))
    settle 1.5
    expect "title bars off: the rail's Search entry opens Search" "$(ask route | tr -d '\n')" "search/"
    expect "title bars off: the rail's Search entry is selected" "$(ask navLit | tr -d '\n')" "page:search"
    shot titlebars-rail-search
else
    fail "title bars off: no Search entry in the rail"
fi
read -r _ dy _ dh _ <<<"$(ask rect railDestinations)"
read -r sx sy _ sh _ <<<"$(ask rect railSettings)"
if [ -n "$sx" ] && [ -n "$dy" ] && [ "$sy" -ge $((dy + dh)) ] && [ $((sy + sh)) -gt 600 ]; then
    fact "ok   title bars off: Settings is at the rail's bottom ($sy, destinations end at $((dy + dh)))"
else
    fail "title bars off: Settings not at the rail's bottom: '$sy $sh' after destinations '$dy $dh'"
fi
go home
go albums
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
settle 1.5
shot titlebars-album
drag 10 titlebars-dragging
seen titlebars-dragging 'xdg_toplevel[@#][0-9]+\.move\(' "the handle moves the window above a page"
expand true
shot titlebars-full
drag 10 titlebars-full-dragging
seen titlebars-full-dragging 'xdg_toplevel[@#][0-9]+\.move\(' "the handle moves the window in the full view"
seen titlebars-full-dragging 'set_shape\([0-9]+, 17\)' "the handle shows the closed hand while dragging"
expand false
ui settings pages
settle 2
hyprctl dispatch 'hl.dsp.window.fullscreen({mode="maximized"})' >/dev/null
settle 2
pointer w 15
settle 1.5
shot titlebars-settings-navigation
ui settings general
settle 2
shot titlebars-settings-general
# the settings window has the same handle, and a close button in its sidebar instead of the header
WT="Dux Player Settings"
read -r cx cy cw ch _ <<<"$(ask rect settingsClose)"
if [ -n "$cx" ]; then
    read -r wx wy _ <<<"$(origin)"
    fact "close button at $cx $cy $cw $ch, window at $wx $wy"
    click $((wx + cx + cw / 2)) $((wy + cy + ch / 2))
    settle 1
    expect "title bars off: the close button closes the settings window" "$(hyprctl -j clients | grep -c '"title": "Dux Player Settings"')" 0
else
    fail "title bars off: no close button in the settings sidebar"
fi
ui settings general
settle 2
read -r hx hy hw hh _ <<<"$(ask rect settingsHandle)"
if [ -n "$hx" ] && [ "$hy" -lt 40 ]; then
    fact "ok   title bars off: the settings window has its handle ($hx $hy $hw $hh)"
else
    fail "title bars off: no handle at the top of the settings window: '$hx $hy'"
fi
drag 10 titlebars-settings-dragging
seen titlebars-settings-dragging 'xdg_toplevel[@#][0-9]+\.move\(' "the handle moves the settings window"
WT=
ui titleBars true
settle 1
expect "title bars on again: the stored navigation is as it was" "$(nav | grep -c 'search\|settings')" 0
shot titlebars-settings-general-on
[ "$failed" = 0 ]
