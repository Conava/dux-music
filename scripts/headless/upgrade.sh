# headless-timeout: 300
# Files of an older version on a new build: what only the app can show. They load without a warning, the upgraded layout
# is written once with the keys and parts nobody touched, a second start leaves the file alone, the state file is written
# before the settings, and choices made afterwards survive a restart. The app also turns the old looks into Floating with
# Ambient mode, keeps a saved 80% opacity on, forgets the old Library tab, opens the full view on the saved pane and draws
# the saved side-by-side album page. What the upgrade makes of each old setting is checked on data in quickshell/tests
# (upgrade, navlayout, layouts).
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
UI="$XDG_CONFIG_HOME/dmusic/ui-settings.json"
STATE="$XDG_STATE_HOME/dmusic/ui-state.json"
# jq FILE EXPR: a Python expression over the parsed JSON file as `d`
jq() { python3 -I -c 'import json, sys; d = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$1" "$2"; }
file_has() { [ "$(jq "$1" "$2" 2>/dev/null)" = "$3" ]; }
window_gone() { ! ask route; }
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock 2>/dev/null)" ]; }
pref() { ask prefValue "$1" | tr -d '\n'; }
shows() { [ -n "$(ask rect "$1")" ] && echo yes || echo no; }
# alpha NAME: the alpha byte of a theme colour, ff when opaque
alpha() { local c; c=$(ask themeColor "$1"); [ ${#c} -eq 9 ] && echo "${c:1:2}" || echo ff; }
side_by_side() { [ "$(ask props AlbumPage sideBySide)" = "[true]" ]; }

# start_on SEED: quits the daemon and the window, lets SEED write the config files and starts both again
start_on() {
    wait_until "the window's catalog to load" 30 ask_is true catalogLoaded
    settle 3 300
    dp quit >/dev/null 2>&1
    wait_until "the window to quit" 20 window_gone
    wait_until "the daemon to quit" 20 no_socket
    "$1"
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_for_daemon
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    wait_until "the window's catalog to load" 30 ask_is true catalogLoaded
    settle 2
}
as_is() { :; }

old_files() {
    mkdir -p "$(dirname "$UI")" "$(dirname "$STATE")"
    cat >"$UI" <<'J'
{"navStyle": "railLabels", "headerSearch": "off", "someFutureKey": {"a": [1, 2]}, "windowTransparency": 0.8, "albumLayout": "sideBySide",
 "layout": {"version": 2, "futurePart": {"b": 1},
            "navigation": [{"key": "page:home", "kind": "page", "target": "home", "label": ""},
                           {"key": "page:libraries", "kind": "page", "target": "libraries", "label": ""},
                           {"key": "page:albums", "kind": "page", "target": "albums", "label": ""}],
            "nowPlaying": {"start": "side", "style": "bento", "background": "blur"}}}
J
    echo '{"dock": "side", "sideTab": "lyrics", "statsDays": 30, "lastPane": "lyrics", "libraryTab": "albums"}' >"$STATE"
    cp "$UI" "$W/out/old-ui.json"
}
marked() { wait_until "the upgraded layout in the file" 10 file_has "$UI" 'd["layout"].get("navigationFormat")' 2; }
kept() { jq "$UI" '[d.get("headerSearch"), d.get("someFutureKey"), d["layout"].get("futurePart"), d.get("windowTransparency")]'; }
warnings() { grep -E 'WARN|ERROR|TypeError|ReferenceError|Unable to assign' "$XDG_STATE_HOME/dmusic/ui.log" | grep -v "didn't report a color scheme\|browse.artistImage no image"; }

start_on old_files
marked
expect "the old files load without a warning" "$(warnings | head -3)" ""
expect "the old rail with labels is an expanded rail" "$(pref navStyle) $(pref railExpanded)" '"rail" true'
expect "keys and parts nobody touched are kept" "$(kept)" "['off', {'a': [1, 2]}, {'b': 1}, 0.8]"
expect "a saved side dock shows no full view" "$(ask nowPlaying | tr -d '\n')" false
expect "the rail's state is in the file" "$(jq "$STATE" 'd.get("autoRailLabels")')" True
expect "the state file is written first" "$(python3 -I -c 'import os, sys; print(os.stat(sys.argv[1]).st_mtime_ns <= os.stat(sys.argv[2]).st_mtime_ns)' "$STATE" "$UI")" True
shot upgraded
wait_until "the Floating look in the file" 10 file_has "$UI" 'd["layout"].get("looksFormat")' 3
expect "the old looks become Floating with Ambient mode" "$(jq "$UI" '[d["layout"]["nowPlaying"].get(k) for k in ("playerLook", "ambient", "style", "background")]')" "['floating', True, None, None]"
expect "a saved opacity of 80% turns Opacity on" "$(pref opacityEnabled) $(alpha floatingWindowSurface)" "true cc"
expect "the old Library tab is forgotten" "$(pref libraryTab)" '""'
expand true
expect "the full view opens on the remembered pane" "$(ask viewPane | tr -d '\n')" lyrics
expand false
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
wait_until "the album page side by side" 10 side_by_side
expect "an album's cover stands beside its tracks" "$(ask props AlbumPage sideBySide)" "[true]"
settle 2 500
cp "$UI" "$W/out/first-start.json"
start_on as_is
expect "a second start leaves the file alone" "$(cmp -s "$UI" "$W/out/first-start.json" && echo same)" same
ui pref navBarPosition '"top"'
ui pref navStyle '"bar"'
ui act libraryTab albums
wait_until "the picked tab in the file" 10 file_has "$STATE" 'd["libraryTab"]' albums
wait_until "the picked bar in the file" 10 file_has "$UI" '(d["navStyle"], d["navBarPosition"])' "('bar', 'top')"
start_on as_is
expect "a picked bar stays after a restart" "$(pref navStyle) $(pref navBarPosition)" '"bar" "top"'
expect "a picked tab is remembered" "$(pref libraryTab)" '"albums"'

[ "$failed" = 0 ]
