# headless-timeout: 300
# Files from an older version on a new build. The daemon and the window start on a settings.json with the retired
# playback keys and a ui-settings.json with the retired UI keys, a saved opacity of 80% and an old Now playing layout
# that seeds the old style, background and full view surfaces (migrated to Ambient mode). Fails when skipSilenceStart/End
# don't become skipSilence, a retired daemon key stays after the next write, a retired UI key is lost or warns, the
# saved opacity doesn't turn Opacity on, the old side start or a saved side dock opens anything but the bottom bar,
# the blurred background doesn't become Ambient mode, the window opens in the full view, the Undo toast doesn't
# show in the main window after Settings closed, or the retired Libraries navigation entry between two others
# shows or stays in the file after the next layout write.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
CFG="$XDG_CONFIG_HOME/dmusic"
STATE="$XDG_STATE_HOME/dmusic"
UI="$CFG/ui-settings.json"
DAEMON="$CFG/settings.json"
# jq FILE EXPR: a Python expression over the parsed JSON file as `d`
jq() { python3 -I -c 'import json, sys; d = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$1" "$2"; }
setting() { rpc settings.get '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["settings"][sys.argv[1]])' "$1"; }
window_gone() { ! ask route; }
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock 2>/dev/null)" ]; }
playing() { [ "$(rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["state"])')" = playing ]; }
file_has() { [ "$(jq "$1" "$2" 2>/dev/null)" = "$3" ]; }
queue_is() { [ "$(rpc queue.list '{}' | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["result"]["items"]))')" = "$1" ]; }
have() { [ -n "$(ask "$@")" ]; }
alpha() { local c; c=$(ask themeColor "$1"); [ ${#c} -eq 9 ] && echo "${c:1:2}" || echo ff; }
# the player shows as the bottom bar: the window has nowhere else to put it
win_height() { hyprctl -j clients | python3 -I -c 'import json, sys
print(next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")["size"][1])'; }
# a bar that ends in the window's lower half is the bottom bar
at_bottom() { read -r _ y _ h < <(ask barRect) && [ -n "$h" ] && [ "$h" -gt 0 ] && [ "$((2 * (y + h)))" -gt "$(win_height)" ] && echo bar; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}
S="Dux Music Settings"

# The window's first load must be through before the daemon or the window is stopped, or its requests end in warnings
# (the pages ask for the tracks once they draw, so the window must also have gone quiet).
loaded() {
    wait_until "the window's catalog to load" 30 ask_is true catalogLoaded
    settle 3 300
}
# Quits the daemon and window, and starts them again on whatever the config dirs hold.
start_again() {
    loaded
    dp quit >/dev/null 2>&1
    wait_until "the window to quit" 20 window_gone
    wait_until "the daemon to quit" 20 no_socket
    [ -n "${seed:-}" ] && "$seed"
    seed=
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_for_daemon
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 2
}
# restart_window: the window alone, the daemon keeps running
restart_window() {
    loaded
    qs kill -p "$W/tree" >/dev/null
    wait_until "the window to quit" 20 window_gone
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 2
}

seed_old_files() {
    mkdir -p "$CFG" "$STATE"
    rm -f "$STATE/ui-state.json"
    cat >"$DAEMON" <<'J'
{
  "skipSilenceStart": true,
  "skipSilenceEnd": false,
  "skipRules": {"minRating": 2, "genres": ["Podcast"]},
  "continueTracks": 20,
  "previousThreshold": 10,
  "playNextOrder": "reversed",
  "prefetchTracks": 3,
  "lyricsForDownloads": false,
  "similarTracks": "adventurous",
  "shuffleMode": "albums",
  "historyMonths": 3,
  "crossfade": {"enabled": true, "seconds": 4, "albumGapless": false},
  "futureSetting": "kept for a newer version"
}
J
    cat >"$UI" <<'J'
{
  "windowTransparency": 0.8,
  "headerSearch": "off",
  "fullViewTopBar": false,
  "undoToast": {"mode": "confirm"},
  "paletteStyle": "vibrant",
  "elevationEnabled": false,
  "blurEnabled": true,
  "radiusStrength": 80,
  "animationDuration": 400,
  "enableRippleEffects": false,
  "fontSource": "custom",
  "fontFamily": "Serif",
  "fontWeight": 700,
  "focusRingEnabled": false,
  "trackTileOpensAlbum": true,
  "letterIndex": false,
  "lyricsDisplay": {"textSize": "l", "alignment": "start", "backgroundVocals": false, "blurLines": true},
  "layout": {"version": 2, "nowPlaying": {"start": "side", "openPane": "queue", "paneTabs": false, "queueHeader": false, "style": "bento", "background": "blur"},
             "surfaces": {"fullBento": {"zones": {"cover": []}}},
             "navigation": [{"key": "page:home", "kind": "page", "target": "home", "label": ""},
                            {"key": "page:libraries", "kind": "page", "target": "libraries", "label": ""},
                            {"key": "page:albums", "kind": "page", "target": "albums", "label": ""}]}
}
J
}
seed=seed_old_files

# --- the daemon's old settings.json
start_again
dp play "$W/music" >/dev/null
wait_until "a playing track" 15 playing
expect "skip silence is on when skipSilenceStart was" "$(setting skipSilence)" True
expect "the old start key is still in the file before any write" "$(jq "$DAEMON" '"skipSilenceStart" in d')" True
rpc settings.set '{"speed":1}' >/dev/null
expect "a write keeps skipSilence" "$(jq "$DAEMON" 'd.get("skipSilence")')" True
retired=$(jq "$DAEMON" 'sorted(k for k in ["skipRules","previousThreshold","playNextOrder","continueTracks","skipSilenceStart","skipSilenceEnd","prefetchTracks","lyricsForDownloads","similarTracks","shuffleMode","historyMonths"] if k in d) + (["crossfade.albumGapless"] if "albumGapless" in d.get("crossfade", {}) else [])')
expect "the retired keys leave at the next write" "$retired" "[]"
expect "a key no version knows stays" "$(jq "$DAEMON" 'd.get("futureSetting")')" "kept for a newer version"
expect "the crossfade setting stays" "$(jq "$DAEMON" 'd["crossfade"]["seconds"]')" 4
for key in skipRules similarTracks shuffleMode historyMonths; do
    if rpc settings.set "{\"$key\":1}" | grep -q 'unknown setting'; then fact "ok   settings.set refuses the retired $key"; else fail "settings.set accepted $key"; fi
done
# the daemon alone restarts: skipSilence survives without the old keys
loaded
dp quit >/dev/null 2>&1
wait_until "the window to quit" 20 window_gone
dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_for_daemon
wait_until "the window" 30 ask route
expect "skip silence survives a restart" "$(setting skipSilence)" True
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2

# --- the window's old ui-settings.json
# the portal reports no color scheme in the sandbox
grep -E 'WARN|ERROR|TypeError|ReferenceError|Unable to assign|is not a function|Cannot' "$STATE/ui.log" | grep -v "the desktop portal didn't report a color scheme\|browse.artistImage no image" >"$W/out/startup-warnings.txt"
expect "the old UI settings load without a warning" "$(wc -l <"$W/out/startup-warnings.txt")" 0
[ -s "$W/out/startup-warnings.txt" ] && cat "$W/out/startup-warnings.txt" >>"$W/out/facts.txt"
expect "the old side start opens the bottom bar" "$(at_bottom)" bar
expect "the window doesn't start in the full view" "$(ask nowPlaying | tr -d '\n')" false
shot start-side
# the player was at the side and never got a look: with the side player gone and the bar untouched it gets Floating,
# written once with a mark
wait_until "the Floating look to be saved" 10 file_has "$UI" 'd["layout"]["nowPlaying"].get("playerLook")' floating
expect "the look migration leaves its mark" "$(jq "$UI" 'd["layout"].get("looksFormat")')" 3
expect "the blurred background becomes Ambient mode, the style and the full view's surface go" "$(jq "$UI" '[d["layout"]["nowPlaying"].get(k) for k in ("ambient", "style", "background")] + ["fullBento" in d["layout"].get("surfaces", {})]')" "[True, None, None, False]"
# --- the retired Libraries page between two navigation entries
nav_in_file() { jq "$UI" '[e["target"] for e in d["layout"]["navigation"]]'; }
expect "the old file holds the Libraries entry before any write" "$(nav_in_file)" "['home', 'libraries', 'albums']"
expect "the navigation shows the two others in order" "$(ask navEntries)" "page:home page:albums"
ui pageOptions tracks '{"lines":["format"]}'
wait_until "ui-settings.json to hold the layout write" 10 file_has "$UI" '"lists" in d["layout"]' True
expect "a layout write leaves the Libraries entry out" "$(nav_in_file)" "['home', 'albums']"
expect "a saved opacity of 80% turns Opacity on" "$(ask prefValue opacityEnabled)" true
expect "the window draws at the saved 80%" "$(alpha floatingWindowSurface)" cc
# --- the full view and the queue
expand true
expect "the full view keeps the top bar" "$([ -n "$(ask rect headerSearchField)" ] && echo bar)" bar
expect "the full view has no handle with title bars on" "$(ask rect windowHandle)" ""
ui act pane queue
settle 1.5
expect "the queue header shows" "$([ -n "$(ask rect queueMore)" ] && echo header)" header
expect "the queue panel shows" "$([ -n "$(ask rect fullQueue)" ] && echo panel)" panel
expect "the full view has Ambient mode on" "$(ask nowPlayingState | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["ambient"])')" True
shot full-queue
count=$(rpc queue.list '{}' | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["result"]["items"]))')
ui removeFromQueue 2
wait_until "the entry to leave the queue at once" 5 queue_is $((count - 1))
wait_until "the Undo toast" 5 have namedAll Undo
fact "ok   removing a queue entry shows the Undo toast"
settle 1
shot undo-toast
clicknamed Undo
wait_until "Undo to bring the entry back" 5 queue_is "$count"
expand false

ui settings appearance
settle 2
if [ -n "$(ask settingsPoint Background 0)" ] && [ -n "$(ask settingsPoint Foreground 0)" ]; then
    fact "ok   Opacity shows its Background and Foreground sliders"
else
    fail "Background or Foreground missing under a saved opacity of 80%"
fi
read -r x y w h < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == sys.argv[1])
print(*c["at"], *c["size"])' "$S")
grim -g "$x,$y ${w}x$h" "$W/out/settings-opacity.png"
# retired style rows are gone from the search
ui settingsFocusSearch
settle 0.5 150
for q in "Palette style" "Undo time" "Search in header"; do
    wtype -M ctrl -k a -m ctrl
    wtype "$q"
    settle 1.5
    expect "settings search for '$q' finds nothing" "$(ask settingsResults | grep -c .)" 0
done
wtype -k Escape
ui closeSettings
settle 1
expect "a closed Settings window leaves the notices to the main window" "$(ask settingsFocused | tr -d '\n')" false
ui removeFromQueue 2
wait_until "the entry to leave the queue after Settings" 5 queue_is $((count - 1))
wait_until "the Undo toast after Settings" 5 have namedAll Undo
fact "ok   the Undo toast shows in the main window after Settings closed"
clicknamed Undo
wait_until "Undo to bring the entry back after Settings" 5 queue_is "$count"

# --- header search follows the width
expect "wide: the header has the search field" "$([ -n "$(ask rect headerSearchField)" ] && echo field)" field
resize 700 900
expect "compact: Search is an entry" "$(ask navEntries | tr ' ' '\n' | grep -cx page:search)" 1
expect "compact: the header has no search field" "$(ask rect headerSearchField)" ""
shot compact
resize 1600 1000

# --- a saved side dock from an older version: the bottom bar shows, and the key stays in the file for that version
python3 -I - "$STATE/ui-state.json" <<'P'
import json, os, sys
d = json.load(open(sys.argv[1])) if os.path.exists(sys.argv[1]) else {}
d["dock"] = "side"
d["sideTab"] = "lyrics"
json.dump(d, open(sys.argv[1], "w"))
P
restart_window
expect "a saved side dock opens the bottom bar" "$(at_bottom)" bar
expect "a restart doesn't open the full view" "$(ask nowPlaying | tr -d '\n')" false
shot restart-bar
ui act pane queue
settle 1
ui act pane ""
wait_until "ui-state.json to be written" 10 file_has "$STATE/ui-state.json" 'd.get("panelView")' queue
expect "the old dock keys stay in ui-state.json" "$(jq "$STATE/ui-state.json" '[d.get("dock"), d.get("sideTab")]')" "['side', 'lyrics']"

# --- the retired UI keys round-trip: an unrelated write keeps them with their values
ui pref fontScale 1.1
wait_until "ui-settings.json to hold the write" 10 file_has "$UI" 'd.get("fontScale")' 1.1
ui pref fontScale 1
wait_until "ui-settings.json to hold the second write" 10 file_has "$UI" 'd.get("fontScale")' 1
kept=$(jq "$UI" '[k for k, v in {"headerSearch": "off", "fullViewTopBar": False, "undoToast": {"mode": "confirm"}, "paletteStyle": "vibrant", "elevationEnabled": False, "blurEnabled": True, "radiusStrength": 80, "animationDuration": 400, "enableRippleEffects": False, "fontSource": "custom", "fontFamily": "Serif", "fontWeight": 700, "focusRingEnabled": False, "trackTileOpensAlbum": True, "letterIndex": False}.items() if d.get(k) != v]')
expect "the retired UI keys keep their values after a write" "$kept" "[]"
expect "the retired lyrics display keys round-trip" "$(jq "$UI" 'd["lyricsDisplay"] == {"textSize": "l", "alignment": "start", "backgroundVocals": False, "blurLines": True}')" True
expect "the old Now playing layout round-trips" "$(jq "$UI" 'd["layout"]["nowPlaying"]["openPane"]')" queue
expect "the saved opacity stays" "$(jq "$UI" 'd["windowTransparency"]')" 0.8

# --- a start of "full" never opens the full view
python3 -I - "$UI" "$STATE/ui-state.json" <<'P'
import json, os, sys
ui, state = sys.argv[1:]
d = json.load(open(ui))
d["layout"]["nowPlaying"]["start"] = "full"
json.dump(d, open(ui, "w"))
os.remove(state)
P
restart_window
expect "an old start of full opens the bar" "$(at_bottom)" bar
expect "an old start of full doesn't open the full view" "$(ask nowPlaying | tr -d '\n')" false
shot start-full

# --- a layout with no look and the player at the bottom gets Floating, and keys it doesn't know stay
python3 -I - "$UI" "$STATE/ui-state.json" <<'P'
import json, os, sys
ui, state = sys.argv[1:]
d = json.load(open(ui))
del d["layout"]["looksFormat"]
del d["layout"]["nowPlaying"]["playerLook"]
d["layout"]["futureKey"] = {"kept": True}
json.dump(d, open(ui, "w"))
if os.path.exists(state):
    os.remove(state)
P
restart_window
wait_until "the Floating look to be saved" 10 file_has "$UI" 'd["layout"]["nowPlaying"].get("playerLook")' floating
expect "a player at the bottom gets Floating" "$(at_bottom)" bar
expect "a key the layout doesn't know stays" "$(jq "$UI" 'd["layout"].get("futureKey")')" "{'kept': True}"
shot start-floating

grep -hE 'TypeError|ReferenceError|Unable to assign|is not a function|WARN' "$STATE/ui.log" | grep -v "the desktop portal didn't report a color scheme\|browse.artistImage no image" >"$W/out/all-warnings.txt"
expect "the whole run logged no warning" "$(wc -l <"$W/out/all-warnings.txt")" 0
[ -s "$W/out/all-warnings.txt" ] && head -5 "$W/out/all-warnings.txt" >>"$W/out/facts.txt"
[ "$failed" = 0 ]
