# headless-timeout: 600
# Covers show what an item is: two sheets behind an album or playlist, one behind a single, none behind a track. Builds
# albums with bright, dark, colored and missing covers and one-track albums, then checks the sheets on Home's shelves
# (three tile sizes, mixed kinds) and on album and playlist rows, that every cover of a shelf keeps one size whatever
# its kind, and the kind in the accessible name. Close-ups of each kind at each size, light and dark, go to
# out/cover-*.png. Then two track rows wait for a picture over an emptied one: they draw the placeholder. Last, an album
# whose files hold two different pictures shows each song's own in a list and in the player (out/own-covers-*.png).
failed=0
fact() {
    echo "$1" >>"$W/out/facts.txt"
}
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # expect NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin)
d = d.get("result", d) if isinstance(d, dict) else d
print(eval(sys.argv[1]))' "$1"; }
music=$W/music

# album ARTIST ALBUM COLOURS TRACKS: COLOURS "none" leaves the files without a cover
album() {
    local dir="$music/$1/$2" n
    mkdir -p "$dir"
    [ "$3" != none ] && magick -size 600x600 -seed "${#2}" "plasma:$3" -blur 0x20 "$dir/cover.png"
    for n in $(seq 1 "$4"); do
        if [ "$3" = none ]; then
            ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 3 -metadata title="$2 $n" -metadata artist="$1" \
                -metadata album="$2" -metadata track="$n" "$dir/$n.flac" </dev/null || exit 1
        else
            ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$dir/cover.png" -map 0 -map 1 -t 3 -c:v copy \
                -disposition:v attached_pic -metadata title="$2 $n" -metadata artist="$1" -metadata album="$2" \
                -metadata track="$n" "$dir/$n.flac" </dev/null || exit 1
        fi
    done
}
rm -rf "$music/Test Artist"
album "Ada Vale" "Bright Day" "#fde047-#fefce8" 4
album "Bo Reed" "Dark Matter" "#05050a-#1a1a2c" 4
album "Cy Lane" "Rose Garden" "#ec4899-#4c0519" 3
album "Di Moss" "No Cover" none 3
album "Ed Frost" "Lone Single" "#06b6d4-#083344" 1
album "Fay Hart" "Pale Single" "#fef9c3-#ffffff" 1
album "Gus Dune" "Black Single" "#000000-#14141c" 1
album "Hal Brook" "Bare Single" none 1

library=$(dp ipc libraries.list | jsonq 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
scanned() { [ -n "$(ask albumId "Bare Single" | tr -d '\n')" ]; }
wait_until "the scan" 60 scanned
sleep 2
tracks=$(dp ipc browse.tracks library="$library" | jsonq 'json.dumps([{"library": t["library"], "id": t["id"]} for t in (d["tracks"] if isinstance(d, dict) else d)])')
pick() { echo "$tracks" | jsonq "json.dumps(d[$1])"; }
pl_many=$(rpc localPlaylists.create "{\"name\":\"Mixed Bag\",\"tracks\":$(pick '0:12:3')}" | jsonq 'd["id"]')
rpc localPlaylists.create "{\"name\":\"One Song\",\"tracks\":$(pick '0:1')}" >/dev/null
pl_shape=$(rpc localPlaylists.create '{"name":"Green Heart"}' | jsonq 'd["id"]')
rpc localPlaylists.setCover "{\"id\":\"$pl_shape\",\"cover\":{\"type\":\"shape\",\"accent\":\"green\",\"shape\":\"heart\"}}" >/dev/null
for i in 0 4 8 12 13 14 15; do
    id=$(echo "$tracks" | jsonq "d[$i]['id']")
    rpc marks.setFavorite "{\"library\":\"$library\",\"kind\":\"track\",\"id\":\"$id\",\"favorite\":true}" >/dev/null
done

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2

scale=$(hyprctl -j monitors | jsonq 'd[0]["scale"]')
# crop NAME X Y W H: a close-up of a window rectangle, three times its size
crop() {
    local wx wy
    read -r wx wy < <(winat)
    python3 -I -c 'import sys
from PIL import Image
name, s = sys.argv[1], float(sys.argv[2])
x, y, w, h = (float(v) for v in sys.argv[3:7])
wx, wy = float(sys.argv[7]), float(sys.argv[8])
img = Image.open(sys.argv[9] + "/out/" + name + ".png")
m = 12
box = (int((wx + x - m) * s), int((wy + y - m) * s), int((wx + x + w + m) * s), int((wy + y + h + m) * s))
c = img.crop(box)
c.resize((c.width * 3, c.height * 3), Image.NEAREST).save(sys.argv[9] + "/out/" + sys.argv[10] + ".png")' "$1" "$scale" "$2" "$3" "$4" "$5" "$wx" "$wy" "$W" "$6"
}
# closeups PREFIX: one close-up of every kind in view, from the screenshot PREFIX
closeups() {
    local kind sheets stack x y w h title seen=" "
    while read -r kind sheets stack x y w h title; do
        case "$seen" in *" $kind "*) continue ;; esac
        seen="$seen$kind "
        crop "$1" "$x" "$y" "$w" "$h" "$1-$kind"
    done < <(ask covers)
}
# covers_ok NAME: sheets per kind, and one size for every cover of the same stack
covers_ok() {
    local lines
    lines=$(ask covers)
    echo "$lines" | python3 -I -c 'import sys
want = {"track": 0, "single": 1, "album": 2, "playlist": 2}
sizes = {}
bad = []
kinds = set()
for line in sys.stdin.read().splitlines():
    kind, sheets, stack, x, y, w, h, *_ = line.split(" ")
    kinds.add(kind)
    if kind in want and int(sheets) != want[kind] and stack != "none":
        bad.append(line)
    sizes.setdefault(stack, set()).add((w, h))
if bad:
    print("wrong sheets: " + "; ".join(bad))
    sys.exit(1)
many = [s for s, v in sizes.items() if len(v) > 1]
if many:
    print("covers of different sizes in one stack: " + str(sizes))
    sys.exit(1)
print(" ".join(sorted(kinds)))'
}
check_covers() { # check_covers NAME KINDS...
    local name=$1 out
    shift
    if out=$(covers_ok); then
        for k in "$@"; do case " $out " in *" $k "*) ;; *) fail "$name: no $k cover in view ($out)" ;; esac; done
        fact "ok   $name: $out"
    else
        fail "$name: $out"
    fi
}
# hover_check NAME: hovers one tile of every kind. The distance from the hover surface's top edge to what shows on top of
# the tile (its stack, or its cover) must equal the distance its cover keeps to the surface's sides, and no cover may
# move while hovered.
hover_check() {
    local name=$1 kind x y w h top inset title wx wy cx cy before after
    read -r wx wy < <(winat)
    for kind in track single album playlist; do
        read -r _ x y w h top inset title < <(ask tiles | awk -v k="$kind" '$1 == k && $3 > 150 && $3 + $5 / 2 < 980 { print; exit }')
        if [ -z "$x" ]; then
            # a shelf below the fold: wheel the page, then look again
            pointer m "$((wx + 800))" "$((wy + 500))"
            pointer w 6
            settle 1 200
            read -r _ x y w h top inset _ < <(ask tiles | awk -v k="$kind" '$1 == k && $3 > 150 && $3 + $5 / 2 < 980 { print; exit }')
        fi
        [ -n "$x" ] || { fail "$name: no $kind tile to hover"; continue; }
        title=$(ask tiles | awk -v k="$kind" '$1 == k && $3 > 150 && $3 + $5 / 2 < 980 { sub(/^([^ ]+ ){7}/, ""); print; exit }')
        before=$(ask covers)
        pointer m "$((wx + ${x%.*} + ${w%.*} / 2))" "$((wy + ${y%.*} + ${h%.*} / 4))"
        settle 1 200
        shot "$name-hover-$kind"
        after=$(ask covers)
        [ "$before" = "$after" ] && fact "ok   $name: $kind covers stay put on hover" || fail "$name: $kind covers moved on hover"
        got=$(python3 -I -c 'import sys
from PIL import Image
png, scale, wx, wy, x, y, w, top, inset = sys.argv[1], *map(float, sys.argv[2:])
img = Image.open(png).convert("RGB")
col = int((wx + x + w / 2) * scale)
def at(dy): return img.getpixel((col, int((wy + y + dy) * scale)))
def far(a, b): return max(abs(p - q) for p, q in zip(a, b))
bg = at(-4)
step = 1 / scale
dy = -3
while far(at(dy), bg) < 2 and dy < inset * 6 + 12:
    dy += step
edge = dy
surface = at(edge + step * 2)
while far(at(dy), surface) < 8 and dy < inset * 6 + 12:
    dy += step
print(round(dy - edge, 2), round(edge - top, 2))' "$W/out/$name-hover-$kind.png" "$scale" "$wx" "$wy" "${x}" "${y}" "${w}" "${top}" "${inset}")
        read -r dist offset <<<"$got"
        expect_near "$name: $kind surface top to what shows on top (surface starts $offset from the tile top)" "$dist" "$inset"
    done
    pointer m "$((wx + 5))" "$((wy + 5))"
}
expect_near() { # expect_near NAME ACTUAL WANTED: within one device pixel
    if python3 -I -c 'import sys; sys.exit(abs(float(sys.argv[1]) - float(sys.argv[2])) > 1.01 / float(sys.argv[3]))' "$2" "$3" "$scale"; then
        fact "ok   $1: $2 (wanted $3)"
    else
        fail "$1: wanted $3, got $2"
    fi
}
home_shelves() { # home_shelves LAYOUT SIZE TYPE...; "library" is the shelf of every album, one-track ones included
    local rows="" t layout=$1 size=$2
    shift 2
    for t in "$@"; do
        rows="$rows${rows:+,}{\"id\":\"$t\",\"type\":\"$t\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"$layout\",\"size\":\"$size\"$([ "$t" = library ] && echo ",\"source\":\"$library\"")}}"
    done
    ui surface home "{\"zones\":{\"shelves\":[$rows]}}"
    go home
    settle 1.5
}

for mode in dark light; do
    look "$mode"
    for size in s m l; do
        home_shelves carousel "$size" library favoriteTracks playlists
        name="home-$mode-$size"
        shot "$name"
        check_covers "$name" track single album playlist
        closeups "$name"
        hover_check "$name"
    done
    home_shelves list s library playlists
    shot "rows-$mode-s"
    check_covers "rows-$mode-s" single playlist
    closeups "rows-$mode-s"
    ui pageOptions albums '{"layout":"list"}'
    go albums
    settle 1.5
    shot "albums-list-$mode"
    check_covers "albums-list-$mode" single album
    closeups "albums-list-$mode"
    ui pageOptions albums '{"layout":"grid"}'
    go albums
    settle 1.5
    shot "albums-grid-$mode"
    check_covers "albums-grid-$mode" single album
    go playlists
    settle 1.5
    shot "playlists-$mode"
    check_covers "playlists-$mode" playlist
done

# compact and spacious density: the tile inset shrinks or grows and the sheets follow it, and one sheet stays apart from two
for density in compact spacious; do
    ui pref density "\"$density\""
    for mode in dark light; do
        look "$mode"
        home_shelves carousel s library favoriteTracks playlists
        name="density-$density-$mode"
        shot "$name"
        check_covers "$name" track single album playlist
        closeups "$name"
        hover_check "$name"
    done
done
ui pref density '"default"'

# the kind is part of the accessible name
home_shelves carousel m library favoriteTracks playlists
labels=$(ask props MediaTile label)
for want in "Lone Single, Single, Ed Frost" "Bright Day, Album, Ada Vale"; do
    case "$labels" in *"$want"*) fact "ok   accessible name: $want" ;; *) fail "accessible name lacks '$want': $labels" ;; esac
done

# rows whose picture is still loading over an emptied one draw the placeholder: the server takes the request and never
# answers it
python3 -I -c 'import socket, sys, time
s = socket.create_server(("127.0.0.1", 0))
open(sys.argv[1], "w").write(str(s.getsockname()[1]))
time.sleep(600)' "$W/silent.port" &
server=$!
wait_until "the silent server" 10 test -s "$W/silent.port"
go favorites
settle 2
ui coverGap "http://127.0.0.1:$(cat "$W/silent.port")/cover.png"
settle 1 300
shot cover-loading
states=$(ask coverStates)
expect "covers still on their way" "$(echo "$states" | cut -d' ' -f1,2 | xargs)" "0 loading 0 loading"
read -r _ _ x y w h <<<"$states"
crop cover-loading "$x" "$y" "$w" "$h" cover-loading-row
# pixel NAME: "drawn" when the first cover's square holds more than one shade
pixel() {
    python3 -I -c 'import sys
from PIL import Image
png, s, wx, wy, x, y, w, h = sys.argv[1], *map(float, sys.argv[2:])
c = Image.open(png).convert("L").crop((int((wx + x + 4) * s), int((wy + y + 4) * s), int((wx + x + w - 4) * s), int((wy + y + h - 4) * s)))
lo, hi = c.getextrema()
print("drawn" if hi - lo > 40 else "bare")' "$W/out/$1.png" "$scale" $(winat) "$x" "$y" "$w" "$h"
}
expect "the placeholder is drawn" "$(pixel cover-loading)" drawn
kill "$server"

# Added after everything above, which counts on the albums it made.
dir="$music/Ivy Stone/Two Faces"
mkdir -p "$dir"
n=0
for colours in "#22c55e-#052e16" "#f97316-#431407"; do
    n=$((n + 1))
    magick -size 600x600 -seed "$n" "plasma:$colours" -blur 0x20 "$W/face.png"
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$W/face.png" -map 0 -map 1 -t 60 -c:v copy \
        -disposition:v attached_pic -metadata title="Face $n" -metadata artist="Ivy Stone" -metadata album="Two Faces" \
        -metadata track="$n" "$dir/$n.flac" </dev/null || exit 1
done
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
# faces: each song's cover as "album" or "own", by track number
faces() {
    dp ipc browse.tracks library="$library" | jsonq '" ".join("own" if t["coverId"].startswith("pic-") else "album" if t["coverId"] == t["albumId"] else "?" for t in sorted((d["tracks"] if isinstance(d, dict) else d), key=lambda t: t["trackNo"]) if t["album"] == "Two Faces")'
}
both() { [ "$(faces | wc -w)" = 2 ]; }
wait_until "the two pictures" 60 both
expect "one song has the album's cover, the other its own" "$(faces)" "album own"
two=$(dp ipc browse.tracks library="$library" | jsonq 'json.dumps([{"library": t["library"], "id": t["id"]} for t in sorted((d["tracks"] if isinstance(d, dict) else d), key=lambda t: t["trackNo"]) if t["album"] == "Two Faces"])')
# the second song first: it plays with its own picture, the queue lists the other after it
pl_faces=$(rpc localPlaylists.create "{\"name\":\"Two Faces\",\"tracks\":$(echo "$two" | jsonq 'json.dumps(d[::-1])')}" | jsonq 'd["id"]')
rpc localPlaylists.play "{\"id\":\"$pl_faces\"}" >/dev/null
expand true
settle 3
shot own-covers-player
ui element queue view
settle 3
shot own-covers-list

[ "$failed" = 0 ]
