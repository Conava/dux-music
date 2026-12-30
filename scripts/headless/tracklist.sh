# The track list: no closed dialog holds the keyboard, typed keys all reach the search, the column header keeps each title
# over its column from narrow to wide, shrinking the columns logs no error, and below the compact width the split button
# sorts and flips the direction.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
keys() {
    for ((i = 0; i < ${#1}; i++)); do
        wtype "${1:i:1}"
        settle 0.3 100
    done
}
search_text() { qs ipc -p "$W/tree" call headless searchText; }

# Before anything is clicked: a closed dialog holding the focus takes every key.
for page in home tracks; do
    go "$page"
    expect "no closed dialog focused on $page" "$(ask closedDialogFocus | tr -d '\n')" ""
done

go tracks
ui focusSearch
settle
keys "Track 2xy"
settle
shot typing-search
expect "page search" "$(search_text)" "Track 2xy"
# the filter would hide the rows the next legs read
wtype -M ctrl -k a -m ctrl
wtype -k BackSpace
wait_until "the search to clear" 5 eval '[ -z "$(search_text)" ]'
wtype -k Escape


# --- the columns
go tracks
settle
ui pageOptions tracks '{"lines":[]}'
settle
shot columns-empty
ui pageOptions tracks '{"lines":["artist","album","genre"]}'
settle


# --- sorting below the compact width
silence() { ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 1 -metadata title="$1" -metadata artist="$2" -metadata album="Odds" -metadata track=1 "$3"; }
# the rows' field, comma separated, in list order
rows() { ask props TrackRow "$1" | python3 -I -c 'import json, sys; print(",".join(str(v["title"] if isinstance(v, dict) else v) for v in json.load(sys.stdin)))'; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle
}

mkdir -p "$W/music/Aaa Artist" "$W/music/Zzz Artist"
silence "Odd A" "Aaa Artist" "$W/music/Aaa Artist/a.flac"
silence "Odd Z" "Zzz Artist" "$W/music/Zzz Artist/z.flac"
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)[0]["id"] if isinstance(d, dict) else d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
wait_until "the two new tracks" 30 eval 'rpc browse.tracks "{\"library\":\"$library\"}" | grep -q "Odd Z"'

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000
go tracks
settle
expect "wide: no sort button" "$(ask namedAll "Sort by" | tr -d '\n')" ""
shot narrowsort-wide
resize 700 900
settle
shot narrowsort-title

clicknamed "Sort by"
settle
shot narrowsort-menu
key() { wtype "$@"; settle 0.6 150; }
key -k Down
key -k Return
settle
shot narrowsort-artist
expect "artist sort: rows show the artist" "$(rows sortText)" "Aaa Artist,Test Artist,Test Artist,Test Artist,Test Artist,Test Artist,Test Artist,Test Artist,Test Artist,Zzz Artist"
expect "artist sort: first row" "$(rows track | cut -d, -f1)" "Odd A"
clicknamed "Sort by: Artist"
settle
shot narrowsort-desc
expect "flipped: first row" "$(rows track | cut -d, -f1)" "Odd Z"
expect "flipped: last row" "$(rows track | rev | cut -d, -f1 | rev)" "Odd A"


# --- the column header from narrow to wide, also sorted by what has no column
refs=$(rpc browse.tracks "{\"library\":\"$library\"}" | python3 -I -c '
import json, sys
t = json.load(sys.stdin)["result"]
t = t.get("tracks", t) if isinstance(t, dict) else t
print(json.dumps([{"library": x["library"], "id": x["id"]} for x in t[:5]]))')
mix=$(rpc localPlaylists.create "{\"name\":\"Mix\",\"tracks\":$refs}" | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["id"])')
# one_width NAME WIDTH: the header by numbers, and where Shuffle all stands
one_width() {
    local got wrong
    got=$(ask trackHeader)
    [ -n "$got" ] || { fail "$1 at $2: no track list"; return; }
    wrong=$(printf '%s' "$got" | python3 -I "$W/scripts/headercheck.py")
    [ -z "$wrong" ] || fail "$1 at $2: $wrong"
    echo "$1 $2 $got" >>"$W/out/headers.txt"
}
widths() { # NAME
    local w
    for w in 600 800 1000 1240 "$widest"; do
        resize "$w" 900
        one_width "$1" "$w"
        case $w in 800 | 1240) shot "header-$1-$w" ;; esac
    done
}
widest=$(python3 -I -c 'import sys; print(min(2000, int(2560 / float(sys.argv[1])) - 40))' "${HEADLESS_SCALE:-1}")
ui pageOptions tracks '{"sort":"added","descending":true}'
resize 1240 900
go collection
settle
widths library
expect "Shuffle all stands in the header while it has room" "$(resize 1600 900; ask rect headerShuffle | wc -w)" 5
ui pageOptions tracks '{"sort":"title","descending":false}'
ui open playlist ":$mix"
settle
widths playlist
go albums
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
settle
widths album
expect "headers checked" "$([ "$(wc -l <"$W/out/headers.txt")" -ge 15 ] && echo 1)" 1


[ "$failed" = 0 ]
