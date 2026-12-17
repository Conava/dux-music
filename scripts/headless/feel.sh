# headless-timeout: 900
# Every motion of the app, timed: track changes, pages, menus, a dialog, queue edits, tabs, the rail, the floating
# pill, a shelf, presses, then the idle window, a hidden window and speed 0. Each leg records the frame gaps of its
# motions (worst gap <= GAP_MAX, default 80 ms), a still a third of the way in at a slow speed that must differ from
# the end, a shot 150 ms in with reduce motion that must equal the settled one, its end state, and that the window
# draws nothing for 1.5 s once settled and paused. FEEL_LEGS="queue press" runs only those legs; FEEL_SPEED=1000 runs
# them at that animation speed (default 250). gaps.txt lists "leg worst frames".
failed=0
SECONDS=0
GAP_MAX=${GAP_MAX:-80}
SPEED=${FEEL_SPEED:-250}
SETTLE=0.8
L="$XDG_STATE_HOME/dmusic/ui.log"
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
# check ID OK DETAIL: OK is 1 when the check holds
check() {
    if [ "$2" = 1 ]; then fact "ok   $1: $3"; else fail "$1: $3"; fi
}
truth() { "$@" && echo 1 || echo 0; }
want() { [ -z "${FEEL_LEGS:-}" ] || [[ " $FEEL_LEGS " == *" $1 "* ]]; }
title() { [ "${1:-main}" = settings ] && echo "Dux Music Settings" || echo "Dux Music"; }
cap() { # NAME [WINDOW]: a shot of the main (or settings) window
    local x y w h
    read -r x y w h < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == sys.argv[1])
print(*c["at"], *c["size"])' "$(title "${2:-}")")
    grim -g "$x,$y ${w}x$h" "$W/out/$1.png"
}
# status FIELD: a field of the daemon's player status; title is the track's
status() { rpc player.status '{}' | python3 -I -c 'import json, sys; r = json.load(sys.stdin)["result"]; print((r.get("track") or {}).get("title", "") if sys.argv[1] == "title" else r.get(sys.argv[1], ""))' "$1"; }
park() { pointer m 5 5; }
# hover X Y [WINDOW]: the pointer on a window point, its hover settled
hover() {
    local wx wy
    read -r wx wy < <(winat "$([ "${3:-main}" = settings ] && echo "Dux Music Settings")")
    pointer m "$((wx + $1 - 2))" "$((wy + $2))"
    sleep 0.1
    pointer m "$((wx + $1))" "$((wy + $2))"
    sleep 0.5
}
centre() { # NAME: "X Y" of the middle of the item ask rect NAME finds
    local x y w h
    read -r x y w h _ < <(ask rect "$1")
    [ -n "$x" ] && echo "$((x + w / 2)) $((y + h / 2))"
}
named() { # LABEL [N]: "X Y W H" of the Nth item ask namedAll LABEL finds
    ask namedAll "$1" | sed -n "${2:-1}p"
}
# gaps NAME: ends the recording once no frame came for 400 ms, writes NAME.frames and checks the worst gap. At speed 0
# nothing animates: no frames is fine, and a click's own press and release frames (80 ms apart) are no gap to check
# (CLICKED=1, set by from)
gaps() {
    local worst n since
    for _ in $(seq 1 60); do
        since=$(ask sinceFrame)
        [ "$since" -ge 400 ] && break
        sleep "0.$(printf %03d $((since < 0 ? 400 : (400 - since > 999 ? 999 : 400 - since))))"
    done
    ask timedStop >"$W/out/$1.frames"
    LAYOUTS=$(ask timedLayouts)
    worst=$(tr ' ' '\n' <"$W/out/$1.frames" | sort -n | tail -1)
    n=$(wc -w <"$W/out/$1.frames")
    echo "$1 ${worst:--} $n" >>"$W/out/gaps.txt"
    if [ "$SPEED" = 0 ] && [ -z "$worst" ]; then
        check "gap $1" 1 "no frames at speed 0"
    elif [ "$SPEED" = 0 ] && [ "${CLICKED:-}" = 1 ]; then
        check "gap $1" 1 "click frames at speed 0, worst $worst ms not checked"
    elif [ -z "$worst" ]; then
        check "gap $1" 0 "no frames"
    else
        check "gap $1" "$(truth [ "$worst" -le "$GAP_MAX" ])" "worst $worst ms of $n frames"
    fi
}
# timed NAME ACTION [ARG]: an action of the headless target's timed, counted from the call
timed() {
    ui timed "$2" "${3:-}"
    gaps "$1"
}
# from NAME WINDOW CMD...: recording starts, then CMD acts (a click, a key); counted from the first frame
from() {
    local name=$1 win=$2
    shift 2
    ui timedFrom "$win"
    "$@"
    CLICKED=0
    case "$1 $2" in "pointer c" | "pointer r") CLICKED=1 ;; esac
    gaps "$name"
    CLICKED=0
}
# reflows NAME: during the last recording the page followed the width on several frames (at speed 0 it lands at once)
# and its grid changed its column count once at most
reflows() {
    local page view columns ok=1
    read -r page view columns <<<"$LAYOUTS"
    [ "$SPEED" = 0 ] || [ "$page" -gt 1 ] || ok=0
    [ "$columns" -le 1 ] || ok=0
    check "$1 follows the width" "$ok" "page width changed $page times, its view $view, its columns $columns"
}
# same A B: two shots of out/ look alike; a text caret or a scroll bar showing for a moment (a strip at most 8 px wide)
# doesn't count
same() {
    cmp -s "$W/out/$1.png" "$W/out/$2.png" && return 0
    local box
    box=$(magick "$W/out/$1.png" "$W/out/$2.png" -compose difference -composite -colorspace gray -threshold 1% -trim info:- 2>/dev/null | cut -d' ' -f3)
    [ "${box%x*}" -le 8 ] 2>/dev/null
}
# slow NAME DO UNDO [WINDOW]: at animation speed 2000, a shot shortly into DO differs from the settled shot; UNDO runs
# at the normal speed afterwards
slow() {
    ui animationDuration 2000
    sleep 0.3
    eval "$2"
    sleep 0.35
    cap "$1-mid" "${4:-}"
    calm "${4:-}"
    cap "$1-end" "${4:-}"
    if same "$1-mid" "$1-end"; then
        check "$1 moves" 0 "$1-mid.png equals $1-end.png"
    else
        check "$1 moves" 1 "$1-mid.png differs from $1-end.png"
    fi
    ui animationDuration "$SPEED"
    sleep 0.2
    eval "$3"
    calm "${4:-}"
}
# snap NAME DO UNDO [WINDOW] [SETTING]: with reduce motion (or SETTING, e.g. "animationDuration 0"), a shot 150 ms
# after DO equals the settled one.
snap() {
    local setting=${5:-reduceMotion true}
    ui $setting
    sleep 0.3
    eval "$2"
    sleep 0.15
    # the pointer is queued behind the click's hold: a late park would leave the hover and tooltip in the early shot
    if [[ $2 == *park* ]]; then
        for _ in $(seq 1 50); do
            [ "$(hyprctl cursorpos | tr -d ' ')" = "5,5" ] && break
            sleep 0.02
        done
    fi
    cap "$1-early" "${4:-}"
    calm "${4:-}"
    cap "$1-late" "${4:-}"
    if same "$1-early" "$1-late"; then
        check "$1 lands at once" 1 "$1-early.png equals $1-late.png"
    else
        check "$1 lands at once" 0 "$1-early.png differs from $1-late.png"
    fi
    eval "$3"
    calm "${4:-}"
    case $setting in reduceMotion*) ui reduceMotion false ;; *) ui animationDuration "$SPEED" ;; esac
    sleep 0.3
}
# midway ID DO TYPE PROP TEST: at animation speed 2000, shortly into DO the JSON list v of `ask props TYPE PROP`
# passes the Python expression TEST
midway() {
    local v
    ui animationDuration 2000
    sleep 0.3
    eval "$2"
    sleep 0.35
    v=$(ask props "$3" "$4")
    ui animationDuration "$SPEED"
    calm
    check "$1" "$(python3 -I -c "import json, sys; v = json.loads(sys.argv[1]); print(int(bool($5)))" "$v")" "$3 $4 midway: min $(python3 -I -c "import json, sys; v = json.loads(sys.argv[1]) or [0]; print(min(v), \"max\", max(v))" "$v")"
}
# rested ID: every list row (queue, tracks) is drawn at opacity and scale 1
rested() {
    local opacity scale
    opacity=$(ask props DListItem 'opacity*')
    scale=$(ask props DListItem 'scale*')
    check "$1 rows at rest" "$(python3 -I -c '
import json, sys
o, s = json.loads(sys.argv[1]), json.loads(sys.argv[2])
print(int(bool(o) and all(abs(x - 1) < 1e-6 for x in o + s)))' "$opacity" "$scale")" "$(wc -c <<<"$opacity$scale") bytes of opacities and scales"
}
# still NAME [WINDOW]: settled and paused, the window draws nothing for 1.5 s. A single late redraw is measured again:
# only what keeps drawing fails. A focused text field's caret blinks every 500 ms, which doesn't count.
still() {
    park
    calm "${2:-}" 1000
    local n again=0 gaps='' changed
    cap "idle-$1-a" "${2:-}"
    n=$(idleframes 1500 "${2:-main}")
    cap "idle-$1-b" "${2:-}"
    # where the window changed between the two shots: "WxH+X+Y", or "-1-1" for nowhere
    changed=$(magick "$W/out/idle-$1-a.png" "$W/out/idle-$1-b.png" -compose difference -composite -colorspace gray -threshold 1% -trim info:- 2>/dev/null | cut -d' ' -f4)
    if [ "$n" != 0 ]; then
        ui timedFrom "${2:-main}"
        sleep 1.5
        [ "$(ask sinceFrame)" -lt 1500 ] && again=1
        gaps=$(ask timedStop)
        [ -n "$gaps" ] && again=$(($(wc -w <<<"$gaps") + 1))
        if [ -n "$gaps" ] && [ -z "$(tr ' ' '\n' <<<"$gaps" | awk '$1 < 470 || $1 > 530')" ]; then
            check "idle $1" 1 "only a caret blinks ($n frames in 1.5 s)"
            return
        fi
        [ "$again" = 0 ] && fact "note idle $1: $n late frames, then none (changed $changed)"
    fi
    check "idle $1" "$(truth [ "$again" = 0 ])" "$n frames in 1.5 s$([ "$n" != 0 ] && echo ", $again in the next 1.5 s${gaps:+ (gaps $gaps)}, changed $changed")"
}
pausenow() {
    dp pause >/dev/null
    sleep 0.3
}

# Music: twelve one-track albums with their own cover and lyrics, so a skip changes cover, title and tint, and Home's
# shelves have pages to scroll
for i in $(seq -w 1 12); do
    dir="$W/music/Feel Artist/Feel $i"
    mkdir -p "$dir"
    echo "$dir|$i"
done | xargs -P 8 -I{} bash -c 'IFS="|" read -r d i <<<"$1"
magick -size 300x300 "gradient:hsl($((10#$i * 30)),80%,55%)-hsl($((10#$i * 30 + 90)),70%,25%)" "$d/cover.png"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$d/cover.png" -map 0 -map 1 -t 60 -c:v copy \
    -disposition:v attached_pic -metadata title="Feel Song $i" -metadata artist="Feel Artist" -metadata album="Feel $i" \
    -metadata genre="Ambient" -metadata track=1 "$d/1.flac"
for s in 0 5 10 15 20 25 30 35 40 45 50 55; do printf "[00:%02d.00]Line at second %d of song %s\n" "$s" "$s" "$i"; done >"$d/1.lrc"' _ {}
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Feel 12" | tr -d '\n')" ] && break
    sleep 0.2
done
# plays on earlier days, so Statistics has bars and rings
rpc browse.tracks "{\"library\":\"$library\"}" | python3 -I -c '
import json, sqlite3, sys, time
tracks = json.load(sys.stdin)["result"]
tracks = tracks.get("tracks", tracks) if isinstance(tracks, dict) else tracks
db = sqlite3.connect(sys.argv[1], timeout=10)
now = int(time.time())
for d in range(20):
    for t in tracks[d % len(tracks):][:1 + d % 4]:
        db.execute("INSERT INTO plays VALUES (?, ?, ?, ?, ?)", (t["library"], t["id"], t.get("albumId", ""), now - d * 86400 - 600, json.dumps(t)))
db.commit()' "$XDG_DATA_HOME/dmusic/history.db"
playlist=$(rpc localPlaylists.create "{\"name\":\"Feel Mix\",\"tracks\":$(rpc browse.tracks "{\"library\":\"$library\"}" | python3 -I -c '
import json, sys
t = json.load(sys.stdin)["result"]
t = t.get("tracks", t) if isinstance(t, dict) else t
print(json.dumps([{"library": x["library"], "id": x["id"]} for x in t[:6]]))')}" | python3 -I -c 'import json, sys; print(":" + json.load(sys.stdin)["result"]["id"])')
artist=$(rpc browse.artists "{\"library\":\"$library\"}" | python3 -I -c '
import json, sys
a = json.load(sys.stdin)["result"]
a = a.get("artists", a) if isinstance(a, dict) else a
print(next(x["id"] for x in a if x["name"] == "Feel Artist"))')
album=$(ask albumId "Feel 03")
# the window knows every track once Tracks has shown
go tracks
fact "setup took $SECONDS s"

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1
ui animationDuration "$SPEED"
look dark bento
# the legs that move the player to the side start from the Card look
ui playerLook card
go home
dp play "$W/music/Feel Artist" >/dev/null
sleep 2
pausenow
# one open and close first: the page text switches its antialiasing after the first cycle
expand true
expand false

# a queue of the twelve songs, paused on the first: a skip past a queue's end would start similar tracks playing
fresh() {
    dp play "$W/music/Feel Artist" >/dev/null
    sleep 1
    pausenow
}

leg_trackchange() {
    local where
    fresh
    for where in bento m3e bar side floating; do
        case $where in
        bento | m3e)
            look dark $where
            expand true
            ;;
        bar) expand false ;;
        side) ui element dock bar ;;
        floating) ui playerLook floating ;;
        esac
        sleep 1
        timed "trackchange-$where-next" next
        timed "trackchange-$where-prev" prev
    done
    # Floating is at the bottom only: Card brings the side back, a second Move puts it at the bottom
    ui playerLook card
    ui element dock bar
    look dark bento
    expand true
    # three skips within 300 ms end on the third one's cover and title
    local at want
    at=$(status index)
    ui act next ""
    ui act next ""
    ui act next ""
    settle 0.5 150
    calm
    want="Feel Song $(printf %02d $((at + 4)))"
    check "trackchange ends on the last skip" "$(truth [ "$(status title)" = "$want" ])" "playing '$(status title)', wanted '$want'"
    check "trackchange shows the last title" "$(python3 -I -c '
import json, sys
t, f = json.loads(sys.argv[1]), json.loads(sys.argv[2])
print(int(sys.argv[3] in t and all(x == 1 for x in f)))' "$(ask props TextSlide text)" "$(ask props TextSlide fade)" "$want")" "titles $(ask props TextSlide text), fades $(ask props TextSlide fade)"
    # the now-playing art hands a new cover over (the others have no handoff); at rest each shows the current source
    local arts
    arts='import json, sys
s, src, h = (json.loads(a) for a in sys.argv[1:4])
now = [(a, b) for a, b, on in zip(s, src, h) if on]'
    check "trackchange shows the last cover" "$(python3 -I -c "$arts
print(int(bool(now) and all(a == b != '' for a, b in now) and len({b for a, b in now}) == 1))" "$(ask props AlbumArt shown)" "$(ask props AlbumArt source)" "$(ask props AlbumArt handoff)")" "full view: $(ask props AlbumArt handoff | tr -cd t | wc -c) arts hand off"
    # the journey goes on in the view: the queue tab, a track removed, the view closed
    timed trackchange-queue pane queue
    timed trackchange-remove queueRemove "$(($(status index) + 1))"
    rested trackchange-queue
    timed trackchange-close expand false
    check "trackchange bar art hands off" "$(python3 -I -c "$arts
print(int(bool(now)))" "$(ask props AlbumArt shown)" "$(ask props AlbumArt source)" "$(ask props AlbumArt handoff)")" "bar: $(ask props AlbumArt handoff | tr -cd t | wc -c) arts hand off"
    slow trackchange "ui act next ''" ":"
    snap trackchange-reduce "ui act next ''" ":"
    pausenow
    still trackchange
}

leg_pages() {
    go home
    # the first visit builds everything cold; only warm visits count
    local page
    for page in "album $album" "artist $artist" "playlist $playlist"; do
        ui open $page
        settle 1.5
        ui back
        settle 1
    done
    ui go stats
    settle 1.5
    ui back
    settle 1
    timed pages-album open "album $album"
    layouts pages-album 1
    timed pages-back back
    timed pages-forward forward
    layouts pages-forward 1
    ui back
    settle 1
    timed pages-artist open "artist $artist"
    layouts pages-artist 1
    ui back
    settle 1
    timed pages-playlist open "playlist $playlist"
    layouts pages-playlist 1
    ui back
    settle 1
    timed pages-stats go stats
    layouts pages-stats 1
    fact "pages: Statistics shows $(ask countObjects statsBar) bars"
    local x y w h
    read -r x y w h < <(named "30 days")
    hover "$((x + w / 2))" "$((y + h / 2))"
    from pages-stats-range main pointer c
    slow pages-stats-range "clicknamed '7 days'" "clicknamed '30 days'"
    midway "pages-stats bars rise" "clicknamed '7 days'; park" StatisticsPage rise 'v and v[0] < 0.9'
    check "pages-stats bars at rest" "$(truth [ "$(ask props StatisticsPage rise)" = "[1]" ])" "rise $(ask props StatisticsPage rise)"
    ui pref statsDays 7
    go collection
    ui act libraryTab albums
    settle 1
    timed pages-tab libraryTab artists
    timed pages-tab-back libraryTab albums
    go home
    slow pages "ui open album $album" "ui back"
    snap pages-reduce "ui open album $album" "ui back"
    # a new page settles from slightly smaller, one reached by Back or Forward from slightly larger
    ui open album "$album"
    settle 1.5
    midway "pages-open enters smaller" "ui open artist $artist" .sourceComponent scale 'v and min(v) < 0.999'
    midway "pages-back enters larger" "ui back" .sourceComponent scale 'v and max(v) > 1.001'
    midway "pages-forward enters larger" "ui act forward ''" .sourceComponent scale 'v and max(v) > 1.001'
    ui back
    settle 1
    # the heart pops when it turns on, and only unfills when it turns off
    midway "favorite pops" "clicknamed Favorite; park" DIcon scale 'v and max(v) > 1.05'
    clicknamed Favorite
    park
    snap favorite-reduce "clicknamed Favorite; park" "clicknamed Favorite; park"
    still pages
    go home
}

# menuat NAME X Y: opens a menu with a right click at a window point and closes it with Escape, both timed; then once
# more for its size and its rows at rest
menuat() {
    hover "$2" "$3"
    from "$1-open" main pointer r
    from "$1-close" main wtype -k Escape
    sleep 0.5
    ui popupsStart
    pointer r
    settle 1.2
    ask popupsStop >"$W/out/$1.samples"
    check "$1 opens at its settled size" "$(python3 -I - "$W/out/$1.samples" <<'P'
import json, sys
s = [json.loads(l) for l in open(sys.argv[1]) if l.strip() and json.loads(l)["kind"] == "menu"]
print(int(bool(s) and len({(x["w"], x["h"]) for x in s}) == 1))
P
)" "$(wc -l <"$W/out/$1.samples") samples"
    local rows
    rows=$(ask menuRows 'opacity*')
    check "$1 rows at rest" "$(python3 -I -c 'import json, sys; r = json.loads(sys.argv[1]); print(int(bool(r) and all(abs(x - 1) < 1e-6 for x in r)))' "$rows")" "row opacities $rows"
    wtype -k Escape
    settle 0.5 150
}

# menuopen NAME WANT X Y BUTTON: at animation speed 2000 a press of BUTTON (c or r) at window point X Y opens a menu
# WANT ("below" or "above" its anchor) that grows from the anchor's side as one piece: in every frame its rows keep
# their distances and share one opacity, the visible edge at the anchor stays put and the far edge moves. Shots
# NAME-mid (shortly into the open) and NAME-end.
menuopen() {
    hover "$3" "$4"
    ui animationDuration 2000
    sleep 0.3
    ui popupsStart
    pointer "$5"
    sleep 0.2
    cap "$1-mid"
    calm
    cap "$1-end"
    ask popupsStop >"$W/out/$1.samples"
    ui animationDuration "$SPEED"
    local verdict
    verdict=$(python3 -I - "$W/out/$1.samples" "$2" <<'P'
import json, sys
s = [x for x in (json.loads(l) for l in open(sys.argv[1]) if l.strip()) if x["kind"] == "menu" and x.get("rows")]
if len(s) < 3:
    sys.exit(print(0, f"{len(s)} frames sampled"))
rest = s[-1]
up = rest["up"]
if up != (sys.argv[2] == "above"):
    sys.exit(print(0, f"opened {'above' if up else 'below'} its anchor"))
near, far = ("bottom", "top") if up else ("top", "bottom")
gaps = [r[0] - rest["rows"][0][0] for r in rest["rows"]]
own = edge = 0
grew = False
for x in s:
    moved = [r[0] - x["rows"][0][0] for r in x["rows"]]
    shades = [r[1] for r in x["rows"]]
    if len(moved) != len(gaps) or max(abs(a - b) for a, b in zip(moved, gaps)) > 0.5 or max(shades) - min(shades) > 0.01:
        own += 1
    if x[near] is None or rest[near] is None or abs(x[near] - rest[near]) > 0.5:
        edge += 1
    if x[far] is not None and rest[far] is not None and abs(x[far] - rest[far]) > 1:
        grew = True
ok = own == 0 and edge == 0 and grew
print(int(ok), f"{len(s)} frames {'above' if up else 'below'}: rows moved or faded on their own in {own}, the {near} edge moved in {edge}, the {far} edge {'moved' if grew else 'never moved'}")
P
)
    check "$1 opens from its anchor as one piece" "${verdict%% *}" "${verdict#* }"
    wtype -k Escape
    settle 0.5 150
}

# Home with Recently added as a carousel of small tiles: the default Home lists it as rows
tiles_home() {
    ui surface home '{"zones":{"shelves":[{"id":"added","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"s"}}]}}'
    settle 1.5
    go home
}

leg_menu() {
    ui open album "$album"
    settle 1.5
    local x y
    read -r x y < <(ask trackPoint)
    menuat menu-row "$x" "$y"
    menuopen menu-row-reveal below "$x" "$y" r
    slow menu "pointer r" "wtype -k Escape; sleep 0.5"
    snap menu-reduce "pointer r" "wtype -k Escape; sleep 0.5"
    tiles_home
    read -r x y w h < <(named "Feel 01, Single, Feel Artist")
    menuat menu-tile "$((x + w / 2))" "$((y + h / 3))"
    ui resetSurface home
    # a track row near the bottom opens its menu above the pointer
    go tracks
    read -r x y < <(ask lowestTrackPoint)
    menuopen menu-flip-reveal above "$x" "$y" r
    go home
    expand true
    ui act pane lyrics
    settle 1
    local button
    button=$(ask lyricsMenu | python3 -I -c 'import json, sys; b = json.load(sys.stdin).get("button"); print(*b if b else "")')
    if [ -n "$button" ]; then
        read -r x y <<<"$button"
        hover "$x" "$y"
        from menu-lyrics-open main pointer c
        from menu-lyrics-close main wtype -k Escape
    else
        fact "menu: no lyrics source menu shows"
    fi
    expand false
    still menu
}

leg_dialog() {
    go home
    from dialog-open main ui showDetails "Feel Song 02"
    from dialog-close main wtype -k Escape
    slow dialog "ui showDetails 'Feel Song 02'" "wtype -k Escape"
    snap dialog-reduce "ui showDetails 'Feel Song 02'" "wtype -k Escape"
    still dialog
}

# queueat WHERE: three tracks added after the current one, one removed, one moved, one added and moved at once; then
# every queue row at rest
queueat() {
    local at
    at=$(status index)
    timed "queue-$1-add" queueAdd 3
    timed "queue-$1-remove" queueRemove "$((at + 2))"
    timed "queue-$1-move" queueMove "$((at + 1)) $((at + 3))"
    # a move while an added row still fades in must not leave it half faded
    ui act queueAdd 1
    ui act queueMove "$((at + 2)) $((at + 1))"
    calm
    rested "queue-$1"
}

leg_queue() {
    # a grid beside the opening panel: the page follows the width
    go albums
    settle 1
    timed panel-open pane queue
    reflows panel-open
    settle 1
    timed panel-close pane ""
    reflows panel-close
    go home
    ui act pane queue
    settle 1.5
    queueat side
    slow queue "ui act queueAdd 1" ":"
    snap queue-reduce "ui act queueAdd 1" ":"
    ui act pane ""
    expand true
    ui act pane queue
    settle 1
    queueat view
    expand false
    still queue
}

leg_tabs() {
    local style
    for style in bento m3e; do
        look dark $style
        expand true
        ui act pane lyrics
        settle 1
        timed "tabs-$style-queue" pane queue
        timed "tabs-$style-lyrics" pane lyrics
        # closing the pane fades it out in both styles
        slow "tabs-$style-close" "ui act pane ''" "ui act pane lyrics"
        timed "tabs-$style-pane-close" pane ""
        timed "tabs-$style-pane-open" pane lyrics
    done
    look dark bento
    settle 0.5 150
    slow tabs "ui act pane queue" "ui act pane lyrics"
    snap tabs-reduce "ui act pane queue" "ui act pane lyrics"
    expand false
    ui element dock bar
    settle 1
    ui act pane lyrics
    settle 1
    timed tabs-side-queue pane queue
    timed tabs-side-lyrics pane lyrics
    ui element dock bar
    settle 1
    go collection
    timed tabs-library libraryTab artists
    timed tabs-library-back libraryTab albums
    slow tabs-library "ui act libraryTab artists" "ui act libraryTab albums"
    ui settings general
    settle 2
    # the search field has the focus when the window opens, and its caret blinking would count as frames
    wtype -k Tab
    calm settings
    local x y
    # the first visit builds the page
    read -r x y < <(ask settingsPoint Appearance 0)
    hover "$x" "$y" settings
    from tabs-settings-appearance-first settings pointer c
    read -r x y < <(ask settingsPoint General 0)
    hover "$x" "$y" settings
    from tabs-settings-general settings pointer c
    read -r x y < <(ask settingsPoint Appearance 0)
    hover "$x" "$y" settings
    from tabs-settings-appearance settings pointer c
    read -r x y < <(ask settingsPoint General 0)
    hover "$x" "$y" settings
    pointer c
    slow tabs-settings "ui settings appearance" "ui settings general" settings
    still tabs-settings settings
    # a refused value shakes its field: an invalid hex color in Appearance
    local scheme seed bad
    scheme=$(ask prefValue colorScheme)
    seed=$(ask prefValue seedColor)
    ui pref colorScheme '"seed"'
    ui pref seedColor '"#6750a4"'
    ui settings appearance
    settle 1.5
    x=
    for _ in $(seq 1 20); do
        read -r x y < <(ask settingsPoint "#6750a4" 0)
        [ -n "$x" ] && break
        sleep 0.3
    done
    if [ -z "$x" ]; then
        check "shake field shows" 0 "no Hex color field"
    else
        bad="hover $x $y settings; pointer c; sleep 0.3; wtype -M ctrl a -m ctrl; wtype zz; wtype -k Return"
        slow shake "$bad" ":" settings
        local typed
        read -r _ typed < <(ask settingsPoint zz 0)
        check "shake field refuses zz" "$(truth [ "${typed:-0}" = "$y" ] && [ "$(ask prefValue seedColor)" = '"#6750a4"' ])" "zz at y ${typed:--}, field at $y, seed $(ask prefValue seedColor)"
        snap shake-reduce "$bad" ":" settings
    fi
    ui pref colorScheme "$scheme"
    ui pref seedColor "$seed"
    hyprctl dispatch 'hl.dsp.window.close({window="title:Dux Music Settings"})' >/dev/null 2>&1 || ui settings ""
    go home
}

# settingsone NAME: exactly one of the rail's two Settings items shows
settingsone() {
    local button entry n=0
    button=$(ask rect railSettings)
    entry=$(ask rect railSettingsEntry)
    [ -n "$button" ] && n=$((n + 1))
    [ -n "$entry" ] && n=$((n + 1))
    check "$1 shows one Settings" "$(truth [ "$n" = 1 ])" "button '$button', entry '$entry'"
}
# gear: "X Y" of the middle of the Settings gear, the button's or the entry's icon
gear() {
    centre railSettings || centre railSettingsEntryIcon
}
# revealed NAME REST: while the rail moves, the first side label stands at its place at rest (x of REST) and the rail's
# edge cuts it; polls until the edge is over the label
revealed() {
    local lx lw rx rw dx dw before ok=0
    for _ in $(seq 1 30); do
        read -r lx _ lw _ _ < <(ask rect railDestinationsLabel)
        # the rail moves on between the reads, so the wider of its widths before and after counts
        read -r dx _ before _ _ < <(ask rect railDestinations)
        read -r rx _ rw _ _ < <(ask rect railDestinationsReveal)
        read -r dx _ dw _ _ < <(ask rect railDestinations)
        [ "${before:-0}" -gt "${dw:-0}" ] && dw=$before
        [ "${rw:-0}" -gt 0 ] && [ "$rw" -lt "${lw:-0}" ] && break
        sleep 0.05
    done
    [ "${lx:-x}" = "$2" ] && [ "${rw:-0}" -gt 0 ] && [ "$rw" -lt "${lw:-0}" ] && [ $((rx + rw)) -le $((dx + dw)) ] && ok=1
    check "$1 label revealed by the edge" "$ok" "label x ${lx:--} (at rest $2) width ${lw:--}, uncovered ${rw:--} to $((${rx:-0} + ${rw:-0})), rail edge $((${dx:-0} + ${dw:-0}))"
}

leg_rail() {
    local style x y menu now gear0 rest
    # a grid, so a column change shows
    go albums
    for style in rail auto; do
        ui navStyle $style
        settle 1
        menu=$(ask rect railMenu)
        gear0=$(gear)
        settingsone "rail-$style collapsed"
        read -r x y < <(centre railMenu)
        hover "$x" "$y"
        from "rail-$style-labels" main pointer c
        reflows "rail-$style-labels"
        check "rail-$style menu button stays" "$(truth [ "$(ask rect railMenu)" = "$menu" ])" "'$menu' collapsed, '$(ask rect railMenu)' expanded"
        settingsone "rail-$style expanded"
        check "rail-$style Settings gear stays" "$(truth [ "$(gear)" = "$gear0" ])" "'$gear0' collapsed, '$(gear)' expanded"
        from "rail-$style-back" main pointer c
        reflows "rail-$style-back"
        check "rail-$style menu button stays back" "$(truth [ "$(ask rect railMenu)" = "$menu" ])" "'$menu' before, '$(ask rect railMenu)' after"
    done
    ui navStyle rail
    park
    sleep 1
    # the labels' place at rest, then mid-motion both ways, where the pointer may also click the menu button again
    ui act railLabels ''
    calm
    read -r rest _ < <(ask rect railDestinationsLabel)
    ui act railLabels ''
    calm
    menu=$(ask rect railMenu)
    ui animationDuration 2000
    ui act railLabels ''
    revealed "rail expanding" "$rest"
    now=$(ask rect railMenu)
    check "rail menu button stays mid-motion" "$(truth [ "$now" = "$menu" ])" "'$menu' at rest, '$now' mid-motion"
    calm
    ui act railLabels ''
    revealed "rail collapsing" "$rest"
    ui animationDuration "$SPEED"
    calm
    slow rail "ui act railLabels ''" "ui act railLabels ''"
    snap rail-reduce "ui act railLabels ''" "ui act railLabels ''"
    # title bars off: the rail carries Search as an entry
    ui titleBars false
    settle 1
    slow rail-forced "ui act railLabels ''" "ui act railLabels ''"
    ui titleBars true
    settle 1
    # a narrow window: the rail opens over the page, which keeps its place and width
    hyprctl dispatch 'hl.dsp.window.resize({x=700,y=900})' >/dev/null
    settle 1
    now=$(ask rect pagePane)
    from rail-over main ui act railLabels ''
    read -r x _ _ <<<"$LAYOUTS"
    check "rail-over leaves the page alone" "$(truth [ "$x $(ask nav) $(ask rect pagePane)" = "0 rail - over $now" ])" "page width changed $x times, $(ask nav), '$now' before, '$(ask rect pagePane)' after"
    from rail-over-back main ui act railLabels ''
    slow rail-over "ui act railLabels ''" "ui act railLabels ''"
    snap rail-over-reduce "ui act railLabels ''" "ui act railLabels ''"
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    ui navStyle auto
    still rail
}

leg_floating() {
    ui playerLook floating
    go home
    timed floating-open expand true
    timed floating-close expand false
    slow floating "ui expand true" "ui expand false"
    snap floating-reduce "ui expand true" "ui expand false"
    still floating
    ui playerLook card
    settle 1
}

# shelf_paging NAME LAYOUT: Recently added in that layout alone on Home, paged with its arrows
shelf_paging() {
    ui surface home "{\"zones\":{\"shelves\":[{\"id\":\"added\",\"type\":\"recentlyAdded\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"$2\",\"size\":\"m\"}}]}}"
    settle 1.5
    go home
    local x y before after prev
    read -r x y < <(centre shelfNext)
    before=$(ask carouselX)
    hover "$x" "$y"
    from "$1-next" main pointer c
    after=$(ask carouselX)
    prev=$(ask rect shelfPrev | cut -d' ' -f5)
    check "$1 pages on" "$(truth [ "${after%.*}" -gt "${before%.*}" ])" "carousel x $before to $after"
    check "$1 can page back" "$(truth [ "$prev" = true ])" "previous enabled: $prev"
    read -r x y < <(centre shelfPrev)
    hover "$x" "$y"
    from "$1-prev" main pointer c
    read -r x y < <(centre shelfNext)
    hover "$x" "$y"
    slow "$1" "pointer c" "pointer c"
    snap "$1-reduce" "pointer c" "pointer c"
    still "$1"
}

leg_shelf() {
    shelf_paging shelf carousel
    # twelve albums fit the lead tile's two rows on a wide window: a narrower one makes it scroll
    hyprctl dispatch 'hl.dsp.window.resize({x=1000,y=900})' >/dev/null
    settle 1.5
    shelf_paging shelf-lead lead
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 1.5
    ui resetSurface home
}

# held ID X Y ACTED [WINDOW]: while held nothing at X Y is scaled (that blurs text at fractional display scales); a button
# morphs its corners, a row or tile draws its surface in, a FAB or navigation entry shows the state layer only. After
# the release ACTED succeeds once
held() {
    local scale inset radius rest_radius after
    hover "$2" "$3" "${5:-main}"
    read -r _ rest_radius < <(ask pressAt "$2" "$3" "${5:-main}")
    pointer d
    sleep 0.35
    cap "held-$1" "${5:-}"
    scale=$(ask scaleAt "$2" "$3" "${5:-main}")
    read -r inset radius < <(ask pressAt "$2" "$3" "${5:-main}")
    pointer u
    # the release springs back on a duration that follows the speed setting
    sleep "$(awk "BEGIN { print 0.6 * ($SPEED > 250 ? $SPEED : 250) / 250 }")"
    read -r after _ < <(ask pressAt "$2" "$3" "${5:-main}")
    check "press $1 keeps its scale" "$(python3 -I -c 'import sys; print(int(float(sys.argv[1]) > 0.999))' "$scale")" "scale $scale while held"
    if [ "$SPEED" = 0 ]; then
        # speed 0 turns the draw-in off
        check "press $1 stays put" "$(python3 -I -c 'import sys; print(int(float(sys.argv[1]) == 0))' "$inset")" "inset $inset while held"
    else
        case $1 in
        button | icon | dialog)
            check "press $1 morphs its corners" "$(python3 -I -c 'import sys; print(int(abs(float(sys.argv[1]) - float(sys.argv[2])) > 0.5))' "$radius" "$rest_radius")" "radius $radius held, $rest_radius at rest"
            ;;
        fab | rail | search)
            # a FAB or navigation entry keeps its shape; the state layer shows the press
            check "press $1 keeps its shape" "$(python3 -I -c 'import sys; print(int(float(sys.argv[1]) == 0))' "$inset")" "inset $inset while held"
            ;;
        *)
            check "press $1 draws in" "$(python3 -I -c 'import sys; print(int(float(sys.argv[1]) > 0.5))' "$inset")" "inset $inset while held"
            ;;
        esac
    fi
    check "press $1 springs back" "$(python3 -I -c 'import sys; print(int(float(sys.argv[1]) == 0))' "$after")" "inset $after after release"
    check "press $1 acts" "$(truth eval "$4")" "$4"
    park
    sleep 0.3
}

leg_press() {
    local x y w h
    ui open album "$album"
    settle 1.5
    read -r x y w h < <(named Play)
    held button "$((x + w / 2))" "$((y + h / 2))" '[ "$(status state)" = playing ]'
    pausenow
    read -r x y < <(ask pagePoint More)
    held icon "$x" "$y" 'ask props .highlightIndex opened | grep -q true'
    wtype -k Escape
    settle 0.5 150
    read -r x y < <(ask trackPoint)
    held row "$x" "$y" '[ "$(status title)" = "Feel Song 03" ]'
    pausenow
    tiles_home
    read -r x y w h < <(named "Feel 01, Single, Feel Artist")
    held tile "$((x + w / 2))" "$((y + h / 3))" 'case $(ask route) in album/*) true ;; *) false ;; esac'
    ui resetSurface home
    go home
    ui navStyle railLabels
    ui pinPage albums
    settle 1
    read -r x y w h < <(named Albums)
    held rail "$((x + w / 2))" "$((y + h / 2))" '[ "$(ask route)" = albums/ ]'
    ui titleBars false
    settle 1
    # with title bars off Search is one of the rail's entries
    read -r x y < <(ask namedUnder railSearchEntry Search)
    held search "$x" "$y" '[ "$(ask route)" = search/ ]'
    ui titleBars true
    ui navStyle auto
    settle 1
    ui act prompt Rename
    settle 1
    read -r x y w h < <(named Cancel)
    held dialog "$((x + w / 2))" "$((y + h / 2))" '[ "$(ask props .overlayOpen overlayOpen | grep -c true)" = 0 ]'
    go playlists
    read -r x y w h < <(named "New playlist")
    held fab "$((x + w / 2))" "$((y + h / 2))" 'ask props .overlayOpen overlayOpen | grep -q true'
    wtype -k Escape
    settle 0.5 150
    go stats
    settle 1
    local before during after scheme
    for scheme in dark light; do
        look "$scheme" bento
        ui pref statsDays 7
        settle 0.5 150
        read -r x y w h < <(named "30 days")
        before=$w
        hover "$((x + w / 2))" "$((y + h / 2))"
        pointer d
        sleep 0.35
        read -r _ _ during _ < <(named "30 days")
        cap "held-group-$scheme"
        pointer u
        settle 0.6 150
        check "press group stays put ($scheme)" "$(truth [ "${during:-0}" -eq "$before" ])" "segment $before px at rest, $during held"
        check "press group acts ($scheme)" "$(truth [ "$(ask prefValue statsDays)" = 30 ])" "range $(ask prefValue statsDays)"
        park
    done
    look dark bento
    # Space held on the focused segment leaves the group's widths alone, with the pointer away
    read -r x y w h < <(named "30 days")
    before=$w
    wtype -P space
    sleep 0.35
    read -r _ _ during _ < <(named "30 days")
    wtype -p space
    settle 0.6 150
    check "key press group stays put" "$(truth [ "${during:-0}" -eq "$before" ])" "segment $before px at rest, $during held ($(ask focusName) focused)"
    ui pref statsDays 7
    ui settings general
    settle 2
    local label="Keep running in the background" on
    on=$(ask toggleOn "$label")
    read -r x y < <(ask settingsPoint "$label" 0)
    held settings "$x" "$y" '[ "$(ask toggleOn "$label")" = "$((1 - on))" ]' settings
    ask press "$label" 0 >/dev/null
    hyprctl dispatch 'hl.dsp.window.close({window="title:Dux Music Settings"})' >/dev/null 2>&1
    go home
}

leg_idle() {
    local page
    for page in tracks stats home; do
        go $page
        still "idle-$page"
    done
    ui open album "$album"
    settle 1.5
    still idle-album
    go home
    for style in bento m3e; do
        look dark $style
        expand true
        for pane in lyrics queue; do
            ui act pane $pane
            settle 1
            still "idle-$style-$pane"
        done
        expand false
    done
    look dark bento
    ui settings general
    settle 2
    still idle-settings-general settings
    ui settings appearance
    settle 1.5
    still idle-settings-appearance settings
    hyprctl dispatch 'hl.dsp.window.close({window="title:Dux Music Settings"})' >/dev/null 2>&1
    ui playerLook floating
    settle 1
    still idle-floating
    ui playerLook card
    settle 1
}

# with the window on a hidden workspace and playback running, the skips meanwhile show at once on return
leg_hidden() {
    local ws n want
    fresh
    look dark bento
    expand true
    dp toggle >/dev/null
    sleep 1
    ws=$(hyprctl -j clients | python3 -I -c 'import json, sys; print(next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")["workspace"]["id"])')
    hyprctl dispatch 'hl.dsp.window.move({workspace="special:away"})' >/dev/null
    settle 0.5 150
    n=$(idleframes 1000)
    fact "hidden: $n frames in 1 s while playing on a hidden workspace"
    ui act next ""
    settle 1
    ui act next ""
    settle 2
    want=$(status title)
    hyprctl dispatch "hl.dsp.window.move({workspace=$ws, window=\"title:^(Dux Music)\$\"})" >/dev/null
    sleep 0.15
    check "hidden shows the current title at once" "$(python3 -I -c '
import json, sys
t, f = json.loads(sys.argv[1]), json.loads(sys.argv[2])
print(int(sys.argv[3] in t and all(x == 1 for x in f)))' "$(ask props TextSlide text)" "$(ask props TextSlide fade)" "$want")" "titles $(ask props TextSlide text), fades $(ask props TextSlide fade), wanted '$want'"
    check "hidden shows the current cover at once" "$(python3 -I -c '
import json, sys
s, src, h = (json.loads(a) for a in sys.argv[1:4])
now = [(a, b) for a, b, on in zip(s, src, h) if on]
print(int(bool(now) and all(a == b != "" for a, b in now)))' "$(ask props AlbumArt shown)" "$(ask props AlbumArt source)" "$(ask props AlbumArt handoff)")" "shown $(ask props AlbumArt shown | cut -c1-200)"
    pausenow
    still hidden
    expand false
}

# the bars on the playing row: they move while it plays and only while they can be seen
leg_bars() {
    local rest='[4, 12, 20, 12, 4]' h i moving bx by bw bh
    fresh
    ui open playlist "$playlist"
    settle 1
    # a sample every 120 ms; a bar that never changes, or all bars changing in step, is no motion worth the name
    sample() {
        local out=''
        for i in $(seq 1 12); do
            out="$out$(ask props DPlayingBars heights | python3 -I -c 'import json, sys; print(json.dumps(json.load(sys.stdin)[0]))')"$'\n'
            sleep 0.12
        done
        echo "$out"
    }
    check "bars rest while paused" "$(python3 -I -c 'import json, sys; v = json.loads(sys.argv[1]); print(int(len(v) == 1 and v[0] == json.loads(sys.argv[2])))' "$(ask props DPlayingBars heights)" "$rest")" "heights $(ask props DPlayingBars heights)"
    still bars-paused
    dp toggle >/dev/null
    sleep 1
    h=$(sample)
    check "bars move while playing" "$(python3 -I -c '
import json, sys
rows = [json.loads(l) for l in sys.argv[1].splitlines() if l]
cols = list(zip(*rows))
spread = [max(c) - min(c) for c in cols]
steps = [[b - a for a, b in zip(c, c[1:])] for c in cols]
inlock = all(all(abs(x - y) < 1e-6 for x, y in zip(steps[0], s)) for s in steps[1:])
print(int(all(s > 2 for s in spread[:]) and not inlock))' "$h")" "$(python3 -I -c '
import json, sys
rows = [json.loads(l) for l in sys.argv[1].splitlines() if l]
print("spread per bar", [round(max(c) - min(c), 1) for c in zip(*rows)])' "$h")"
    # stills of the bars at several phases, dark and light: out/bars-MODE.png, 4x, one phase per row
    local mode k box
    for mode in dark light; do
        look $mode bento
        read -r bx by bw bh _ < <(ask rect playingBars)
        for k in 1 2 3 4 5; do
            cap "bars-$mode-$k"
            magick "$W/out/bars-$mode-$k.png" -crop "$(awk -v s="${HEADLESS_SCALE:-1}" -v x="$bx" -v y="$by" -v w="$bw" -v h="$bh" 'BEGIN { printf "%dx%d+%d+%d", (w + 16) * s, (h + 16) * s, (x - 8) * s, (y - 8) * s }')" +repage -filter point -resize 400% "$W/out/bars-$mode-$k.crop.png"
            sleep 0.17
        done
        magick "$W/out/bars-$mode-"?.crop.png -append "$W/out/bars-$mode.png"
    done
    look dark bento
    check "bars are the only ones moving" "$(truth [ "$(ask props DPlayingBars moving)" = '[true]' ])" "moving $(ask props DPlayingBars moving)"
    fact "bars: $(idleframes 3000) frames in 3 s of playback with the bars"
    # on pause they settle to the resting shape, and the window then draws nothing
    dp toggle >/dev/null
    sleep 1
    check "bars settle to rest on pause" "$(truth [ "$(ask props DPlayingBars heights | tr -d ' ')" = "[$(tr -d ' ' <<<"$rest")]" ] )" "heights $(ask props DPlayingBars heights)"
    check "bars stop on pause" "$(truth [ "$(ask props DPlayingBars moving)" = '[false]' ])" "moving $(ask props DPlayingBars moving)"
    check "no timer runs on pause" "$(truth [ "$(ask props DPlayingBars ticking)" = '[false]' ])" "ticking $(ask props DPlayingBars ticking)"
    still bars-pause
    # reduce motion keeps the resting icon under playback
    dp toggle >/dev/null
    sleep 0.6
    ui reduceMotion true
    sleep 0.5
    moving=$(ask props DPlayingBars moving)
    check "bars rest under reduce motion" "$(truth [ "$moving" = '[false]' ] && [ "$(ask props DPlayingBars ticking)" = '[false]' ])" "moving $moving, ticking $(ask props DPlayingBars ticking), heights $(ask props DPlayingBars heights)"
    ui reduceMotion false
    sleep 0.5
    ui animationDuration 0
    sleep 0.5
    moving=$(ask props DPlayingBars moving)
    check "bars rest at animation speed none" "$(truth [ "$moving" = '[false]' ])" "moving $moving"
    ui animationDuration "$SPEED"
    sleep 0.5
    check "bars move again" "$(truth [ "$(ask props DPlayingBars moving)" = '[true]' ])" "moving $(ask props DPlayingBars moving)"
    # scrolled out of the list: a window too short for the rows, the playing row (the first) above the view but inside
    # the list's cache
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=480})' >/dev/null
    settle 1
    ui open playlist "$playlist"
    settle 1
    hover 600 300
    pointer w 2
    sleep 0.8
    check "bars move scrolled into view" "$(truth [ "$(ask props DPlayingBars moving)" = '[true]' ])" "moving $(ask props DPlayingBars moving) at offset $(ask offset)"
    pointer w 10
    sleep 0.8
    moving=$(ask props DPlayingBars moving)
    check "bars rest scrolled out of view" "$(truth [ "$moving" != '[true]' ])" "moving $moving at offset $(ask offset)"
    check "bars were scrolled away" "$(truth [ "$(ask offset | cut -d. -f1)" -gt 100 ])" "offset $(ask offset)"
    pointer w -20
    sleep 0.5
    pointer w 2
    sleep 0.8
    check "bars move scrolled back" "$(truth [ "$(ask props DPlayingBars moving)" = '[true]' ])" "moving $(ask props DPlayingBars moving)"
    # FEEL_COST=1: the window's redraws and CPU over 20 s with the bars in view and scrolled away, on the same page
    if [ -n "${FEEL_COST:-}" ]; then
        local pid c0 c1 round state
        pid=$(hyprctl -j clients | python3 -I -c 'import json, sys; print(next(c["pid"] for c in json.load(sys.stdin) if c["title"] == "Dux Music"))')
        for round in 1 2 3; do
            for state in away seen; do
                # each track lasts a minute and only the first is in the playlist
                fresh
                dp toggle >/dev/null
                pointer w -20
                sleep 0.5
                [ "$state" = seen ] && pointer w 2
                sleep 1.5
                c0=$(awk '{print $14 + $15}' "/proc/$pid/stat")
                ui idleStart main
                sleep 20
                fact "cost $state round $round: $(ask idleStop) frames, $(($(awk '{print $14 + $15}' "/proc/$pid/stat") - c0)) CPU ticks (1/$(getconf CLK_TCK) s) in 20 s, bars $(ask props DPlayingBars moving)"
            done
        done
    fi
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    pausenow
    settle 1
}

leg_speed() {
    fresh
    go home
    snap speed-pages "ui open album $album" "ui back" main "animationDuration 0"
    ui open album "$album"
    settle 1.5
    local x y
    read -r x y < <(ask trackPoint)
    hover "$x" "$y"
    snap speed-menu "pointer r" "wtype -k Escape; sleep 0.5" main "animationDuration 0"
    snap speed-trackchange "ui act next ''" ":" main "animationDuration 0"
    pausenow
    go home
}

legs="trackchange pages menu dialog queue tabs rail floating shelf press bars idle hidden speed"
for leg in $legs; do
    want "$leg" || continue
    start=$SECONDS
    "leg_$leg"
    fact "leg $leg took $((SECONDS - start)) s"
done
# a shell error (an empty coordinate in $((…))) aborts the loop above without a FAIL line
for leg in $legs; do
    want "$leg" || continue
    grep -q "^leg $leg took" "$W/out/facts.txt" || fail "leg $leg stopped before its end"
done

if grep -qiE 'binding loop' "$L"; then
    fail "binding loop in ui.log"
    grep -iE 'binding loop' "$L" | sort -u | cut -c1-200 | head -5 | tee -a "$W/out/facts.txt"
fi
fact "scenario took $SECONDS s"
[ "$failed" = 0 ]
