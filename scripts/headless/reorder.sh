# The Pages settings. A held row's handle: the row keeps its size, the drop lands where the pointer is, the navigation
# follows, and Explore, left out of the list while no library offers it, keeps its place. Remove takes every entry
# but Home off the list, the last one stays. The three navigation style cards,
# the Bar position and Labels rows and the cover color picture change their setting by click and by arrow key, and
# Bar position waits for the Bar style. Each type under Buttons and menus opens its
# editor, which Back leaves. The style cards stay equally high at a wide and a narrow window. The settings search finds the settings by their earlier names. Shots go to out/.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
pref() { ask prefValue "$1" | tr -d '\n'; }
stored() { # EXPR: a Python expression on the stored layout, as d
    ask prefValue layout | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(eval(sys.argv[1]))' "$1"
}
stored_targets='" ".join(e["target"] for e in d["navigation"])'
S="Dux Music Settings"
sw='window="title:^(Dux Music Settings)$"'
size_settings() { # WIDTH HEIGHT
    hyprctl dispatch "hl.dsp.window.resize({x=$1, y=$2, $sw})" >/dev/null
    settle 1.5
}
settings_shot() {
    local x y
    read -r x y < <(winat "$S")
    grim -g "$x,$y ${2}x$3" "$W/out/$1.png"
}
# bring OBJECTNAME: turns the wheel over the page until that item is in view
bring() {
    local y h wh wx wy
    read -r wx wy < <(winat "$S")
    wh=$(hyprctl -j clients | python3 -I -c 'import json, sys
print(next(c["size"][1] for c in json.load(sys.stdin) if c["title"] == sys.argv[1]))' "$S")
    for _ in $(seq 1 25); do
        read -r _ y _ h _ < <(ask rect "$1")
        [ -n "$y" ] || { fail "no $1 in the settings window"; return 1; }
        [ "$y" -ge 110 ] && [ $((y + h)) -le $((wh - 24)) ] && return 0
        pointer m "$((wx + 600))" "$((wy + wh / 2))"
        [ "$y" -lt 110 ] && pointer w -2 || pointer w 2
        settle 0.6 120
    done
    fail "$1 doesn't come into view"
    return 1
}
clickset() { # OBJECTNAME: the middle of that item of the settings window, brought into view
    local x y w h
    bring "$1" || return
    read -r x y w h _ < <(ask rect "$1")
    wclick "$((x + w / 2))" "$((y + h / 2))" "$S"
}
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
settle 1
ui navPages "home favorites playlists collection"
ui settings pages
settle 2.5
# tall enough for the whole page
size_settings 960 1400
settings_shot pages 960 1400
read -r wx wy < <(winat "$S")

# without an online library Explore isn't a row, neither by name nor as a removed item
expect "no removed item in the list" "$(ask shown "Removed item" | tr -d '\n')" 0
expect "no Explore row" "$(ask rect entry-explore)" ""
expect "Search says when it shows" "$(ask shown "Shown without a header field" | tr -d '\n')" 1

# the first row's handle; the drop lands on Library's row
read -r rx ry _ rh _ < <(ask rect entry-home)
read -r _ ty _ _ _ < <(ask rect entry-collection)
x=$((wx + rx + 27))
y1=$((wy + ry + rh / 2))
strip="$((wx + rx - 4)),$((y1 - 27)) 600x180"
before=$(ask navEntries)
grim -g "$strip" "$W/out/reorder-rest.png"
pointer m "$((x - 3))" "$y1"
sleep 0.2
pointer m "$x" "$y1"
sleep 0.3
pointer d
sleep 0.2
for step in 1 2 3 4 5 6; do
    pointer m "$x" "$((y1 + (ty - ry + 2) * step / 6))"
    sleep 0.08
done
sleep 0.5
grim -g "$strip" "$W/out/reorder-held.png"
pointer u
settle 1
grim -g "$strip" "$W/out/reorder-dropped.png"
expect "the navigation before" "$before" "page:home page:favorites page:playlists page:collection"
expect "the drop lands below Library" "$(ask navEntries)" "page:favorites page:playlists page:collection page:home"
expect "the hidden pages keep their place" "$(stored "$stored_targets" | cut -d' ' -f1-6)" "favorites playlists collection home search tracks"

# the handle shows no tooltip while it is dragged
# the old tooltip was a light box at the left edge of this strip
bright=$(magick "$W/out/reorder-held.png" -crop 12x40+0+50 +repage -colorspace gray -format '%[fx:maxima]' info:)
[ "$(awk -v b="$bright" 'BEGIN { print (b < 0.5) }')" = 1 ] || fail "a tooltip shows while dragging (brightness $bright)"

# the style cards and the cover picture: a click picks, the arrows move and pick
clickset navStyle-bar
settle 0.5
expect "a click on a card picks the style" "$(pref navStyle)" '"bar"'
wtype -k Left
settle 0.5
expect "Left picks the card before" "$(pref navStyle)" '"rail"'
wtype -k Right
settle 0.5
wtype -k Right
settle 0.5
expect "Right goes on and round to the first" "$(pref navStyle)" '"auto"'
clickset pageCover-off
settle 0.5
expect "Off takes the cover color off the pages" "$(pref pageHeader)" '"plain"'
wtype -k Right
settle 0.5
expect "Right brings it back" "$(pref pageHeader)" '"tint"'

# Bar position follows the Bar style only; Labels is always there
point() { # LABEL: click that button of the Navigation card
    local px py
    read -r px py < <(ask settingsPoint "$1" 0)
    [ -n "$py" ] || { fail "no $1 button"; return; }
    wclick "$px" "$py" "$S"
    settle 0.5
}
expect "the cards are three of them" "$(ask props NavStyleCards columns)" "[3]"
for style in auto rail; do
    clickset navStyle-$style
    settle 0.5
    expect "Bar position says why it is off with $style" "$(ask shown "Only with the Bar style." | tr -d '\n')" 1
    point Top
    expect "a click on Top does nothing with $style" "$(pref navBarPosition)" '"bottom"'
done
clickset navStyle-bar
settle 0.5
expect "Bar position has no reason with Bar" "$(ask shown "Only with the Bar style." | tr -d '\n')" 0
point Top
expect "Top moves the bar up" "$(pref navBarPosition)" '"top"'
settings_shot nav-bar-top 960 700
wtype -k Right
settle 0.5
expect "Right picks Bottom" "$(pref navBarPosition)" '"bottom"'
point "Icons only"
expect "Icons only turns the labels off" "$(pref navLabelMode)" '"icons"'
wtype -k Left
settle 0.5
expect "Left brings the labels back" "$(pref navLabelMode)" '"labels"'
expect "Labels says what Automatic does" "$(ask shown "Automatic shows them on the rail only." | tr -d '\n')" 1
clickset navStyle-auto
settle 0.5

# every page but Home removed, one after the other: its row goes, Home has no Remove button
for page in favorites playlists collection; do
    read -r ex ey < <(ask settingsPoint Remove 0)
    wclick "$ex" "$ey" "$S"
    settle 0.6
    expect "$page has no row once removed" "$(ask rect entry-$page)" ""
done
expect "only Home is left" "$(ask navEntries)" "page:home"
expect "Home and Search have no Remove button" "$(ask shown Remove | tr -d '\n')" 0
settings_shot pages-last-entry 960 1400
# a pinned entry can be removed while another is shown
ui pinFirst view ""
settle 0.5
settings_shot pages-pinned 960 1400
read -r ex ey < <(ask settingsPoint Remove 0)
[ -n "$ey" ] && fact "ok   a pinned entry has a Remove button while another is shown" || fail "a pinned entry has no Remove button"
wclick "$ex" "$ey" "$S"
settle 0.6
expect "removing it leaves Home" "$(ask navEntries)" "page:home"
settings_shot pages-last-pinned 960 1400

# Buttons and menus: a type opens its editor, Back leaves it
bring itemType-queue
settings_shot pages-end 960 1400
clickset itemType-track
settle 1.5
expect "Tracks opens its editor" "$(ask settingsSub)" "Track buttons and menus"
expect "with a real track as the sample" "$(ask rect sampleRow | awk '{print ($4 > 0) ? "yes" : "no"}')" yes
settings_shot editor-track 960 1400

# The sample only looks like a list row: clicks on it, its artist, its heart and a hover button, Enter, and every entry
# of its menu leave the queue, favorites, layout, offline rules and main window as they were.
state() {
    rpc queue.list '{}' | python3 -I -c 'import json, sys
d = json.load(sys.stdin)["result"]
print([i.get("id") or i.get("track", {}).get("id") for i in d["items"]], d.get("index"))'
    rpc marks.favorites '{}'
    rpc cache.rules '{}'
    pref layout
    ask route
    ask mainShown Cancel
}
pointon() { # X Y: the pointer on that point of the settings window, as a hover
    pointer m "$((wx + $1 - 2))" "$((wy + $2))"
    sleep 0.1
    pointer m "$((wx + $1))" "$((wy + $2))"
    settle 0.6
}
inert() { # WHAT: the state is the one kept in $untouched
    local now
    now=$(state)
    if [ "$now" = "$untouched" ]; then fact "ok   $1 changes nothing"; else
        fail "$1 changed something: $(diff <(echo "$untouched") <(echo "$now") | cut -c1-200 | tr '\n' ' ')"
        untouched=$now
    fi
}
# the menu under the point opens with the entries of the picture below the row, and choosing one only closes it
menu_inert() { # NAME OPEN...
    local name=$1 ids labels label n=0
    shift
    "$@"
    wait_until "the sample's menu ($name)" 5 menu_open
    settle 0.5
    ids=$(ask menuEntries | python3 -I -c 'import json, sys; print("\n".join(e["id"] for e in json.load(sys.stdin)))')
    labels=$(ask menuEntries | python3 -I -c 'import json, sys; print("\n".join(e["text"] for e in json.load(sys.stdin)))')
    expect "the $name shows what the picture shows" "$ids" "$(pictured)"
    [ "$name" = "⋮ menu of track" ] && grim "$W/out/editor-menu.png"
    wtype -k Escape
    settle 0.5
    while read -r label; do
        "$@"
        wait_until "the sample's menu ($name)" 5 menu_open
        ask menuTrigger "$label" >/dev/null
        settle 0.6
        [ "$(ask menuEntries)" = "[]" ] || fail "$label leaves the menu open"
        n=$((n + 1))
        inert "$label in the $name"
        ui settings "pages/$type"
    done <<<"$labels"
    fact "$name: $n entries chosen"
}
menu_open() { [ "$(ask menuEntries)" != "[]" ]; }
pictured() { # the actions of the configured ⋮ menu, as drawn
    ask props MenuEntryPicture action | python3 -I -c 'import json, sys; print("\n".join(a for a in json.load(sys.stdin) if a != "divider"))'
}
right_click() { rclick "$((wx + sx + 150))" "$((wy + sy + sh / 2))"; }
more_click() { click "$((wx + sx + sw_ - 25))" "$((wy + sy + sh / 2))"; }
dp play "$W/music" >/dev/null 2>&1
wait_until "a queue" 10 bash -c '[ -n "$(dmusic-dev status 2>/dev/null)" ]'
dp pause >/dev/null 2>&1
settle 2
for type in track album artist; do
    ui settings "pages/$type"
    settle 1.5
    read -r wx wy < <(winat "$S")
    read -r sx sy sw_ sh _ < <(ask rect sampleRow)
    untouched=$(state)
    click "$((wx + sx + 300))" "$((wy + sy + sh / 2))"
    settle 1
    inert "a click on the $type"
    click "$((wx + sx + 85))" "$((wy + sy + sh / 2 + 10))"
    settle 1
    inert "a click on the line under the $type's name"
    wtype -k Return
    settle 1
    inert "Enter on the $type"
    if [ "$type" = track ]; then
        pointon "$((sx + 300))" "$((sy + sh / 2))"
        for label in "Play next" "Add to queue" "Add to favorites"; do
            read -r hx hy < <(ask settingsPoint "$label" 0)
            [ "$hy" -lt $((sy + sh)) ] || fail "no $label button on the hovered row"
            click "$((wx + hx))" "$((wy + hy))"
            settle 1
            inert "the $label button"
        done
        menu_inert "right-click menu of $type" right_click
    fi
    menu_inert "⋮ menu of $type" more_click
done
ui settings pages/track
settle 1
ui settings pages
settle 1
clickset itemType-track
settle 1.5
wtype -M alt -k Left -m alt
settle 1
expect "Back returns to the page" "$(ask settingsSub)" ""

# the settings under their earlier names, each result opens on its row
for query in "page header|Cover color on pages" "rows and menus|Buttons and menus"; do
    ui settingsFocusSearch
    settle 0.5
    wtype -M ctrl -k a -m ctrl
    wtype "${query%%|*}"
    settle 2.5
    results=$(ask settingsResults)
    grep -qxF "pages ${query##*|}" <<<"$results" && fact "ok   '${query%%|*}' finds ${query##*|}" || fail "'${query%%|*}' doesn't find ${query##*|}: $(tr '\n' ',' <<<"$results")"
done
wtype -k Escape
settle 0.5

# a setting of the sub-pages: its result opens one with the row pointed out
ui settingsFocusSearch
settle 0.5
wtype -M ctrl -k a -m ctrl
wtype "right-click shows"
settle 2.5
read -r wx wy < <(winat "$S")
read -r hx hy < <(ask settingsPoint "Right-click shows the ⋮ menu" 0)
click "$((wx + ${hx:-0}))" "$((wy + ${hy:-0}))"
settle 2
expect "the result opens a type's editor" "$(ask settingsSub)" "Track buttons and menus"
expect "with its row pointed out" "$(ask settingsHighlight)" "Right-click shows the ⋮ menu"
settings_shot search-subpage 960 1400
ui settingsFocusSearch
wtype -k Escape
settle 0.5

# the Bottom bar's zone editor: Cover's handle dropped between Title and Artists
ui settings nowplaying/bar
settle 3
size_settings 960 760
read -r wx wy < <(winat "$S")
zone() { ask zoneOrder bar left; }
zbefore=$(zone)
zx=$((wx + 312))
zy=$((wy + 410))
grim -g "$((wx + 280)),$((wy + 384)) 600x200" "$W/out/zone-rest.png"
pointer m "$((zx - 3))" "$zy"
sleep 0.2
pointer m "$zx" "$zy"
sleep 0.3
pointer d
sleep 0.2
for dy in 10 25 45 70 80; do
    pointer m "$zx" "$((zy + dy))"
    sleep 0.08
done
sleep 0.5
grim -g "$((wx + 280)),$((wy + 384)) 600x200" "$W/out/zone-held.png"
pointer u
settle 1
grim -g "$((wx + 280)),$((wy + 384)) 600x200" "$W/out/zone-dropped.png"
fact "zone before: $zbefore"
fact "zone after:  $(zone)"
[ "$(zone)" = "$(echo "$zbefore" | python3 -I -c 'import sys; a = sys.stdin.read().split(); a.insert(1, a.pop(0)); print(" ".join(a))')" ] || fail "zone drop landed wrong: $(zone)"

# --- the navigation style cards: as high as the tallest one, wide and narrow, with a focus ring from the keyboard
ui closeSettings
settle 1
ui pref navStyle '"auto"'
shot_screen() { grim "$W/out/cards-$1.png"; }
height_of() { local x y w h; read -r x y w h _ < <(ask rect "$1"); echo "${h:-0}"; }
# all three cards are equally high, and at least $2 px; sets height (no subshell, so a failure counts)
same_height() {
    local a r b
    a=$(height_of navStyle-auto) r=$(height_of navStyle-rail) b=$(height_of navStyle-bar)
    fact "$1: auto $a rail $r bar $b"
    if [ "$a" -lt "$2" ] || [ "$a" != "$r" ] || [ "$a" != "$b" ]; then fail "$1: cards differ in height"; fi
    height=$a
}
ui settings pages
settle 2.5
size_settings 960 900
same_height wide 40
wide=$height
shot_screen wide
size_settings 520 900
same_height narrow 40
narrow=$height
shot_screen narrow
size_settings 960 900
same_height wide-again 40
again=$height
[ "$again" = "$wide" ] || fail "back to wide: height $again, wanted $wide"
size_settings 520 900
same_height narrow-again 40
again=$height
[ "$again" = "$narrow" ] || fail "back to narrow: height $again, wanted $narrow"
read -r x y w h _ < <(ask rect navStyle-auto)
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
settle 0.8
wtype -k Right
settle 0.8
fact "Right: navStyle=$(ask prefValue navStyle | tr -d '\n')"
wtype -k Left
settle 0.8
fact "Left: navStyle=$(ask prefValue navStyle | tr -d '\n')"
# the arrows and the click focus the card without a ring; Tab in from outside shows it
wtype -M shift -k Tab -m shift
settle 0.6
wtype -k Tab
settle 1
fact "Tab: focused=$(ask settingsFocus)"
shot_screen focus

[ "$failed" = 0 ]
