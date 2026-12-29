# Helpers for scenarios. The window sits on a 2560x1440 output.
# DMUSIC_BACKEND=builtin make headless also starts a private sound server with the sinks headless_a, _b and _c.
# SERVER=1 make headless also adds the (Open)Subsonic library "Server" from a fake server (fakesubsonic.py) with two
#   artists, three albums, 21 tracks and the playlist "Server Mix"; its password sits in a fresh keyring on the private
#   bus. The session waits for its catalog sync. Needs gnome-keyring-daemon. Writing MS to "$W/server/delay" makes it
#   answer every call after MS milliseconds; deleting the file stops that. Creating "$W/server/empty" makes it list no
#   artists, albums, tracks or favorites; deleting the file ends that. Creating "$W/server/down" makes it hang up on every
#   call, streams too; deleting the file ends that. Creating "$W/server/gone" makes every stream the error of a song
#   without its file, "$W/server/unmounted" also an empty library (error 70 from getIndexes, playlists without songs).
# CAST=1 make headless puts a fake cast-helper (fakecast.py) with a Chromecast, a Sonos group, a Sonos speaker and two
#   DLNA devices in front of the app; "Attic radio" can't be connected to. No device answers while "$W/cast/none"
#   exists. "$W/cast/commands" holds what the app sent.
# YTM=1 make headless starts a fake YouTube Music (fakeytmusic.py) over https, with the audio of its 12 songs, and points
#   the daemon at it; no library is added, the scenario signs in through the dialog. It knows 3 artists, 4 albums (2
#   saved, one only in the catalog), one own playlist and writes (likes, playlist edits) into memory. Creating
#   "$W/ytm/refuse" makes it answer logged out (an expired session); deleting the file ends that.
#   Writing part of a browse id or continuation token to "$W/ytm/hold" leaves those browses without an answer until the
#   file is deleted.
#   Writing a row count to "$W/ytm/playlistpage" makes the Discover Mix of the "more" account answer that many rows a
#   page; deleting the file ends that. Writing a row count to "$W/ytm/ownpage" does the same for the own playlist
#   (Road Mix), which then holds eight songs; its continuation tokens hold "CONT:own_".
#   "$W/ytm/block" makes it refuse every stream with the bot check; deleting the file ends that.
#   Writing milliseconds (at most 10000) to "$W/ytm/slow" holds every stream lookup that long; deleting the file ends that.
#   Writing MS to "$W/ytm/slowmedia" makes every media response wait that long (10 s at most); deleting the file ends that.
#   Writing video ids (one per line) to "$W/ytm/aged" makes those answer with the age gate; deleting the file ends that.
#   Writing "SID HANDLE NAME" lines to "$W/ytm/accounts" signs in only those SIDs, each as its account.
#   Writing a value to "$W/ytm/rotate" makes the next signed-in reply set __Secure-3PSIDTS to it and refuses older values
#   from then on; ytstate 'd["session"]' says what was handed out and seen. Deleting the file ends that.
#   Creating "$W/ytm/more" before the library is added makes the account a bigger one: 13 more followed artists with a
#   new release, 10 more mixes and a Discover Mix of every song in pages of 10 (the three Home shelves hold more than a
#   row shows).
#   ytstate [EXPR]   the fake's /state (liked, librarySongs, albums, subscriptions, playlists, calls), or a Python
#                    expression on it as `d`: ytstate 'd["liked"]'
#   within NAME VALUE LIMIT   a limit on a time in ms; every timing check goes through it (see timing.sh)
#   settle [SECONDS] [MS]  the pause after an action: returns once the main window (and its menus) drew nothing for MS ms
#                    (250), after SECONDS (1.5, or SETTLE) at the latest. A window that draws every frame, like one with a
#                    playing track, waits the whole SECONDS: pause first when the scenario allows it
#   calm [WINDOW] [MS] [SECONDS]  the same for main or settings; fails after SECONDS (9) instead of giving up quietly
#   wait_until WHAT SECONDS CMD...  polls CMD until it succeeds; fails the run with WHAT when it doesn't in time.
#                    ask_is WANT NAME ARGS makes a condition of an ask: wait_until "the route" 10 ask_is albums/ route
#   HEADLESS_PROFILE=1  times every sleep, calm, ask/ui, dp and screenshot into out/profile.log and prints the totals
#   shot NAME        screenshot to out/NAME.png
#   go PAGE          show a page: home, albums, history, search, ...
#   expand true|false  open or close the full now playing view
#   ui karaoke true|false, ask karaokeState   open (over the open full view) or close the karaoke view, and what it shows as JSON
#   look MODE        theme: look dark
#   element TYPE CONTEXT  run a player element: element queue view
#   ui NAME ARGS     any function of the headless IPC target in run.sh: ui open album ID, ui settings PAGE, ui playerLook card,
#                    ui pageOptions tracks '{"lines":["format"]}', ui surface home '{"zones":{"shelves":[]}}',
#                    ui nowPlayingPatch '{"ambient":true}' sets any Now playing key (ask nowPlayingState reads them),
#                    ui pageEndInset 80 pads the page ends
#   dp ARGS          the dmusic CLI against this sandbox: dp play "$W/music", dp pause
#   rpc METHOD JSON  one daemon IPC call; prints the whole reply
#   pointer m X Y | c | r | d | u | D | U | s MS | w NOTCHES | h NOTCHES   through a real virtual pointer: move, click, right click,
#                    left press and release, right press and release, pause, wheel, sideways wheel. Lines of one write keep their
#                    timing: pointer "$(printf 'D\ns 30\nU')"
#   pointer b | f [MS [DX]]   hold the side button (back) or the extra button (forward) for MS, moving DX halfway
#   ask NAME ARGS    like ui, but prints the reply: ask route
#   pref NAME JSON   set an app setting (SettingsData[NAME]) from JSON: ui pref navBarPosition '"top"', ui pref navLabelMode '"labels"'
#   rect OBJECTNAME  ask rect NAME prints "X Y W H enabled" of the first visible item with that objectName, "" when none;
#                    ask rect and ask namedAll print points relative to the window's top-left corner, which click does not know:
#                    add winat's origin, or use wclick, clickrect and clicknamed
#   winat [TITLE]    "X Y": the top-left corner of the main window (or the window with that title)
#   wclick X Y [TITLE]  click at a point given relative to a window
#   clickrect NAME   click the middle of the item ask rect NAME finds; fails when none shows
#   clicknamed LABEL [N]  click the middle of the Nth (default 1st) item ask namedAll LABEL finds (accessible name or text); fails when none shows
#   clickunder NAME LABEL  click the item labelled LABEL inside the item with objectName NAME (a tab of the Library tabs)
#   ask covers       one line per visible cover: "KIND SHEETS STACK X Y W H TITLE" in window points (KIND: track, single, album, playlist)
#   ask tiles        one line per visible tile: "KIND X Y W H SURFACE_TOP INSET TITLE" in window points
#   ui suggestions JSON   shows those suggestions as if recs.home had answered with them
#   other ask helpers: navLit (the selected navigation entry), tint (the page tint), playingTiles, carouselX, topItem
#                    (the tile at the top of a page's list), heroRect (an album's cover and facts), dialTiles (Speed dial),
#                    prefValue NAME (an app setting as JSON)
#   themeColor NAME  ask themeColor primary prints Theme.primary as #rrggbb
#   objectText NAME, countObjects NAME   the text of the first visible item with that objectName, and how many there are
#   ask objectProp NAME PROP   a property of the first visible item with that objectName in the main window, as JSON ("" when none shows)
#   ask homeShelves, ask catalogSearch   the layout's Home shelves (a type, serviceShelf:ID for an online one, suggested:ID for one of the app's own suggestions) and whether search is set to show the catalog (1 or 0)
#   ask defaultSize   "WIDTH HEIGHT" the main window opens with on a fresh start
#   ask reveal NAME   scrolls the setup's body so the item with that objectName is in view (1 when found)
#   ask mainShown LABEL   how many visible items of the main window (and its dialogs) have that text, title or tooltip; shown does the same for the settings window
#   swatches         ask swatches prints "X Y W H chosen" per Base color swatch of the settings window (window coordinates)
#   settingsFocusSearch, settingsResults   focus the settings search field (then wtype the query); "page title" per result
#   click X Y        move and click, in output coordinates
#   frames NAME CMD  run CMD and write the ms between the main window's frames while its moving parts move to out/NAME.frames
#   rclick X Y       move and right click
#   ask timed ACTION ARG, then ask timedStop: the ms to the first frame and between frames while ACTION runs; besides
#                    go, open, back and expand: forward, next, prev, queueAdd N, queueRemove I, queueMove "FROM TO",
#                    pane lyrics|queue, libraryTab NAME, railLabels, prompt TITLE (run.sh lists them)
#   ui timedFrom main|settings  records like timed without acting: the scenario clicks or types, then ask timedStop;
#                    ask sinceFrame (ms since its last frame) and ask timedLayouts ("page view columns": how often each changed) go with it
#   ui act ACTION ARG  one of timed's newer actions, untimed: ui act next "", ui act pane queue
#   idleframes MS [settings]  the frames the main (or settings) window draws in the next MS ms; 0 when settled
#   ask props TYPE PROP  JSON array of PROP over the visible items (both windows and open menus) whose type name starts
#                    with TYPE, or with .NAME that have a property NAME; PROP* multiplies it along the parents:
#                    ask props TextSlide text, ask props .entry 'opacity*'
#   ask menuRows PROP  the same over the rows of the open menus: ask menuRows 'opacity*'
#   ask scaleAt X Y main|settings  the smallest scale an item at that window point is drawn with
#   dimmed A B       1 when the settings window's left edge is darker in out/B.png than in out/A.png: a dialog opened
#                    between the shots really draws its scrim, rather than only reporting itself open
# HEADLESS_PROFILE=1 times every sleep, UI call, daemon call and screenshot of the scenario into out/profile.log and
# prints where the run's seconds went at the end: per kind, and the scenario lines that cost the most.
if [ -n "${HEADLESS_PROFILE:-}" ]; then
    prof() {
        local kind=$1 start=${EPOCHREALTIME/./} rc i at="?"
        shift
        "$@"
        rc=$?
        for i in "${!BASH_SOURCE[@]}"; do
            [ "${BASH_SOURCE[$i]}" = "$SCENARIO" ] && { at=${BASH_LINENO[$((i - 1))]}; break; }
        done
        echo "$kind $((${EPOCHREALTIME/./} - start)) $at" >>"$W/out/profile.log"
        return $rc
    }
    sleep() { prof sleep command sleep "$@"; }
    grim() { prof shot command grim "$@"; }
    hyprctl() { prof hyprctl command hyprctl "$@"; }
    magick() { prof image command magick "$@"; }
    python3() { prof python command python3 "$@"; }
    profile_report() { # microseconds the scenario took
        [ -s "$W/out/profile.log" ] || return 0
        awk -v wall="$1" '
            { us[$1] += $2; n[$1]++; line[$3] += $2; kind[$3] = kind[$3] " " $1 }
            END {
                for (k in us) { sum += us[k]; printf "profile %-8s %7.1f s %6d calls\n", k, us[k] / 1e6, n[k] }
                printf "profile %-8s %7.1f s (everything else: shell work, waiting on pipes)\n", "other", (wall - sum) / 1e6
                for (l in line) printf "profile-line %d %.1f\n", l, line[l] / 1e6 | "sort -k3 -nr | head -12"
            }' "$W/out/profile.log"
    }
fi
dp() { ${HEADLESS_PROFILE:+prof dp} dmusic-dev "$@"; }
# wtype brings a keyboard with its own keymap, and the compositor hands the window its previous keymap back when wtype
# exits. Qt matches shortcuts by scancode against the keymap it holds when it gets to the key, so a key still queued
# behind a busy frame becomes another one (Alt+Left read as Alt+Esc). So each wtype's keyboard stays until the next
# wtype or the end of the run, and a call returns once wtype sleeps after its last key.
wtype() { ${HEADLESS_PROFILE:+prof keys} keys_type "$@"; }
keys_type() {
    local pid state wchan switches last= since=0 now
    keys_drop
    command wtype "$@" -s 600000 >/dev/null 2>>"$W/out/wtype.log" &
    pid=$!
    disown "$pid"
    echo "$pid" >"$W/keys.pid"
    # wtype also sleeps briefly between the characters of a text: done is asleep with no wakeup for 150 ms
    for _ in $(seq 1 1500); do
        read -r _ _ state _ 2>/dev/null <"/proc/$pid/stat" || state=Z
        [ "$state" = Z ] && { tail -3 "$W/out/wtype.log" >&2; return 1; }
        wchan=$(cat "/proc/$pid/wchan" 2>/dev/null)
        switches=$(grep -s '^voluntary_ctxt_switches' "/proc/$pid/status")
        now=$((${EPOCHREALTIME/./} / 1000))
        if [ "$state" = S ] && [ "$wchan" = hrtimer_nanosleep ] && [ "$switches" = "$last" ]; then
            [ $((now - since)) -ge 150 ] && return 0
        else
            last=$switches
            since=$now
        fi
        command sleep 0.01
    done
    echo "wtype $* did not finish its keys" >&2
    return 1
}
# ends the last wtype's keyboard
keys_drop() {
    local pid
    pid=$(cat "$W/keys.pid" 2>/dev/null) || return 0
    rm -f "$W/keys.pid"
    kill "$pid" 2>/dev/null
    for _ in $(seq 1 200); do
        [ -e "/proc/$pid" ] || return 0
        command sleep 0.01
    done
}
# The UI runtime through the dev build, like the window launcher starts it. Warn level keeps the runtime's "Loaded" line out of every call's stderr.
qs() { ${HEADLESS_PROFILE:+prof ipc} env DMUSIC_LOG_LEVEL=warn dmusic-dev qs "$@"; }

# save_ui_log: every window instance's log, oldest first, into out/ui.log. A scenario that restarts the window would
# otherwise keep only the last one's, and the run's error check would miss the earlier ones.
save_ui_log() {
    local f
    ls -tr "$XDG_RUNTIME_DIR"/quickshell/by-id/*/log.qslog 2>/dev/null | while read -r f; do
        qs log "$f"
    done >"$W/out/ui.log" 2>&1
}

# where the daemon puts its socket
socket_dir="$XDG_RUNTIME_DIR${FLATPAK_ID:+/app/$FLATPAK_ID}"

wait_for_daemon() {
    for _ in $(seq 1 60); do
        ls "$socket_dir"/dmusic*.sock >/dev/null 2>&1 && return 0
        sleep 0.5
    done
    return 1
}

rpc() {
    python3 -I - "$1" "$2" "$socket_dir" <<'P'
import glob, json, os, socket, sys
s = socket.socket(socket.AF_UNIX)
s.connect(sorted(glob.glob(sys.argv[3] + "/dmusic*.sock"))[-1])
f = s.makefile("rwb")
f.readline()
f.write(json.dumps({"id": 1, "method": sys.argv[1], "params": json.loads(sys.argv[2])}).encode() + b"\n")
f.flush()
print(f.readline().decode().strip())
P
}

# ms of a decimal number of seconds
ms_of() { awk -v s="$1" 'BEGIN { printf "%d", s * 1000 }'; }
now_ms() { NOW=$((${EPOCHREALTIME/./} / 1000)); }
# ask_is WANT NAME ARGS: the reply of ask NAME ARGS is WANT
ask_is() { [ "$(ask "${@:2}" | tr -d '\n')" = "$1" ]; }
# wait_until WHAT SECONDS CMD...: polls CMD every 50 ms and returns as soon as it succeeds. When it doesn't in time, the
# run fails with a message naming WHAT.
wait_until() {
    local what=$1 secs=$2 end
    shift 2
    now_ms
    end=$((NOW + $(ms_of "$secs")))
    until "$@" >/dev/null 2>&1; do
        now_ms
        if [ "$NOW" -ge "$end" ]; then
            echo "FAIL timed out after ${secs}s waiting for $what" | tee -a "$W/out/facts.txt" >&2
            exit 1
        fi
        command sleep 0.05
    done
}
# within NAME VALUE LIMIT: a timing check, VALUE and LIMIT in ms; an empty VALUE (nothing measured) misses. timing.sh
# reads these lines, so every limit on time goes through here. Returns 1 on a miss and sets failed.
within() {
    if [ -n "$2" ] && [ "$2" -le "$3" ]; then
        echo "ok   timing $1: $2 ms, limit $3" >>"$W/out/facts.txt"
        return 0
    fi
    echo "FAIL timing $1: ${2:-nothing measured} ms, over $3" | tee -a "$W/out/facts.txt"
    failed=1
    return 1
}
# quiet_ms WINDOW: ms since the window last presented a frame, -1 when it isn't there. Not through qs, so a profile
# counts a calm as one step.
quiet_ms() { env DMUSIC_LOG_LEVEL=warn dmusic-dev qs ipc -p "$W/tree" call headless quietMs "$1" 2>/dev/null; }
# calm [WINDOW] [MS] [SECONDS]: returns 0 once the window (main, or settings) presented no frame for MS ms (250) and the
# call is at least MS old, so the first frame of an action the window hasn't answered yet still counts; 1 when that
# doesn't happen within SECONDS (9).
calm_() {
    local win=${1:-main} ms=${2:-250} q start end nap
    now_ms
    start=$NOW
    end=$((NOW + $(ms_of "${3:-9}")))
    while :; do
        now_ms
        nap=$((start + ms - NOW))
        if [ "$nap" -le 0 ]; then
            q=$(quiet_ms "$win")
            [ "${q:--1}" -ge "$ms" ] && return 0
            now_ms
            [ "$NOW" -ge "$end" ] && return 1
            nap=$ms
            [ "${q:--1}" -ge 0 ] && nap=$((ms - q))
        fi
        [ "$nap" -lt 20 ] && nap=20
        [ "$nap" -gt 900 ] && nap=900
        printf -v nap '0.%03d' "$nap"
        command sleep "$nap"
    done
}
calm() { ${HEADLESS_PROFILE:+prof calm} calm_ "$@"; }
# settle [SECONDS] [MS]: the pause after an action that animates or loads: returns once the main window presented no
# frame for MS ms (250), after SECONDS (SETTLE, else 1.5) at the latest. A window that never rests, like one with a
# playing seekbar updating, costs the whole of SECONDS, the fixed wait this replaces.
settle() { calm main "${2:-250}" "${1:-${SETTLE:-1.5}}" || true; }
ask() { qs ipc -p "$W/tree" call headless "$@"; }
ui() { qs ipc -p "$W/tree" call headless "$@" >/dev/null; }
go() {
    ui go "$1"
    wait_until "the route $1/" 10 ask_is "$1/" route
    settle "" 200
}
expand() {
    ui expand "$1"
    wait_until "the full view to be $1" 10 ask_is "$1" nowPlaying
    settle "" 200
}
look() {
    ui look "$1"
    settle "" 200
}
element() { ui element "$1" "$2"; }
shot() { grim "$W/out/$1.png"; }
# logmark FILE prints a mark; logsince FILE MARK prints the lines added since it. The UI log rotates at 2 MiB, and
# after a rotation the earlier lines are in FILE.1.
logmark() { echo "$(stat -c %i "$1"):$(($(wc -l <"$1") + 1))"; }
logsince() {
    if [ "$(stat -c %i "$1")" = "${2%%:*}" ]; then
        tail -n "+${2#*:}" "$1"
    else
        tail -n "+${2#*:}" "$1.1"
        cat "$1"
    fi
}
# frames NAME CMD...: runs CMD, then records for 1.5 s the ms between frames, from the first to the last one in which the main window's moving parts moved, in out/NAME.frames
frames() {
    local name=$1
    shift
    qs ipc -p "$W/tree" call headless framesStart >/dev/null
    "$@"
    # 700 ms of quiet: a stall inside the motion is itself a gap to record, so the wait must outlast any stall worth failing on
    calm main 700 1.5
    qs ipc -p "$W/tree" call headless framesStop >"$W/out/$name.frames"
}

idleframes() {
    ui idleStart "${2:-main}"
    sleep "$(awk "BEGIN { print $1 / 1000 }")"
    ask idleStop
}

# winat [TITLE]: "X Y", the top-left corner of the window with that title (default the main window)
winat() {
    hyprctl -j clients | python3 -I -c 'import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == sys.argv[1])
print(*c["at"])' "${1:-Dux Music}"
}

pointer() {
    if [ ! -p "$W/ptr" ]; then
        mkfifo "$W/ptr"
        ptr <"$W/ptr" 2>"$W/out/ptr.log" &
        exec 9>"$W/ptr"
    fi
    # ptr spreads its fixed 2560x1440 extent over the output's logical size, which HEADLESS_SCALE changes
    : "${ptr_scale:=$(hyprctl -j monitors | python3 -I -c 'import json, sys
m = json.load(sys.stdin)[0]
print(2560 * m["scale"] / m["width"], 1440 * m["scale"] / m["height"])')}"
    if [ "$1" = m ] && [ "$ptr_scale" != "1.0 1.0" ]; then
        set -- m $(awk -v s="$ptr_scale" -v x="$2" -v y="$3" 'BEGIN { split(s, f, " "); printf "%d %d", x * f[1] + 0.5, y * f[2] + 0.5 }')
    fi
    echo "$*" >&9
}
click() { pointer m "$(($1 - 2))" "$2"; sleep 0.1; pointer m "$1" "$2"; sleep 0.3; pointer "${3:-c}"; }
rclick() { click "$1" "$2" r; }
# wclick X Y [TITLE]: click at a point relative to the window, the way ask rect, ask namedAll and ask settingsPoint report one
wclick() {
    local wx wy
    read -r wx wy < <(winat "${3:-}")
    click "$((wx + $1))" "$((wy + $2))"
}
clickrect() {
    local x y w h enabled
    read -r x y w h enabled < <(ask rect "$1")
    [ -n "$x" ] && wclick "$((x + w / 2))" "$((y + h / 2))"
}
clicknamed() {
    local x y w h
    read -r x y w h < <(ask namedAll "$1" | sed -n "${2:-1}p")
    [ -n "$x" ] && wclick "$((x + w / 2))" "$((y + h / 2))"
}
clickunder() {
    local x y
    read -r x y < <(ask namedUnder "$1" "$2")
    [ -n "$x" ] && wclick "$x" "$y"
}

dimmed() {
    hyprctl -j clients | python3 -I -c '
import json, sys
from PIL import Image
c = [c for c in json.load(sys.stdin) if c["title"] == "Dux Music Settings"][0]
(x, y), (w, h) = c["at"], c["size"]
box = (x + 8, y + h * 3 // 10, x + min(150, w // 6), y + h * 9 // 10)
mean = lambda f: sum(Image.open(f).convert("L").crop(box).getdata()) / ((box[2] - box[0]) * (box[3] - box[1]))
print(1 if mean(sys.argv[2]) < 0.75 * mean(sys.argv[1]) else 0)' "$W/out/$1.png" "$W/out/$2.png"
}

ytstate() {
    curl -s --noproxy "*" --max-time 10 --cacert "$W/ytm/cert.pem" "https://127.0.0.1:$(cat "$W/ytm/port")/state" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(json.dumps(d) if len(sys.argv) < 2 else eval(sys.argv[1]))' "$@"
}

# The sign-in window's fake browser (fakebrowser.py, YTM=1). signin_window: its profile, once it runs; fails without one.
signin_window() {
    local marker
    for marker in "$XDG_DATA_HOME"/dmusic/signin/profile-*/running; do
        [ -e "$marker" ] && echo "${marker%/running}" && return 0
    done
    return 1
}
# the sign-in profiles on disk
signin_profiles() { find "$XDG_DATA_HOME/dmusic/signin" -mindepth 1 -maxdepth 1 -type d 2>/dev/null | wc -l; }
# window_signin COOKIE_HEADER: someone signs in there; window_close: the window is closed
window_signin() {
    local dir
    dir=$(signin_window) || return 1
    printf '%s' "$1" >"$dir/signin.tmp" && mv "$dir/signin.tmp" "$dir/do-signin"
}
window_close() {
    local dir
    dir=$(signin_window) && touch "$dir/do-close"
}

# seed_plays < [[played at, track], ...]: counted plays in the daemon's history; [at, track, "album"] plays it from its album.
seed_plays() { python3 -I "$W/scripts/seedplays.py" "$XDG_DATA_HOME/dmusic/history.db"; }
