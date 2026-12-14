# headless-timeout: 300
# The built-in engine plays what mpv isn't needed for: AAC in an .m4a with its index at the end, a fragmented .m4a,
# Opus in .webm and .mka. Each is indexed with its title and length, plays, and follows a seek; an ALAC .m4a is
# skipped with the snackbar and the queue moves on. Run as DPLAYER_BACKEND=builtin make headless SCENARIO=scripts/headless/codecs.sh
facts="$W/out/facts.txt"
failed=0
fact() { echo "$1" >>"$facts"; }
fail() {
    echo "FAIL $1" | tee -a "$facts"
    failed=1
}
skip() {
    echo "SKIP codecs: $1" | tee -a "$facts"
    exit 0
}
need() {
    command -v "$1" >/dev/null || skip "$1 not found"
}
need ffmpeg
for enc in aac libopus alac; do
    ffmpeg -hide_banner -encoders 2>/dev/null | grep -q " $enc " || skip "ffmpeg has no $enc encoder"
done
[ "${DPLAYER_BACKEND:-}" = builtin ] || { echo "FAIL codecs: run with DPLAYER_BACKEND=builtin"; exit 1; }

dir="$W/music/Codec Artist/Codec Album"
mkdir -p "$dir"
# NUMBER TITLE SECONDS FILE ENCODER-ARGS...
encode() {
    local n=$1 title=$2 secs=$3 file=$4
    shift 4
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + 60 * n)):duration=$secs" \
        -metadata title="$title" -metadata artist="Codec Artist" -metadata album="Codec Album" -metadata track="$n" \
        "$@" "$dir/$file" || exit 1
}
encode 1 "AAC index at end" 30 1.m4a -c:a aac -b:a 128k
encode 2 "AAC fragmented" 32 2.m4a -c:a aac -b:a 128k -movflags frag_keyframe+empty_moov
encode 3 "Opus in WebM" 34 3.webm -c:a libopus -b:a 96k
encode 4 "ALAC needs mpv" 36 4.m4a -c:a alac
encode 5 "Opus in Matroska" 38 5.mka -c:a libopus -b:a 96k
titles=("" "AAC index at end" "AAC fragmented" "Opus in WebM" "ALAC needs mpv" "Opus in Matroska")
lengths=(0 30 32 34 36 38)
formats=("" M4A M4A WEBM M4A MKA)

json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
library=$(rpc libraries.list '{}' | json 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
tracks() { rpc browse.tracks "{\"library\":\"$library\",\"limit\":500}"; }
# the library's rows of the generated files: title, length in seconds and format, in track order
rows() { tracks | json '[(t["title"], round(t["duration"]), t["format"]) for t in d["tracks"] if t["artist"] == "Codec Artist"]'; }
has_codec_tracks() { [ "$(tracks | json 'len([t for t in d["tracks"] if t["artist"] == "Codec Artist"])')" = 5 ]; }
wait_until "the five codec files to be indexed" 30 has_codec_tracks
fact "library rows: $(rows)"
for n in 1 2 3 4 5; do
    row="('${titles[$n]}', ${lengths[$n]}, '${formats[$n]}')"
    rows | grep -qF "$row" || fail "the library has no row $row"
done

status() { rpc player.status '{}'; }
[ "$(status | json 'd["backend"]')" = builtin ] || fail "the player isn't on the built-in backend"
pstate() { status | json 'd.get("state", "")'; }
ptitle() { status | json '(d.get("track") or {}).get("title", "")'; }
ppos() { status | json 'd.get("position", 0)'; }
is_playing() { [ "$(pstate)" = playing ] && [ "$(ptitle)" = "$1" ]; }
at_least() { awk -v a="$(ppos)" -v b="$1" 'BEGIN { exit !(a >= b) }'; }
near() { awk -v a="$(ppos)" -v b="$1" 'BEGIN { d = a - b; exit !(d > -1 && d < 6) }'; }

dp play "$dir" >/dev/null 2>&1
for n in 1 2 3; do
    title=${titles[$n]}
    wait_until "$title to play" 15 is_playing "$title"
    start=$(ppos)
    wait_until "$title's position to advance" 10 at_least "$(awk -v p="$start" 'BEGIN { print p + 1.5 }')"
    fact "playing $title at $(ppos), status: $(status | cut -c1-200)"
    half=$((lengths[n] / 2))
    dp seek "$half" >/dev/null 2>&1
    wait_until "$title's position to follow the seek to $half" 10 near "$half"
    wait_until "$title to advance past the seek" 10 at_least $((half + 2))
    wait_until "$title to keep playing after the seek" 10 is_playing "$title"
    settle "" 200
    shot "0$n-${title// /-}"
    fact "after seek to $half: $(ppos)"
    [ "$n" = 3 ] || dp next >/dev/null 2>&1
done

mark=$(logmark "$XDG_STATE_HOME/dplayer/daemon.log")
dp next >/dev/null 2>&1
has_notice() { ask props .notice notice | grep -q "Skipped tracks that require mpv"; }
wait_until "the snackbar for the ALAC file" 15 has_notice
settle "" 200
shot 04-alac-skipped
fact "notice: $(ask props .notice notice | tr -d '\n')"
logsince "$XDG_STATE_HOME/dplayer/daemon.log" "$mark" | grep -q 'requires mpv' || fail "the daemon log has no requires-mpv line"
wait_until "the queue to move on to ${titles[5]}" 15 is_playing "${titles[5]}"
fact "after the skip: $(status | cut -c1-200)"
dp seek 19 >/dev/null 2>&1
wait_until "${titles[5]}'s position to follow the seek" 10 near 19
wait_until "${titles[5]} to advance past the seek" 10 at_least 21
shot 05-matroska

go tracks
settle "" 300
shot 06-library

[ "$failed" = 0 ] || exit 1
echo "ok: codecs"
