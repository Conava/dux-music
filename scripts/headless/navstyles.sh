# headless-timeout: 590
# The navigation styles Automatic, Rail and Bar, the bar at the top and the bottom, with labels and with icons only, on
# a wide and a narrow window: where the entries and Settings stand, that Search is either the header's field or an
# entry, the player above the bottom bar, icons that stay put while the rail expands, the rail that opens over a narrow
# window's page (a pick, Escape, a click beside it, Settings and a wider window close it, and it is never remembered),
# the expanded rail after a restart, title bars forced on by the top bar, the keyboard in the bars, entries that fold
# into Library when the width of a bar or the height of the rail has no room for them, many pinned entries, a window
# 480 px wide and right-to-left. The floating, card and attached player over the bottom bar, at 1180 and 640 px:
# inside the window, above the bar, the last row of a long list above the player, the page fade above the bar.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() {
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
check() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
shows() { [ -n "$(ask rect "$1")" ] && echo yes || echo no; }
pref() { ask prefValue "$1" | tr -d '\n'; }
key() { wtype "$@"; settle 0.8 150; }
settings_open() { [ -n "$(ask settingsPage | tr -d '\n')" ]; }
main='window="title:^(Dux Music)$"'
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1, y=$2, $main})" >/dev/null
    width=$1 height=$2
    settle 2
}
# the window tiled at this width; 42 px are the gaps and borders around it
tiled() {
    read -r mw mh < <(hyprctl monitors -j | python3 -I -c 'import json, sys; m = json.load(sys.stdin)[0]; print(m["width"], m["height"])')
    hyprctl eval "hl.monitor({ output = \"WAYLAND-1\", mode = \"${mw}x${mh}@60\", position = \"0x0\", scale = 1, reserved_area = { top = 0, right = $((mw - $1 - 42)), bottom = $((mh - 900)), left = 0 } })" >/dev/null
    hyprctl dispatch "hl.dsp.window.float({action=\"unset\", $main})" >/dev/null
    settle 2
    read -r width height < <(hyprctl clients -j | python3 -I -c 'import json, sys; print(*[c for c in json.load(sys.stdin) if c["title"] == "Dux Music"][0]["size"])')
    fact "tiled at $width x $height"
}
untiled() {
    hyprctl eval "hl.monitor({ output = \"WAYLAND-1\", mode = \"${mw}x${mh}@60\", position = \"0x0\", scale = 1, reserved_area = 0 })" >/dev/null
    float
}
float() { hyprctl dispatch "hl.dsp.window.float({action=\"set\", $main})" >/dev/null; }
# style auto|rail|railLabels|top|bottom, the last two a bar at that place
style() {
    case $1 in
    top | bottom)
        ui pref navBarPosition "\"$1\""
        ui navStyle bar
        ;;
    *) ui navStyle "$1" ;;
    esac
}
# labels true|false: Labels or Icons only for every bar and the rail; the default Automatic is checked on its own
labels() { ui pref navLabelMode "$([ "$1" = true ] && echo '"labels"' || echo '"icons"')"; }
# near A B [SLACK]
near() { [ $(($1 - $2)) -le "${3:-2}" ] && [ $(($2 - $1)) -le "${3:-2}" ]; }
# entry NAME LABEL: "X Y", the middle of an entry of the bar or rail with that objectName
entry() { ask namedUnder "$1" "$2"; }
player_look=floating
# places LABEL: what holds in every state; reads the rects of the header, the navigation, the page and the player
places() {
    local edge cy field search settings=0 nx ny nw nh px py pw ph bx by bw bh hx hy hw hh sx sy
    field=$(shows headerSearchField)
    search=$(ask navEntries | tr ' ' '\n' | grep -c '^page:search$')
    expect "$1: Search is the header's field or an entry" "$field $search" "$([ "$field" = yes ] && echo "yes 0" || echo "no 1")"
    for s in railSettings railSettingsEntry headerSettings; do [ -n "$(ask rect $s)" ] && settings=$((settings + 1)); done
    ask navEntries | grep -q settings: && [ "$(shows bottomNavigation)" = yes ] && settings=$((settings + 1))
    expect "$1: Settings shows once" "$settings" 1
    read -r px py pw ph _ <<<"$(ask rect pagePane)"
    read -r bx by bw bh <<<"$(ask barRect)"
    read -r nx ny nw nh _ <<<"$(ask rect bottomNavigation)"
    if [ -n "$nx" ]; then
        check "$1: the bar ends the window, a half inset above it at most ($((ny + nh)))" near $((ny + nh)) "$height" 7
        check "$1: the player stands above the bar ($((by + bh)), $ny)" [ $((by + bh)) -le "$ny" ]
        # the entries stand in the middle of the room between what is above them (the page, or a card player) and the window's end
        edge=$([ "$player_look" = floating ] && echo $((py + ph)) || echo $((by + bh)))
        cy=$(ask navSpots | head -1 | cut -d' ' -f2)
        fact "room around the bottom entries, $1: ${nw}x${nh} bar, $((cy - edge)) above the centre, $((height - cy)) below it"
        check "$1: the bottom entries are centered in their room ($((cy - edge)) above, $((height - cy)) below)" near $((cy - edge)) $((height - cy)) 2
    else
        check "$1: the player ends the window ($((by + bh)))" [ $((by + bh)) -le "$height" ]
    fi
    if [ "$player_look" = floating ]; then
        # the floating player stands over the page's end; the list's own end inset keeps its rows clear of it
        check "$1: the player stands over the page's end ($((by + bh)), $((py + ph)))" [ $((by + bh)) -le $((py + ph)) ]
        check "$1: the page ends above the bar or at the window's end ($((py + ph)))" [ $((py + ph)) -le "${ny:-$height}" ]
    else
        check "$1: the page ends above the player ($((py + ph)), $by)" [ $((py + ph)) -le "$by" ]
    fi
    read -r nx ny nw nh _ <<<"$(ask rect topNavigation)"
    if [ -n "$nx" ]; then
        read -r hx hy hw hh _ <<<"$(ask rect windowHeader)"
        expect "$1: the header is 56 high" "$hh" 56
        read -r sx sy _ <<<"$(ask rect headerSettings)"
        check "$1: Settings comes after the entries ($((nx + nw)), $sx)" [ $((nx + nw)) -le "${sx:-0}" ]
        # without the room for the middle they end before the window's buttons
        near $((nx * 2 + nw)) "$width" 4 || check "$1: the entries are centered or as close to it as they can ($nx $nw, $sx)" near $((nx + nw)) "${sx:-0}" 8
    fi
}

dp play "$W/music" >/dev/null
wait_until "a track" 10 ask barRect
dp pause >/dev/null
float
# Automatic: the rail has its labels, the bars icons only
expect "labels start as Automatic" "$(pref navLabelMode)" '"auto"'
resize 700 820
for nav in bottom top; do
    style "$nav"
    settle 1
    expect "Automatic: the $nav bar has icons only" "$(ask nav)" "$nav $([ "$nav" = top ] && echo inlineIcons || echo stackedIcons) -"
done
style bottom
settle 1
shot auto-bottom-700
resize 1180 820
style rail
settle 1
read -r x y <<<"$(entry railDestinations Favorites)"
read -r wx wy < <(winat)
pointer m $((wx + x - 2)) $((wy + y))
sleep 0.1
pointer m $((wx + x)) $((wy + y))
sleep 1.5
expect "Automatic: the narrow rail has labels, so no tooltip" "$(ask tooltipShown Favorites)" 0
shot auto-rail-1180
pointer m $((wx + 600)) $((wy + 400))
for shown in false true; do
    labels $shown
    for size in 1180 700; do
        resize "$size" 820
        for nav in auto rail top bottom; do
            style "$nav"
            settle 1
            case "$nav-$size-$shown" in
            auto-1180-* | rail-*) want="rail - narrow" ;;
            top-*-true) want="top inline -" ;;
            top-*) want="top inlineIcons -" ;;
            bottom-1180-true) want="bottom inline -" ;;
            *-true) want="bottom stacked -" ;;
            *) want="bottom stackedIcons -" ;;
            esac
            at="$nav at $size, labels $shown"
            expect "$at" "$(ask nav)" "$want"
            places "$at"
            shot "$nav-$size-labels-$shown"
        done
    done
    # the icons keep their places while the rail expands
    resize 1180 820
    style rail
    settle 1
    spots=$(ask navSpots | cut -d' ' -f2 | tr '\n' ' ')
    icon=$(ask rect railDestinationsIcon)
    style railLabels
    settle 1.5
    expect "labels $shown: the expanded rail" "$(ask nav)" "rail - wide"
    expect "labels $shown: its entries stay at their height" "$(ask navSpots | cut -d' ' -f2 | tr '\n' ' ')" "$spots"
    expect "labels $shown: its icons stay" "$(ask rect railDestinationsIcon)" "$icon"
    shot "rail-expanded-labels-$shown"
    style rail
    settle 1
    read -r x y <<<"$(entry railDestinations Favorites)"
    read -r wx wy < <(winat)
    pointer m $((wx + x - 2)) $((wy + y))
    sleep 0.1
    pointer m $((wx + x)) $((wy + y))
    sleep 1.5
    expect "labels $shown: the narrow rail's tooltip" "$(ask tooltipShown Favorites)" "$([ $shown = true ] && echo 0 || echo 1)"
    pointer m $((wx + 600)) $((wy + 400))
done
resize 640 820
style top
settle 1
check "the top bar's entries fit at 640" [ "$(ask rect topNavigation | cut -d' ' -f3)" -le 640 ]
shot top-640
labels false

# ---- the rail over the page
resize 700 820
style rail
settle 1
go favorites
pane=$(ask rect pagePane)
open_rail() {
    clickrect railMenu
    wait_until "the rail over the page" 5 ask_is "rail - over" nav
    settle 0.6 150
}
closed() {
    wait_until "$1: the rail closed" 5 ask_is "rail - narrow" nav
    fact "ok   $1: the rail is closed"
    expect "$1: not remembered" "$(pref railExpanded)" false
}
open_rail
expect "the page keeps its place under the open rail" "$(ask rect pagePane)" "$pane"
shot rail-over
key -M alt -k Left -m alt
expect "Back does nothing under the open rail" "$(ask route) $(ask nav)" "favorites/ rail - over"
key -k Escape
closed Escape
open_rail
read -r px py pw ph _ <<<"$pane"
wclick $((px + pw - 60)) $((py + ph / 2))
closed "a click beside it"
expect "the click beside it stays off the page" "$(ask route)" favorites/
open_rail
read -r x y <<<"$(entry railDestinations Home)"
wclick "$x" "$y"
closed "a pick"
expect "the pick opened its page" "$(ask route)" home/
open_rail
read -r x y <<<"$(entry railDestinations Home)"
wclick "$x" "$y"
closed "a pick of the shown page"
open_rail
clickrect railSettingsEntry
closed Settings
wait_until "the Settings window" 10 settings_open
ui closeSettings
settle 1
open_rail
resize 1180 820
expect "a wider window closes it" "$(ask nav) $(pref railExpanded)" "rail - narrow false"
# with the keyboard: the rail opens, Tab goes through it, and on into the page it closes
resize 700 820
ui focusTab railMenu
key -k Return
wait_until "the rail opened with Enter" 5 ask_is "rail - over" nav
for _ in 1 2 3 4; do
    [ "$(ask nav)" = "rail - narrow" ] && break
    key -k Tab
    fact "focus $(ask focused)"
done
closed "Tab into the page"
# with Reduce motion it lands at once
ui reduceMotion true
ui act railLabels ''
expect "reduce motion: open at once" "$(ask nav)" "rail - over"
ui act railLabels ''
expect "reduce motion: closed at once" "$(ask nav)" "rail - narrow"
ui reduceMotion false

# ---- the labels beside the page are remembered, also across narrow widths and a restart
resize 1180 820
clickrect railMenu
wait_until "the wide rail" 5 ask_is "rail - wide" nav
shot rail-wide
resize 700 820
expect "a narrow window has the narrow rail" "$(ask nav)" "rail - narrow"
resize 1180 820
expect "and the labels back when it widens" "$(ask nav)" "rail - wide"
restart() {
    wait_until "the window's catalog to load" 30 ask_is true catalogLoaded
    settle 2 300
    ui flushSettings
    qs kill -p "$W/tree" >/dev/null
    wait_until "the window to close" 20 window_gone
    dp show -c "$W/tree" >/dev/null 2>&1
    wait_until "the window" 30 ask route
    wait_until "the window's catalog to load" 30 ask_is true catalogLoaded
    float
    resize 1180 820
}
window_gone() { ! ask route; }
restart
expect "the labels after a restart" "$(ask nav)" "rail - wide"
ui act railLabels ''
settle 1

# ---- the top bar needs title bars
ui titleBars false
settle 1
expect "a rail without title bars" "$(shows windowHeader) $(shows windowHandle)" "no yes"
places "a rail without title bars"
style top
settle 1
expect "the top bar brings them back" "$(shows windowHeader) $(shows windowHandle) $(pref windowTitleBars)" "yes no false"
places "the top bar with title bars set off"
style bottom
settle 1
expect "another style goes by the setting again" "$(shows windowHeader) $(shows windowHandle)" "no yes"
places "the bottom bar without title bars"
shot bottom-no-title-bars
# one Tab stop; the arrows select, skip Settings and go around; End reaches it and Enter opens it
go home
ui focusTab bottomNavigation
key -k End
expect "End on the bar leaves the page" "$(ask route)" home/
shot bottom-settings-focused
key -k Return
wait_until "Settings from the bar's keyboard" 10 settings_open
ui closeSettings
settle 1
ui focusTab bottomNavigation
key -k Right
expect "Right selects the next entry" "$(ask navLit) $(ask route)" "page:favorites favorites/"
key -k Left
key -k Left
expect "Left goes around past Settings" "$(ask navLit)" page:search
resize 700 820
places "the bottom bar without title bars, narrow"
shot bottom-no-title-bars-700

# Search stored first still stands last in the bar, and the window opens on a page
style top
ui pinFirst page search
restart
expect "Search stored first: the bar has it last and the window opens on the first page" "$(ask navEntries | awk '{print $NF}') $(ask route)" "page:search home/"
ui unpinStoredFirst
ui titleBars true

# ---- a full view keeps the header, and an entry closes it
style top
settle 1
expand true
shot top-full
read -r x y <<<"$(entry topNavigation Favorites)"
wclick "$x" "$y"
wait_until "the entry to close the full view" 5 ask_is false nowPlaying
settle 1
expect "and open its page" "$(ask route)" favorites/

# ---- a playlist opened from Library keeps Library selected
playlist=$(rpc localPlaylists.create '{"name":"A playlist with quite a long name"}' | python3 -I -c 'import json, sys; print(":" + json.load(sys.stdin)["result"]["id"])')
go collection
ui open playlist "$playlist"
settle 1
expect "a playlist from Library" "$(ask navLit)" page:collection

# ---- no room: the tabs of Library fold into it, before any label goes
pin_list() {
    id=$(rpc localPlaylists.create "{\"name\":\"Pinned list $1\"}" | python3 -I -c 'import json, sys; print(":" + json.load(sys.stdin)["result"]["id"])')
    ui togglePin "$id"
}
labels true
style bottom
for page in tracks albums artists playlists mostPlayed; do ui pinPage "$page"; done
ui togglePin "$playlist"
pin_list 1
resize 700 820
all=$(ask navEntries)
folded() { ask navEntries | tr ' ' '\n' | grep -c '^page:\(tracks\|albums\|artists\|playlists\)$' | sed 's/^0$/folded/;s/^4$/all/'; }
expect "eleven entries fit 700 px" "$(ask nav) $(folded)" "bottom stacked - all"
resize 640 820
expect "they fold at 640 px and keep their labels" "$(ask nav) $(folded)" "bottom stacked - folded"
expect "Library shows once" "$(ask navEntries | tr ' ' '\n' | grep -c '^page:collection$')" 1
places "folded"
shot folded-bottom-640
go albums
expect "a folded page marks Library" "$(ask route) $(ask navLit)" "albums/ page:collection"
ui open album "$(ask albumId "Test Album")"
settle 1
expect "an album opened from it marks Library" "$(ask navLit)" page:collection
resize 700 820
expect "the entries are back when it widens" "$(ask navEntries)" "$all"
expect "and the album's entry is marked" "$(ask navLit)" page:albums
resize 640 820
read -r x y <<<"$(entry bottomNavigation Library)"
wclick "$x" "$y"
settle 1
expect "a click on Library opens it" "$(ask route) $(ask navLit)" "collection/ page:collection"
read -r x y <<<"$(entry bottomNavigation "Pinned list 1")"
wclick "$x" "$y"
settle 1
expect "a click behind it opens its own entry" "$(ask navLit)" "playlist:$id"
# icons only need less room
labels false
settle 1
expect "icons only: all fit 640 px" "$(ask nav) $(folded)" "bottom stackedIcons - all"
# a Library that was renamed and hidden comes back under its name
labels true
pin_list 2
ui navPatch collection '{"hidden":true,"label":"My music"}'
settle 1
expect "a hidden Library comes back under its name" "$(folded) $([ -n "$(entry bottomNavigation "My music")" ] && echo named)" "folded named"
resize 700 820
expect "and is hidden with room for all" "$(folded) $(ask navEntries | grep -c page:collection)" "all 0"
ui navPatch collection '{"hidden":false,"label":""}'
# the rail, by its height
style rail
for shown in true false; do
    labels $shown
    resize 1180 1150
    expect "the rail, labels $shown, 1150 high" "$(folded)" all
    resize 1180 820
    expect "the rail, labels $shown, 820 high" "$(folded)" folded
    shot "folded-rail-labels-$shown"
done
# Search stands apart below the pages and above Settings, and stays in view when the window gets short
resize 700 520
for shown in true false; do
    labels $shown
    settle 1
    read -r _ ay _ ah _ <<<"$(ask rect railDestinations)"
    read -r _ sy _ sh _ <<<"$(ask rect railSearchEntry)"
    read -r _ gy _ gh _ <<<"$(ask rect railSettings)"
    expect "the rail, labels $shown, 520 high: pages, Search, Settings from the top" "$([ -n "$sy" ] && [ $((ay + ah)) -le "$sy" ] && [ $((sy + sh)) -le "$gy" ] && [ $((gy + gh)) -le 520 ] && echo ordered)" ordered
    shot "short-rail-labels-$shown"
done
resize 1180 820
go tracks
expect "the rail marks Library for a folded page" "$(ask navLit)" page:collection
key -M alt -k Left -m alt

# ---- many pinned entries
for n in 3 4; do pin_list "$n"; done
style top
settle 1
expect "many icons: the top bar" "$(ask nav) $(folded)" "top inlineIcons - all"
places "many entries, the top bar"
shot many-top-1180
read -r x y <<<"$(entry topNavigation Tracks)"
read -r wx wy < <(winat)
pointer m $((wx + x - 2)) $((wy + y))
sleep 0.1
pointer m $((wx + x)) $((wy + y))
wait_until "the tooltip of an entry without its label" 5 ask_is 1 tooltipShown Tracks
shot many-top-tooltip
labels true
settle 1
expect "many labels: the top bar folds, then drops them" "$(ask nav) $(folded)" "top inlineIcons - folded"
style bottom
settle 1
expect "many labels: the bottom bar" "$(ask nav) $(folded)" "bottom stacked - all"
places "many entries, the bottom bar"
shot many-bottom-1180
resize 640 820
expect "many labels: the narrow bottom bar" "$(ask nav) $(folded)" "bottom stacked - folded"
places "many entries, the narrow bottom bar"
shot many-bottom-640
style top
settle 1
shot many-top-640
# the selected entry is scrolled into view
ui openLast
settle 1
read -r nx _ nw _ _ <<<"$(ask rect topNavigation)"
read -r x _ <<<"$(entry topNavigation "Pinned list 4")"
check "the selected entry is in view ($x in $nx $nw)" [ "${x:-0}" -gt "$nx" -a "${x:-9999}" -lt $((nx + nw)) ]
shot many-top-640-last
style rail
settle 1
shot many-rail-640

# ---- the player over the bottom bar: floating, card and attached, with a list long enough to scroll
long_album="$W/music/Long Artist/Long Album"
mkdir -p "$long_album"
for i in $(seq 1 40); do
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + 10 * i)):duration=1" \
        -metadata title="Long $i" -metadata artist="Long Artist" -metadata album="Long Album" -metadata track="$i" "$long_album/$i.flac" || fail "no tone $i"
done
rpc libraries.scan "{\"library\":\"$test_library\"}" >/dev/null
long_scanned() { [ -n "$(ask albumId "Long Album" | tr -d '\n')" ]; }
wait_until "the long album's scan" 30 long_scanned
[ "$(ask dockState | cut -d' ' -f1)" = bar ] || ui element dock bar
labels false
for look in floating card attached; do
    player_look=$look
    ui nowPlayingPatch "{\"playerLook\":\"$look\"}"
    for size in 1180 640; do
        resize "$size" 820
        style bottom
        go tracks
        settle 1.5
        at="the $look player over the bottom bar at $size"
        places "$at"
        read -r bx by bw bh <<<"$(ask barRect)"
        read -r nx ny nw nh _ <<<"$(ask rect bottomNavigation)"
        check "$at: it starts inside the window ($bx)" [ "$bx" -ge 0 ]
        check "$at: it ends inside the window ($((bx + bw)))" [ $((bx + bw)) -le "$size" ]
        ui scrollToEnd
        settle 1
        ui scrollToEnd
        settle 1
        read -r last atend <<<"$(ask listEnd)"
        expect "$at: the list rests at its end" "$atend" 1
        check "$at: the last row ends above the player ($last, $by)" [ "${last:-9999}" -le "$by" ]
        fade=$(ask fadeRect)
        if [ "$look" = floating ]; then
            read -r fx fy fw fh <<<"$fade"
            check "$at: the page fade shows" [ -n "$fade" ]
            check "$at: the page fade ends above the bar ($((fy + fh)), $ny)" [ $((fy + fh)) -le "$ny" ]
        else
            expect "$at: no page fade" "$fade" ""
        fi
        shot "player-$look-$size"
    done
done
player_look=floating
ui nowPlayingPatch '{"playerLook":"floating"}'
resize 640 820
style rail
settle 1

# ---- 480 px, less than the window asks for, which only a tiling compositor gives it
go home
for _ in 1 2 3 4 5; do ui unpinLast; done
for page in tracks albums artists; do ui navPatch "$page" '{"hidden":true}'; done
tiled 480
for shown in false true; do
    labels $shown
    for at in bottom top; do
        style "$at"
        settle 1
        shot "480-$at-labels-$shown"
        [ "$at" = bottom ] || continue
        expect "six entries at 480 px, labels $shown" "$(ask nav) $(ask navEntries | wc -w)" "bottom $([ $shown = true ] && echo stacked || echo stackedIcons) - 6"
        places "480 px, labels $shown"
    done
done
untiled
resize 640 820
style rail
settle 1

# ---- right to left
ui pref language '"ar"'
settle 2
ui act railLabels ''
wait_until "rtl: the rail over the page" 5 ask_is "rail - over" nav
settle 0.6 150
read -r sx _ sw _ _ <<<"$(ask rect railSurface)"
expect "rtl: the rail opens from the right" "$((sx + sw))" 640
shot rtl-rail-over
key -k Escape
resize 1180 820
for _ in 1 2; do ui unpinLast; done
style top
settle 1
expect "rtl: the top bar" "$(ask nav)" "top inline -"
read -r hx _ hw _ _ <<<"$(ask rect headerSettings)"
read -r nx _ nw _ _ <<<"$(ask rect topNavigation)"
check "rtl: Settings stands left of the entries" [ $((hx + hw)) -le "$nx" ]
check "rtl: the entries are centered" near $((nx * 2 + nw)) 1180 4
check "rtl: the first entry is the rightmost" [ "$(ask navSpots | sed -n '1s/ .*//p')" -gt "$(ask navSpots | sed -n '2s/ .*//p')" ]
go home
ui focusTab topNavigation
key -k Left
expect "rtl: Left selects the next entry" "$(ask navLit)" page:favorites
shot rtl-top
style bottom
resize 700 820
check "rtl: the first entry of the bottom bar is the rightmost" [ "$(ask navSpots | sed -n '1s/ .*//p')" -gt "$(ask navSpots | sed -n '2s/ .*//p')" ]
shot rtl-bottom-700
ui pref language '""'
[ "$failed" = 0 ]
