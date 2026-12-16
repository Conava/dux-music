# headless-timeout: 420
# Cover and tracks in Edit page: side by side set for all albums shows while editing, holds for another album, not for
# one stacked on its own and not for playlists, which are set apart. Below the width it needs the page stacks and the
# row says why; Cancel brings the earlier layout back. Beside the cover a playlist still filters, sorts, selects,
# keeps its offset over Back and reorders at its full width, and the layout is mirrored in Arabic. While editing the
# page top stays, also on an artist's page, and the wheel over the cover or the edit block scrolls the page, which
# starts at its top however far the tracks were scrolled.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
check() { # NAME CMD...
    local name=$1
    shift
    if "$@"; then fact "ok   $name"; else fail "$name"; fi
}
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}
track() { # track TITLE ALBUM NUMBER COLOR FILE
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -f lavfi -i "color=c=$4:s=200x200:d=1" -map 0 -map 1 -frames:v 1 -c:v png \
        -disposition:v attached_pic -t 1 -metadata title="$1" -metadata artist="Cover Artist" -metadata album="$2" -metadata track="$3" "$5" </dev/null
}
# layout: "beside" when the cover is drawn at the start side of the first row, "right" at its right, "stacked" above it
# and "none" when it isn't drawn: read from the cover's own colour in a screenshot
layout() {
    local wx wy x y w h rx rgb
    read -r wx wy < <(winat)
    read -r x y w h < <(ask heroRect)
    [ -n "$x" ] || { echo none; return; }
    # a card has its cover centred, the stacked hero at its start
    grim -g "$((wx + x + (w > 600 ? 60 : w / 2))),$((wy + y + 60)) 1x1" "$W/out/pixel.png"
    rgb=$(magick "$W/out/pixel.png" -format '%[fx:int(255*p{0,0}.r)] %[fx:int(255*p{0,0}.g)] %[fx:int(255*p{0,0}.b)]' info:)
    awk -v c="$rgb" 'BEGIN { split(c, p, " "); exit !(p[3] > 100 && (p[1] < 30) != (p[2] < 30)) }' || { echo "none ($rgb)"; return; }
    if [ "$(ask props DetailHero card)" != "[true]" ]; then echo stacked; return; fi
    rx=$(row_x)
    if [ "$rx" -gt $((x + w)) ]; then echo beside; elif [ "$rx" -lt "$x" ]; then echo right; else echo overlap; fi
}
# at X Y: the pointer at a point of the main window
at() {
    local wx wy
    read -r wx wy < <(winat)
    pointer m "$((wx + $1 - 2))" "$((wy + $2))"
    sleep 0.1
    pointer m "$((wx + $1))" "$((wy + $2))"
    sleep 0.3
}
hero_at() { ask heroRect | cut -d' ' -f1,2; }
row_x() { ask rowPoint "$first" 0 | cut -d' ' -f1; }
row_y() { ask rowPoint "$first" 0 | cut -d' ' -f2; }
spot() { ask namedAll "$1" | head -1; } # "X Y W H" of the item with that name
offset() { ask offset | tr -d '\n'; }
open_page() { # open_page KIND ID FIRST_TITLE
    first=$3
    ui go history
    ui open "$1" "$2"
    settle 2
}
edit() { clicknamed "Edit page"; settle; }
done_editing() { clicknamed "Done"; settle; }

mkdir -p "$W/music/Cover/Long" "$W/music/Cover/Short"
for n in $(seq -w 1 24); do track "Long $n" "Long Album" "$n" teal "$W/music/Cover/Long/$n.flac"; done
for n in 1 2 3; do track "Short $n" "Short Album" "$n" purple "$W/music/Cover/Short/$n.flac"; done
jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin)["result"]; print(eval(sys.argv[1]))' "$1"; }
library=$(rpc libraries.list '{}' | jsonq 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
known() { [ -n "$(ask albumId "$1" | tr -d '\n')" ]; }
wait_until "the long album" 60 known "Long Album"
wait_until "the short album" 60 known "Short Album"
long=$(ask albumId "Long Album" | tr -d '\n')
short=$(ask albumId "Short Album" | tr -d '\n')
tracks=$(rpc browse.tracks "{\"library\":\"$library\"}" | jsonq 'json.dumps([{"library": t["library"], "id": t["id"]} for t in sorted(d.get("tracks", d) if isinstance(d, dict) else d, key=lambda t: t["title"]) if t["title"].startswith("Long")])')
list=:$(rpc localPlaylists.create "{\"name\":\"Evening drive\",\"tracks\":$tracks}" | jsonq 'd["id"]')
known_list() { [ -n "$(ask playlistId "Evening drive" | tr -d '\n')" ]; }
wait_until "the playlist" 20 known_list
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1400 900

# ---- all albums, one album, playlists
open_page album "$long" "Long 01"
expect "an album starts stacked" "$(layout)" stacked
shot editpage-album-stacked
at 700 500
pointer w 6
settle 1
check "the page top leaves with the page ($(spot More | cut -d' ' -f2))" test "$(spot More | cut -d' ' -f2)" -lt 0
pointer w -30
settle 1
edit
expect "Edit page keeps the cover" "$(layout)" stacked
shot editpage-album-stacked-editing
cancel=$(spot Cancel)
# tall enough for the whole edit block, so the wheel over it scrolls the page
resize 1400 1200
at 700 300
pointer w 6
settle 1
check "a stacked page scrolls while editing ($(offset))" awk "BEGIN { exit !($(offset) > 50) }"
expect "under its page top" "$(spot Cancel)" "$cancel"
pointer w -30
settle 1
resize 1400 900
clicknamed "Side by side"
settle
expect "the choice shows while editing" "$(layout)" beside
shot editpage-album-editing
expect "the page top keeps its place" "$(spot Cancel)" "$cancel"
y0=$(row_y)
read -r hx hy _ <<<"$(ask heroRect)"
at $((hx + 60)) $((hy + 60))
pointer w 1
settle
check "the wheel over the cover scrolls the rows ($y0, then $(row_y))" test "$(row_y)" -lt $((y0 - 20))
read -r _ hy2 _ <<<"$(ask heroRect)"
expect "the cover moves with the rows" "$((hy - hy2))" "$((y0 - $(row_y)))"
expect "the page top stays while the page scrolls" "$(spot Cancel)" "$cancel"
done_editing
expect "side by side after Done" "$(layout)" beside

open_page album "$short" "Short 1"
expect "another album follows" "$(layout)" beside
edit
read -r hx hy _ <<<"$(ask heroRect)"
at $((hx + 60)) $((hy + 60))
pointer w 30
settle
read -r _ py _ ph _ <<<"$(ask rect pagePane)"
read -r _ hy _ hh <<<"$(ask heroRect)"
check "a short album scrolls to the end of its cover ($((hy + hh)) of $((py + ph)))" test $((hy + hh)) -le $((py + ph))
pointer w -30
settle
clicknamed "This album"
settle 1
clicknamed "Stacked"
settle
expect "this album stacked" "$(layout)" stacked
done_editing
open_page album "$long" "Long 01"
expect "the other albums keep side by side" "$(layout)" beside
at 900 400
pointer w 8
settle 1
check "the tracks are scrolled ($(offset))" awk "BEGIN { exit !($(offset) > 100) }"
edit
expect "Edit page shows its block from the top" "$(offset)" 0
check "with the choice in view ($(spot "Side by side"))" test "$(spot "Side by side" | cut -d' ' -f2)" -gt 120
done_editing
open_page playlist "$list" "Long 01"
expect "playlists stay stacked" "$(layout)" stacked
shot editpage-playlist-stacked
wclick $(ask pagePoint More)
settle 1
ask menuTrigger "Reorder tracks" >/dev/null
settle
clicknamed "Done"
settle
expect "a stacked playlist keeps its cover after reordering" "$(layout)" stacked
edit
expect "also while editing" "$(layout)" stacked
shot editpage-playlist-stacked-editing
done_editing

# ---- narrow, and Cancel
open_page album "$long" "Long 01"
resize 900 900
expect "a narrow page stacks" "$(layout)" stacked
edit
expect "and says why" "$(ask mainShown "Side by side needs a wider window.")" 1
shot editpage-album-narrow
resize 1400 900
expect "a wide one gives no reason" "$(ask mainShown "Side by side needs a wider window.")" 0
expect "side by side again" "$(layout)" beside
clicknamed "Stacked"
settle
expect "stacked while editing" "$(layout)" stacked
clicknamed "Cancel"
settle
expect "Cancel brings side by side back" "$(layout)" beside
shot editpage-album

# ---- a playlist beside its cover
open_page playlist "$list" "Long 01"
edit
clicknamed "Side by side"
settle
expect "a playlist shows the choice while editing" "$(layout)" beside
shot editpage-playlist-editing
done_editing
expect "a playlist side by side" "$(layout)" beside
shot editpage-playlist
cover=$(hero_at)
at "$(row_x)" "$(row_y)"
pointer w 4
settle 1 200
s=$(offset)
check "the tracks scroll ($s)" awk "BEGIN { exit !($s > 50) }"
expect "the cover stays" "$(hero_at)" "$cover"
ui go history
settle
wtype -M alt -k Left -m alt
settle
expect "Back restores the offset" "$(offset)" "$s"

open_page playlist "$list" "Long 01"
ui focusSearch
settle 1
wtype "Long 07"
settle
expect "the search filters" "$(ask props TrackRow track | python3 -I -c 'import json, sys; print([t["title"] for t in json.load(sys.stdin)])')" "['Long 07']"
wtype -k Escape
settle 1
wtype -k Escape
settle 1
titles() { ask props TrackRow track | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[0]["title"])'; }
clicknamed "#"
settle
expect "the # column flips the order" "$(titles)" "Long 24"
clicknamed "#"
settle
resize 1180 900
expect "narrow tracks get the sort button" "$(ask props TrackSortButton visible)" "[true]"
clicknamed "Sort by: Playlist order"
settle
expect "which flips the order" "$(titles)" "Long 24"
clicknamed "Sort by: Playlist order"
settle
resize 1400 900

# ---- reordering takes the full width, then side by side returns
before=$(ask playlistOrder "$list")
wclick $(ask pagePoint More)
settle 1
ask menuTrigger "Reorder tracks" >/dev/null
settle
expect "reordering stacks" "$(ask props DetailHero card)" "[false]"
shot editpage-reorder
read -r hx hy _ < <(spot "Long 01")
at $((hx + 20)) $((hy + 22))
pointer d
for dy in 10 30 60 90; do
    at $((hx + 20)) $((hy + 22 + dy))
done
pointer u
settle
after=$(ask playlistOrder "$list")
shot editpage-reordered
check "a drag reorders the playlist" test "$before" != "$after"
clicknamed "Done"
settle
expect "side by side after reordering" "$(layout)" beside

# ---- nothing to list
first="Add tracks from the track menu or drag them here."
empty=:$(rpc localPlaylists.create '{"name":"Nothing yet","tracks":[]}' | jsonq 'd["id"]')
known_empty() { [ -n "$(ask playlistId "Nothing yet" | tr -d '\n')" ]; }
wait_until "the empty playlist" 20 known_empty
ui go history
ui open playlist "$empty"
settle 2
expect "an empty playlist stands beside its cover" "$(ask props DetailHero card)" "[true]"
expect "and keeps its hint" "$(ask mainShown "$first")" 1
shot editpage-empty
open_page playlist "$list" "Long 01"

# ---- mirrored
ui pref language '"ar"'
settle 2
expect "Arabic puts the cover on the right" "$(layout)" right
shot editpage-rtl
ui pref language '""'
settle 2

# ---- an artist's page top stays while editing
ui go albums
settle
ui open artist "$(rpc browse.artists "{\"library\":\"$library\"}" | jsonq '[a["id"] for a in (d.get("artists", d) if isinstance(d, dict) else d) if a["name"] == "Cover Artist"][0]' | sed "s/^/$library:/")"
settle 2
shot editpage-artist
edit
shot editpage-artist-editing
cancel=$(spot Cancel)
read -r px py pw ph _ <<<"$(ask rect pagePane)"
at $((px + pw / 2)) $((py + ph - 30))
pointer w 2
settle
expect "an artist's page top stays" "$(spot Cancel)" "$cancel"
clicknamed "Cancel"
settle
[ "$failed" = 0 ]
