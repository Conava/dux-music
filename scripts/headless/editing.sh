# Editing a page in place. Home's edit mode: every shelf stands in a frame, Hide dims a shelf and Show brings it back, a
# drag makes the others give way as it goes and stops at the first and last place, and Done leaves the frames. A list page's options sheet: its column
# toggles keep the catalogue's order and land in this page's own options only, and Escape closes it.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
titles() { ask props ShelfEditFrame title; }
hiddens() { ask props ShelfEditFrame hidden; }

go home
settle 2
clicknamed "Page options"
settle 2
shot homeedit
first=$(titles)
fact "frames: $first"
[ "$first" != "[]" ] || fail "no frames in edit mode"

clicknamed "Hide"
settle 1.5
shot homeedit-hidden
case "$(hiddens)" in *true*) fact "ok   Hide marks a shelf hidden" ;; *) fail "Hide marks a shelf hidden" ;; esac
clicknamed "Show"
settle 1.5
case "$(hiddens)" in *true*) fail "Show brings it back" ;; *) fact "ok   Show brings it back" ;; esac

# drag the first shelf's handle well below the second one
read -r x y w h < <(ask namedAll "Move $(echo "$first" | python3 -c 'import json,sys; print(json.load(sys.stdin)[0])')" | head -1)
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
sleep 0.3
pointer d
sleep 0.2
for step in 1 2 3 4 5 6; do
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2 + step * 120))"
    sleep 0.1
done
pointer u
settle 1.5
shot homeedit-dragged
if [ "$(titles)" != "$first" ]; then fact "ok   a drag reorders: $(titles)"; else fail "a drag reorders"; fi

# a tall shelf dragged up just past a small bar: it lands above the bar and below the search field, and the bar makes room
# before the release
stored() { ask homeLooks | tr -d '\n'; }
nth() { titles | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[int(sys.argv[1])])' "$1"; }
handle_y() { ask namedAll "Move $1" | head -1 | awk '{ print $2 }'; }
grab() { # TITLE: press its handle
    local x y w h
    read -r x y w h < <(ask namedAll "Move $1" | head -1)
    read -r wx wy < <(winat)
    gx=$((wx + x + w / 2))
    gy=$((wy + y + h / 2))
    pointer m "$gx" "$gy"
    sleep 0.3
    pointer d
    sleep 0.2
}
pull() { # DY: move the held pointer there in steps
    local step
    for step in 1 2 3 4 5 6; do
        pointer m "$gx" "$((gy + $1 * step / 6))"
        sleep 0.05
    done
    settle 1.5
}
ui surface home '{"zones":{"shelves":[{"id":"search","type":"search","options":{},"hidden":false},{"id":"small","type":"favoriteTracks","options":{"layout":"list","size":"m"},"hidden":true},{"id":"tall","type":"recentlyAdded","options":{"layout":"carousel","size":"m"},"hidden":false}]}}'
clicknamed "Page options"
settle 2
search=$(nth 0) small=$(nth 1) tall=$(nth 2)
search_y=$(handle_y "$search") small_y=$(handle_y "$small") tall_y=$(handle_y "$tall")
before=$(stored)
grab "$tall"
pull "$((small_y + 12 - tall_y))"
shot homeedit-live
moved_y=$(handle_y "$small")
[ "$moved_y" -gt "$((small_y + 100))" ] && fact "ok   the bar moves out of the way while dragging: $small_y -> $moved_y" || fail "the bar moves out of the way while dragging: $small_y -> $moved_y"
expect "nothing is written before the release" "$(stored)" "$before"
pointer u
settle 1.5
shot homeedit-dropped
expect "the tall shelf lands between the search field and the bar" "$(titles)" "[\"$search\",\"$tall\",\"$small\"]"
expect "the bar stays where it moved to" "$(handle_y "$small")" "$moved_y"
expect "the released shelf takes the bar's place" "$(handle_y "$tall")" "$small_y"

grab "$tall"
pull "-$gy"
shot homeedit-top
expect "a drag stops at the first shelf's place" "$(handle_y "$tall")" "$search_y"
pointer u
settle 1.5
expect "and lands first" "$(titles)" "[\"$tall\",\"$search\",\"$small\"]"

# leaving edit mode mid-drag changes nothing
before=$(stored)
grab "$tall"
pull 500
wtype -k Escape
settle 1.5
pointer u
settle 1.5
expect "a cancelled drag writes nothing" "$(stored)" "$before"
expect "Escape leaves edit mode" "$(ask props ShelfEditFrame editing | grep -c true)" 0
clicknamed "Page options"
settle 2
shot homeedit-cancelled
expect "and no shelf stays out of place" "$(titles) $(handle_y "$tall")" "[\"$tall\",\"$search\",\"$small\"] $search_y"

# a drag ends without writing when the layout changes under it
offsets() { ask props ShelfEditFrame offset; }
displaced() {
    [ "$(offsets)" != "[0,0,0]" ] && fact "ok   $1: $(offsets)" || fail "$1: $(offsets)"
}
grab "$tall"
pull 500
displaced "the drag is on before the layout changes"
# the dragged shelf is hidden from outside
ui surface home '{"zones":{"shelves":[{"id":"tall","type":"recentlyAdded","options":{"layout":"carousel","size":"m"},"hidden":true},{"id":"search","type":"search","options":{},"hidden":false},{"id":"small","type":"favoriteTracks","options":{"layout":"list","size":"m"},"hidden":true}]}}'
settle 1.5
shot homeedit-changed
expect "an outside change mid-drag leaves no shelf displaced" "$(offsets)" "[0,0,0]"
before=$(stored)
pointer u
settle 1.5
expect "and the release writes nothing" "$(stored)" "$before"

# the shelf picker (a shelf's Type button): rounded scrim corners, short of the header, no per-genre or random entries
clicknamed Type
settle 1.5
shot homeedit-add
offered=$(ask namedAll "Random albums"; ask namedAll "Recently played albums"; ask namedAll Genres | sed -n 2p)
[ -z "$offered" ] && fact "ok   no Random albums, Recently played albums or per-genre shelves to add" || fail "removed shelves still offered"
wclick 300 700
settle 1.5
clicknamed Done
settle 1.5
expect "Done leaves the frames" "$(ask props ShelfEditFrame editing | tr -d '[]' | tr ',' '\n' | grep -c true)" 0

# entering and leaving edit mode keeps the shelves, and a handle that had the focus doesn't answer afterwards
ui surface home '{"zones":{"shelves":[{"id":"search","type":"search","options":{},"hidden":false},{"id":"tall","type":"recentlyAdded","options":{"layout":"carousel","size":"m"},"hidden":false}]}}'
settle 1.5
kept=$(ask props Shelf_ self)
[ "$kept" != "[]" ] || fail "no shelf on Home"
ui edit true
settle 1.5
grab "$tall"
pull 10
pointer u
settle 1
before=$(stored)
wtype -k Up
settle 1.5
[ "$(stored)" != "$before" ] && fact "ok   Up on the focused handle moves the shelf" || fail "Up on the focused handle moves the shelf"
before=$(stored)
ui edit false
settle 1.5
expect "the shelf is the same one after edit mode" "$(ask props Shelf_ self)" "$kept"
wtype -k Down
settle 1.5
expect "the left handle no longer moves it" "$(stored)" "$before"

# --- the page options sheet
lines() { ask props PageEditor lines; }

go tracks
settle 1.5
expect "the pen is there" "$(ask namedAll 'Page options' | wc -l | tr -d ' ')" 1
clicknamed "Page options"
settle 1.5
shot options-tracks
expect "the sheet opens with the default columns" "$(lines)" '[["artist","album"]]'

clicknamed "Genre"
settle 1
clicknamed "Year"
settle 1
expect "columns stay in catalogue order" "$(lines)" '[["artist","album","year","genre"]]'
shot options-tracks-columns

clicknamed "Genre" 2
settle 1
expect "a column can be turned off" "$(lines)" '[["artist","album","year"]]'

wtype -k Escape
settle 1.5
expect "Escape closes the sheet" "$(ask props PageEditor shown)" '[false]'

go albums
settle 1.5
clicknamed "Page options"
settle 1.5
shot options-albums
wtype -k Escape
settle 1
go tracks
settle 1.5
clicknamed "Page options"
settle 1.5
expect "another page keeps its own columns" "$(lines)" '[["artist","album","year"]]'


[ "$failed" = 0 ]
