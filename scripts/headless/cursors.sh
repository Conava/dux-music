# Hovers a text field, a column gap and a button, and fails when the window doesn't ask the compositor for their
# cursors. Screenshots don't show the pointer, so this reads the Wayland requests: set_shape with 1 default, 4 pointer,
# 9 text, 30 col_resize. Then the corner and centre of the floating player's open area: the hand only inside.
failed=0
L="$XDG_STATE_HOME/dmusic/ui.log"
expect() {
    if logsince "$L" "$2" | grep -qE "set_shape\([0-9]+, $3\)"; then
        echo "ok   $1: set_shape $3" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: no set_shape $3" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
blank() {
    pointer m 1400 1000
    sleep 0.5
    from=$(logmark "$L")
}
hover() {
    pointer m "$(($1 - 2))" "$2"
    sleep 0.2
    pointer m "$1" "$2"
    sleep 0.5
}
# Where the gap is depends on the column widths, so cross the whole stretch it can be in
cross_gap() {
    for x in $(seq 900 4 1200); do
        pointer m "$x" 232
        sleep 0.05
    done
    sleep 0.3
}
check_all() {
    blank
    hover "$fieldx" "$fieldy"
    expect "$1 text field" "$from" 9
    blank
    cross_gap
    expect "$1 column gap" "$from" 30
    blank
    hover 200 185
    expect "$1 button" "$from" 4
}

# The daemon passes its environment on to the window, and only this run needs the protocol log
dp quit >/dev/null 2>&1
sleep 2
WAYLAND_DEBUG=client dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
SHOW=$!
sleep 1
wait_for_daemon
sleep 5

go tracks
settle 2
read -r wx wy < <(winat)
read -r sx sy sw sh _ < <(ask rect scopedSearch)
# the middle is over the text; the strip with the icon keeps the arrow
fieldx=$((wx + sx + sw / 2))
fieldy=$((wy + sy + sh / 2))
check_all "unfocused"

# A focused search field puts a press catcher over the whole window, which must leave the cursors alone
click "$fieldx" "$fieldy"
settle 1
check_all "focused"

nohand() { # NAME FROM
    if logsince "$L" "$2" | grep -qE "set_shape\([0-9]+, 4\)"; then
        echo "FAIL $1: set_shape 4" | tee -a "$W/out/facts.txt"
        failed=1
    else
        echo "ok   $1: no set_shape 4" >>"$W/out/facts.txt"
    fi
}
round() { # NAME X Y W H [left], the item's box in window coordinates; left tries its left corner instead of its right
    if [ -z "$5" ]; then
        echo "FAIL $1: not shown" | tee -a "$W/out/facts.txt"
        failed=1
        return
    fi
    local wx wy
    read -r wx wy < <(winat)
    blank
    local cornerx=$(($2 + $4 - 3))
    [ "$6" = left ] && cornerx=$(($2 + 3))
    hover "$((wx + cornerx))" "$((wy + $3 + 3))"
    nohand "$1 corner" "$from"
    blank
    hover "$((wx + $2 + $4 / 2))" "$((wy + $3 + $5 / 2))"
    expect "$1 centre" "$from" 4
}
karaoke_ready() { [ "$(ask rect viewKaraoke | cut -d' ' -f5)" = true ]; }
wtype -k Escape
dp play "$W/music" >/dev/null
ui playerLook floating
settle 2
read -r rx ry rw rh _ < <(ask rect floatingOpen)
round "floating player" "$rx" "$ry" "$rw" "$rh" left

# inline settings: the search field and back button each get their own cursor
ui pref settingsWindow '"inline"'
ui settings general
settle 1.5
read -r wx wy < <(winat)
read -r sx sy sw sh _ < <(ask rect settingsSearch)
blank
hover "$((wx + sx + sw / 2))" "$((wy + sy + sh / 2))"
expect "inline settings text field" "$from" 9
read -r bx by bw bh _ < <(ask rect settingsBack)
blank
hover "$((wx + bx + bw / 2))" "$((wy + by + bh / 2))"
expect "inline settings back button" "$from" 4
ui closeSettings
ui pref settingsWindow '"window"'

# the karaoke view covers the full view: its button has the hand, and a button of the full view under it no longer does
printf '[00:01.00]One\n[00:20.00]Two\n' >"$W/lines.lrc"
song=$(find "$W/music" -name '*.flac' | sort | head -1)
cp "$W/lines.lrc" "${song%.*}.lrc"
dp play "$song" >/dev/null
expand true
wait_until "the karaoke button" 15 karaoke_ready
read -r wx wy < <(winat)
read -r px py pw ph _ < <(ask rect viewMore)
blank
hover "$((wx + px + pw / 2))" "$((wy + py + ph / 2))"
expect "the full view's more button" "$from" 4
# the karaoke close button takes the more button's corner, so the karaoke button's place is the one left bare
read -r px py pw ph _ < <(ask rect viewKaraoke)
ui karaoke true
settle 1.5
blank
hover "$((wx + px + pw / 2))" "$((wy + py + ph / 2))"
nohand "the karaoke button's place under karaoke" "$from"
read -r bx by bw bh _ < <(ask rect karaokeClose)
blank
hover "$((wx + bx + bw / 2))" "$((wy + by + bh / 2))"
expect "karaoke close button" "$from" 4
ui karaoke false
expand false

cp "$L" "$W/out/wl.log"
[ "$failed" = 0 ]
