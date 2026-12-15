# Page switches on a library of a real size: 1000 albums by 700 artists. Clicks every navigation entry on the rail
# with the real pointer, three rounds, and records the frames from the click on. The first round may build a page
# (the entries' pages are built ahead once the window shows its first page); later rounds must only show it. Fails on
# a gap over FIRST_MAX (80 ms) in the first round or WARM_MAX (40 ms) after it. gaps.txt lists "round entry worst".
# Then drags the letter index down and back up on the Albums grid, the Artists list and the Tracks list, and fails on a gap over GAP_MAX
# (GAP_MAX, 80 ms) or more jumps than frames.
failed=0
DRAG_MAX=${GAP_MAX:-80}
FIRST_MAX=${FIRST_MAX:-80}
WARM_MAX=${WARM_MAX:-40}
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}

ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 1 "$W/seed.flac"
python3 -I - "$W" <<'PY'
import os, shutil, subprocess, sys
w = sys.argv[1]
genres = ["Rock", "Jazz", "Electronic", "Pop", "Classical", "Hip-Hop", "Folk", "Metal"]
for a in range(1000):
    artist = f"{chr(65 + (a * 5) % 26)}rtist {a % 700:03d}"
    album = f"{chr(65 + (a * 7) % 26)}lbum {a:04d}"
    d = f"{w}/music/big/{artist}/{album}"
    os.makedirs(d, exist_ok=True)
    f = f"{d}/1.flac"
    shutil.copy(f"{w}/seed.flac", f)
    subprocess.run(["metaflac", "--remove-all-tags", f"--set-tag=TITLE={chr(65 + (a * 11) % 26)}ong {a}", f"--set-tag=ARTIST={artist}", f"--set-tag=ALBUM={album}", "--set-tag=TRACKNUMBER=1", f"--set-tag=GENRE={genres[a % 8]}", f"--set-tag=DATE={1970 + a % 50}", f], check=True)
PY
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)[0]["id"] if isinstance(d, dict) else d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
last=$(python3 -I -c 'print(chr(65 + (999 * 7) % 26) + "lbum 0999")')
for _ in $(seq 1 240); do
    [ -n "$(ask albumId "$last" | tr -d '\n')" ] && break
    sleep 0.2
done
[ -n "$(ask albumId "$last" | tr -d '\n')" ] || fail "the scan did not finish in 120 s"

ui navStyle rail
settle 1.5
pointer m 1278 720
sleep 0.2
pointer m 1280 720
# the entries' pages build ahead after the first page shows
sleep 6

labels=()
for entry in $(ask navEntries); do
    case $entry in
    page:home) labels+=(Home) ;;
    page:playlists) labels+=(Playlists) ;;
    page:favorites) labels+=(Favorites) ;;
    page:tracks) labels+=(Tracks) ;;
    page:albums) labels+=(Albums) ;;
    page:artists) labels+=(Artists) ;;
    esac
done
[ "${#labels[@]}" -ge 5 ] || fail "only ${#labels[@]} known navigation entries: $(ask navEntries)"

for round in 1 2 3; do
    for label in "${labels[@]}"; do
        read -r x y w h < <(ask namedAll "$label" | sed -n 1p)
        [ -n "$x" ] || {
            fail "no rail entry $label"
            continue
        }
        read -r wx wy < <(winat)
        pointer m "$((wx + x + w / 2 - 2))" "$((wy + y + h / 2))"
        sleep 0.1
        pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
        sleep 0.4
        ui timedFrom main
        pointer c
        sleep 1.2
        frames=$(ask timedStop)
        worst=$(tr ' ' '\n' <<<"$frames" | sort -n | tail -1)
        echo "$round $label ${worst:--}" >>"$W/out/gaps.txt"
        max=$([ "$round" = 1 ] && echo "$FIRST_MAX" || echo "$WARM_MAX")
        if [ -z "$worst" ]; then
            fail "round $round $label: no frames"
        elif [ "$worst" -gt "$max" ]; then
            fail "round $round $label: worst gap $worst ms over $max ms ($frames)"
        else
            fact "ok   round $round $label: worst gap $worst ms"
        fi
    done
done
shot end

# A pointer drag through the whole letter index, a step every 12 ms
ui pref letterIndex true
for page in albums artists tracks; do
    [ "$page" = artists ] || ui pageOptions "$page" '{"sort":"title"}'
    go "$page"
    settle 2
    wait_until "the $page page's letter index" 10 test -n "$(ask letterCells)"
    read -r wx wy < <(winat)
    cells=$(ask letterCells)
    [ -n "$cells" ] || {
        fail "$page: no letter index"
        continue
    }
    read -r cx top <<<"$(awk 'NR == 1 {print $3, $4}' <<<"$cells")"
    bottom=$(awk 'END {print $4}' <<<"$cells")
    pointer m "$((wx + cx - 2))" "$((wy + top))"
    sleep 0.2
    pointer m "$((wx + cx))" "$((wy + top))"
    sleep 0.3
    pointer u
    sleep 0.3
    # a click's jump is the cost of one jump alone
    base=0
    for letter in G P W; do
        read -r lx ly < <(awk -v l="$letter" '$1 == "letter" && $2 == l {print $3, $4}' <<<"$cells")
        pointer m "$((wx + lx - 2))" "$((wy + ly))"
        sleep 0.1
        pointer m "$((wx + lx))" "$((wy + ly))"
        sleep 0.5
        ui timedFrom main
        pointer c
        sleep 0.8
        gap=$(ask timedStop | tr ' ' '\n' | sort -n | tail -1)
        [ "${gap:-0}" -gt "$base" ] && base=$gap
        pointer m "$((wx + cx))" "$((wy + top))"
    done
    limit=$DRAG_MAX
    pointer d
    sleep 0.3
    ui letterJumpsStart
    ui timedFrom main
    steps=$(python3 -I -c '
import sys
x, a, b = (int(v) for v in sys.argv[1:4])
ys = list(range(a, b, 3)) + list(range(b, a, -3))
print("\n".join(f"m {x} {y}\ns 12" for y in ys))' "$((wx + cx))" "$((wy + top))" "$((wy + bottom))")
    pointer "$steps"
    # the pointer process plays the lines at its own pace, 12 ms each plus its own work
    sleep "$(awk -v n="$(grep -c '^m ' <<<"$steps")" 'BEGIN { print n * 0.02 + 1 }')"
    jumps=$(ask letterJumpsStop)
    frames=$(ask timedStop)
    echo "$frames" >"$W/out/drag-$page.frames"
    pointer u
    sleep 0.4
    worst=$(tr ' ' '\n' <<<"$frames" | sort -n | tail -1)
    njumps=$(wc -w <<<"$jumps")
    nframes=$(wc -w <<<"$frames")
    echo "drag-$page ${worst:--} $nframes $njumps" >>"$W/out/gaps.txt"
    if [ -z "$worst" ] || [ "$njumps" -lt 4 ]; then
        fail "$page drag: $njumps jumps, worst gap '${worst:-none}' in $nframes frames"
    elif [ "$worst" -gt "$limit" ]; then
        fail "$page drag: worst gap $worst ms over $limit ms (a click's jump: $base ms) in $nframes frames ($njumps jumps)"
    elif [ "$njumps" -gt "$nframes" ] || [ -n "$(tr ' ' '\n' <<<"$jumps" | uniq -d)" ]; then
        fail "$page drag: $njumps jumps in $nframes frames, or one repeated ($jumps)"
    else
        fact "ok   $page drag: worst gap $worst ms (limit $limit, a click's jump $base ms), $njumps jumps in $nframes frames"
    fi
done
[ "$failed" = 0 ]
