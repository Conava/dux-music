# headless-timing: measures frame gaps or click timing, which a loaded machine fails; runs alone, a missed limit is measured again
# A page opens on the click: with the real pointer on a tile or a library button, the first frame after the route
# changes holds the page itself with its own title, while the service still holds back the page's data, and exactly
# one enter animation runs.
# Albums, artists and playlists of the server library (SERVER=1, which delays every answer) and of YouTube Music
# (YTM=1, whose fake holds the clicked item's browse), then the library page's Artists, Playlists and Albums buttons.
# No frame after the click reads two pages' titles together, and a page opened without what the click knew (an id
# only) shows no general word ("Album", "Playlist", "Artist") or a made-up "0:00" before its own text comes.
# A page reached the same way again, with its data cached, opens as fast. FIRST_MAX (400 ms) is the longest the first
# frame may take after the route changes.
failed=0
DELAY=${DELAY:-1500}
FIRST_MAX=${FIRST_MAX:-400}
fact() {
    echo "$*" >>"$W/out/facts.txt"
}
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
if [ -z "${SERVER:-}" ] && [ -z "${YTM:-}" ]; then
    fail "needs SERVER=1 or YTM=1"
    exit 1
fi
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }

# probed NAME ROUTE TITLE CLICK...: arms the probe, clicks, and checks the first frame after the route changed: the
# route is ROUTE and a title of TITLE (a part of it for a title that is built from several) is in the page tree (it fades in
# with the page's one enter animation), within FIRST_MAX ms; FORBID, when set, is a title no frame may show, and the navigation runs exactly one
# page enter animation
probed() {
    local name=$1 route=$2 title=$3 reply before after
    shift 3
    before=$(ask enterCount)
    ui clickProbeStart
    "$@"
    for _ in $(seq 1 50); do
        reply=$(ask clickProbeResult)
        [ -n "$reply" ] && break
        sleep 0.1
    done
    if [ -z "$reply" ]; then
        fail "$name: the route never changed"
        return
    fi
    sleep 1.8
    ask clickProbeFrames >"$W/out/frames-${name// /_}.json"
    after=$(ask enterCount)
    python3 -I - "$name" "$route" "$title" "$FIRST_MAX" "$reply" "${FORBID:-}" "$((after - before))" <<'P' >>"$W/out/facts.txt" || failed=1
import json, sys
name, route, title, limit, reply, forbid, enters = sys.argv[1:]
r = json.loads(reply)
top = max((t["size"] for t in r["texts"]), default=0)
seen = [t["text"] for t in r["texts"] if t["size"] == top]
if r["route"] != route:
    print(f"FAIL {name}: opened {r['route']}, wanted {route}")
    sys.exit(1)
if not any(title in t for t in seen):
    print(f"FAIL {name}: the first frame draws {seen} at the top size, wanted '{title}'")
    sys.exit(1)
if forbid and any(forbid in t["text"] for t in r["texts"]):
    print(f"FAIL {name}: the first frame draws '{forbid}', another page's title")
    sys.exit(1)
if enters != "1":
    print(f"FAIL {name}: {enters} page enter animations ran, wanted 1")
    sys.exit(1)
if r["ms"] > int(limit):
    print(f"FAIL timing first frame of {name}: {r['ms']} ms, over {limit}")
    sys.exit(1)
print(f"ok   timing first frame of {name}: {r['ms']} ms, limit {limit}")
P
    python3 -I - "$name" "$W/out/frames-${name// /_}.json" <<'P' >>"$W/out/facts.txt" || failed=1
import json, sys
name, path = sys.argv[1:]
# titles are drawn at 28 px (a list page's) or more; any drawn above 2% of full counts
TITLE_SIZE, READABLE = 28, 0.02
for f in json.load(open(path)):
    titles = {t["text"] for t in f["texts"] if t["size"] >= TITLE_SIZE and t["opacity"] > READABLE}
    if len(titles) > 1:
        print(f"FAIL {name}: the frame at {f['ms']} ms reads {sorted(titles)} together")
        sys.exit(1)
print(f"ok   {name}: no frame reads two titles together")
P
}

# unseeded NAME PAGE ID: opens a page by its id alone, the library holding back its answer; no frame may draw the
# page's kind as a word ("Album", "Playlist on ...") or a duration before the title is known
unseeded() {
    local name=$1 page=$2 id=$3 reply
    echo "${id#*:}" >"$W/ytm/hold"
    ui clickProbeStart
    ui open "$page" "$id"
    for _ in $(seq 1 50); do
        reply=$(ask clickProbeResult)
        [ -n "$reply" ] && break
        sleep 0.1
    done
    sleep 1.8
    ask clickProbeFrames >"$W/out/frames-${name// /_}.json"
    shot "instant-$name"
    rm -f "$W/ytm/hold"
    python3 -I - "$name" "$W/out/frames-${name// /_}.json" <<'P' >>"$W/out/facts.txt" || failed=1
import json, re, sys
name, path = sys.argv[1:]
READABLE = 0.25
general = re.compile(r"^(Album|Artist|Playlist on .*|Local playlist|0:00)$")
frames = json.load(open(path))
for f in frames:
    for t in f["texts"]:
        if t["opacity"] > READABLE and general.match(t["text"]):
            print(f"FAIL {name}: the frame at {f['ms']} ms draws '{t['text']}' before the page knows its title")
            sys.exit(1)
if not frames:
    print(f"FAIL {name}: no frame came")
    sys.exit(1)
print(f"ok   {name}: no general word drawn before the title ({len(frames)} frames)")
P
    settle 1.5
    ui back
    settle 1.5
}

# tile_click NAME KIND ROUTEPAGE [TITLE]: clicks the first tile of KIND (or the one titled TITLE) on the page shown
tile_click() {
    local name=$1 kind=$2 page=$3 x y id title wx wy
    read -r x y id title < <(ask tilePoint "$kind" "${4:-}")
    if [ -z "$x" ]; then
        fail "$name: no $kind tile on the page"
        return
    fi
    TILE_ID=$id
    read -r wx wy < <(winat)
    probed "$name" "$page/$id" "$title" click "$((wx + x))" "$((wy + y))"
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2
look dark bento

if [ -n "${SERVER:-}" ]; then
    echo "$DELAY" >"$W/server/delay"
    for kind in albums artists playlists; do
        single=${kind%s}
        go "$kind"
        settle 1
        tile_click "server $single tile" "$single" "$single"
        shot "instant-server-$single"
        ui back
        settle 1.5
    done
    # a tile, Back and another tile at once: the second page's first frame shows its own title only
    go albums
    settle 1
    tile_click "first album" album album "First Light"
    ui back
    listed() { [ -n "$(ask tilePoint album "Night Drive")" ]; }
    wait_until "the albums page after Back" 10 listed
    FORBID="First Light" tile_click "second album right after Back" album album "Night Drive"
    ui back
    settle 1.5
    # a frame sequence right after a click: the same page fades in throughout
    read -r x y _ _ < <(ask tilePoint album "Second Wind")
    read -r wx wy < <(winat)
    click "$((wx + x))" "$((wy + y))"
    shot instant-seq-1
    shot instant-seq-2
    shot instant-seq-3
    settle 1.5
    ui back
    settle 1.5
    rm -f "$W/server/delay"
fi

if [ -n "${YTM:-}" ]; then
    touch "$W/ytm/more"
    ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
    rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
    has_library() { [ -n "$(rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]')" ]; }
    wait_until "the library to be added" 30 has_library
    lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "ytmusic"][0]')
    synced() { [ "$(rpc libraries.list '{}' | jsonq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
    wait_until "the first sync" 120 synced

    # a shelf tile of an album on Home, the service's answer for its page held back; the shelves of a source just added
    # push the others down as they come
    go home
    still() {
        local was
        was=$(ask tilePoint album "Night Signals")
        [ -n "$was" ] && sleep 2 && [ "$(ask tilePoint album "Night Signals")" = "$was" ]
    }
    wait_until "the album's tile on Home to stay in place" 60 still
    read -r _ _ id _ < <(ask tilePoint album "Night Signals")
    echo "${id#*:}" >"$W/ytm/hold"
    tile_click "ytm album tile" album album "Night Signals"
    shot "instant-ytm-album"
    rm -f "$W/ytm/hold"
    settle 1.5
    ui back
    settle 1.5

    # the library page's buttons open their lists at once, their data held
    ui open library "$lib"
    wait_until "the library page" 10 ask_is "library/$lib" route
    settle 1.5
    for kind in playlist album; do
        shown() { [ -n "$(ask tilePoint "$kind" "")" ]; }
        wait_until "a $kind tile on the library page" 30 shown
        read -r _ _ id _ < <(ask tilePoint "$kind" "")
        unseeded "unseeded $kind" "$kind" "$id"
    done
    for kind in artists playlists albums; do
        read -r x y < <(ask rowButtonPoint "$kind")
        if [ -z "$x" ]; then
            fail "ytm $kind button: not on the library page"
            continue
        fi
        label=$(python3 -I -c 'import sys; print(sys.argv[1].capitalize())' "$kind")
        read -r wx wy < <(winat)
        probed "ytm $kind button" "libraryList/$lib/$kind" "$label" click "$((wx + x))" "$((wy + y))"
        shot "instant-ytm-button-$kind"
        settle 1.5
        if [ "$kind" != albums ]; then
            # an item of the list, its page held back
            single=${kind%s}
            listed() { [ -n "$(ask tilePoint "$single" "")" ]; }
            wait_until "a $single in the list" 30 listed
            read -r _ _ id _ < <(ask tilePoint "$single" "")
            echo "${id#*:}" >"$W/ytm/hold"
            tile_click "ytm $single of the list" "$single" "$single"
            shot "instant-ytm-$single"
            rm -f "$W/ytm/hold"
            settle 1.5
            ui back
            settle 1.5
        fi
        ui back
        settle 1.5
    done
fi

fact "scenario took $SECONDS s"
[ "$failed" = 0 ]
