# The navigation styles rail, top bar and bottom bar: each shows with the player inside the window, the rail opens over a
# narrow window and Escape and a pick close it, and entries fold into Library when the bottom bar has no room.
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
key() { wtype "$@"; settle 0.8 150; }
main='window="title:^(Dux Music)$"'
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1, y=$2, $main})" >/dev/null
    width=$1 height=$2
    settle 2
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
# labels true|false: Labels or Icons only for every bar and the rail; the default Automatic is checked on its own
labels() { ui pref navLabelMode "$([ "$1" = true ] && echo '"labels"' || echo '"icons"')"; }
# entry NAME LABEL: "X Y", the middle of an entry of the bar or rail with that objectName
entry() { ask namedUnder "$1" "$2"; }
dp play "$W/music" >/dev/null
wait_until "a track" 10 ask barRect
dp pause >/dev/null
float

for at in "rail 1180 rail - narrow" "top 1180 top inlineIcons -" "bottom 700 bottom stackedIcons -"; do
    read -r nav size want <<<"$at"
    resize "$size" 820
    style "$nav"
    settle 1
    expect "$nav at $size" "$(ask nav)" "$want"
    read -r _ by _ bh <<<"$(ask barRect)"
    read -r _ ny _ <<<"$(ask rect bottomNavigation)"
    check "$nav: the player ends above the bar or the window's end ($((by + bh)))" [ $((by + bh)) -le "${ny:-$height}" ]
    shot "$nav-$size"
done

# ---- the rail over the page
resize 700 820
style rail
settle 1
go favorites
open_rail() {
    clickrect railMenu
    wait_until "the rail over the page" 5 ask_is "rail - over" nav
    settle 0.6 150
}
closed() {
    wait_until "$1: the rail closed" 5 ask_is "rail - narrow" nav
    fact "ok   $1: the rail is closed"
}
open_rail
shot rail-over
key -k Escape
closed Escape
open_rail
read -r x y <<<"$(entry railDestinations Home)"
wclick "$x" "$y"
closed "a pick"
expect "the pick opened its page" "$(ask route)" home/

# ---- no room: the tabs of Library fold into it
labels true
style bottom
for page in tracks albums artists playlists mostPlayed; do ui pinPage "$page"; done
for n in 1 2; do
    ui togglePin "$(rpc localPlaylists.create "{\"name\":\"Pinned list $n\"}" | python3 -I -c 'import json, sys; print(":" + json.load(sys.stdin)["result"]["id"])')"
done
folded() { ask navEntries | tr ' ' '\n' | grep -c '^page:\(tracks\|albums\|artists\|playlists\)$' | sed 's/^0$/folded/;s/^4$/all/'; }
resize 640 820
expect "they fold at 640 px and keep their labels" "$(ask nav) $(folded)" "bottom stacked - folded"
shot folded-bottom-640
go albums
expect "a folded page marks Library" "$(ask route) $(ask navLit)" "albums/ page:collection"
read -r x y <<<"$(entry bottomNavigation Library)"
wclick "$x" "$y"
settle 1
expect "a click on Library opens it" "$(ask route)" collection/
[ "$failed" = 0 ]
