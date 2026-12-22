# headless-timeout: 300
# Navigation settings from an older version on a new build. Two old ui-settings.json files with their ui-state.json:
# one with the four list pages, History and Explore shown, a rail with labels and albums side by side, the other with
# Albums turned off, Genres and Statistics shown, the old bar and title bars off; then a start without a settings file.
# Fails when Library doesn't take the four pages' place (or takes it although one was turned off), History doesn't
# close Home, the style, the rail's state, the bar's position, the album page or the title bars come out wrong, a key of
# the old files is lost, a second start changes anything or a picked bar position or labels setting doesn't stay.
# The full view's Material style and blurred background become Ambient mode, and the migrated view opens.
# A file with the side panel's One panel loads without it and opens on the pane it was left with.
# Then the older version's style in an upgraded file, its Library tab without a settings file, and the order in which
# the two files are written.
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

# old_files NAVSTYLE TITLEBARS HIDDEN_PAGE: both files as the older version left them, with a key neither version knows
old_files() {
    mkdir -p "$(dirname "$UI")" "$(dirname "$STATE")"
    python3 -I - "$UI" "$STATE" "$@" <<'P'
import json, sys
ui, state, style, bars, hidden = sys.argv[1:]
entry = lambda t: {"key": "page:" + t, "kind": "page", "target": t, "label": "", "hidden": t == hidden}
pages = ["home", "playlists", "favorites", "tracks", "albums", "artists", "history", "explore"]
off = [dict(entry(t), hidden=True) for t in ["collection", "mostPlayed", "search"]] + [dict(entry(t), hidden=style != "bar") for t in ["genres", "stats"]]
shelves = [{"id": "added", "type": "recentlyAdded", "hidden": False, "placement": "auto", "options": {"layout": "list", "size": "s", "columns": "auto"}},
           {"id": "fromthefuture", "type": "weather", "hidden": False, "placement": "auto", "options": {"city": "Bonn"}},
           {"id": "favorites", "type": "favoriteAlbums", "hidden": True, "placement": "auto", "options": {"layout": "grid", "size": "m"}}]
json.dump({
    "navStyle": style, "windowTitleBars": bars == "true", "albumLayout": "sideBySide" if style == "railLabels" else "stacked",
    "pageHeader": "plain", "letterIndex": False, "someFutureKey": {"a": [1, 2]}, "headerSearch": "off",
    "layout": {"version": 2, "futurePart": {"b": 1}, "navigation": [entry(t) for t in pages] + off,
               "nowPlaying": {"style": "m3e", "background": "blur", "openPane": "queue"},
               "lists": {"defaults": {"album": {"lines": ["year"]}}, "overrides": {"albums": {"layout": "list"}}},
               "surfaces": {"home": {"zones": {"shelves": shelves}}, "side": {"zones": {"buttons": []}, "panesFollowBar": False},
                            "fullM3e": {"zones": {"cover": [], "title": []}, "centerTitle": True}}}}, open(ui, "w"))
json.dump({"lastPane": "lyrics", "sideTab": "queue", "dock": "bar", "statsDays": 30, "autoRailLabels": style == "bar", "libraryTab": "albums", "emptyShelves": {}}, open(state, "w"))
P
    cp "$UI" "$W/out/old-ui.json"
}
marked() { wait_until "the upgraded layout in the file" 10 file_has "$UI" 'd["layout"].get("navigationFormat")' 2; }
# what the file keeps of the old one: the top-level keys that are gone, then whether the parts nobody touched are equal
kept() {
    python3 -I - "$W/out/old-ui.json" "$UI" <<'P'
import json, sys
a, b = (json.load(open(f)) for f in sys.argv[1:])
gone = sorted(set(a) - set(b))
top = all(a[k] == b.get(k) for k in a if k not in ("navStyle", "layout"))
inner = all(a["layout"][k] == b["layout"].get(k) for k in ("version", "futurePart"))
# the player looks' upgrade adds the look, turns the blurred background into Ambient mode and drops the full view's style
old = {k: v for k, v in a["layout"]["nowPlaying"].items() if k not in ("style", "background")}
inner = inner and b["layout"]["nowPlaying"] == dict(old, playerLook="card", ambient=True) and b["layout"]["looksFormat"] == 3
lists = a["layout"]["lists"]["overrides"] == b["layout"]["lists"]["overrides"] and b["layout"]["lists"]["defaults"]["album"]["lines"] == ["year"]
home = a["layout"]["surfaces"]["home"]["zones"]["shelves"] == b["layout"]["surfaces"]["home"]["zones"]["shelves"][:3]
print(gone, top, inner, lists, home)
P
}
nav_in_file() { jq "$UI" '" ".join(e["target"] + ("-" if e.get("hidden") else "") for e in d["layout"]["navigation"])'; }

# --- the rail with labels and the four list pages
maintained() { old_files railLabels true none; }
check_maintained() { # WHEN
    expect "$1: Library stands for the four pages" "$(ask navEntries)" "page:home page:favorites page:collection"
    expect "$1: the file's entries" "$(nav_in_file)" "home favorites collection explore mostPlayed- search-"
    expect "$1: History closes Home" "$(ask homeShelves)" "recentlyAdded weather recentTracks"
    expect "$1: the style" "$(pref navStyle)" '"rail"'
    expect "$1: a bar would stand at the bottom, the labels are automatic" "$(pref navBarPosition) $(pref navLabelMode)" '"bottom" "auto"'
    expect "$1: the rail is expanded" "$(pref railExpanded) $(shows railMenu)" "true yes"
    expect "$1: no Library tab is remembered" "$(pref libraryTab)" '""'
    expect "$1: albums are side by side" "$(jq "$UI" 'd["layout"]["lists"]["defaults"]["album"].get("detailLayout")')" sideBySide
    expect "$1: the old file's keys and parts are kept" "$(kept)" "[] True True True True"
    expect "$1: the side player's and the full view's surfaces are gone, the others stay" "$(jq "$UI" '"side" not in d["layout"]["surfaces"] and "fullM3e" not in d["layout"]["surfaces"] and "home" in d["layout"]["surfaces"]')" True
    expect "$1: the full view's settings" "$(ask nowPlayingState | tr -d '\n')" '{"playerLook":"card","layout":"side","ambient":true,"controls":"card","seekbar":"slider","seekHandle":"bar","seekWavy":true}'
    expect "$1: the rest of the window state is kept" "$(jq "$STATE" '[d["lastPane"], d["sideTab"], d["dock"], d["statsDays"]]')" "['lyrics', 'queue', 'bar', 30]"
}
start_on maintained
marked
wait_until "the rail's state in the file" 10 file_has "$STATE" 'd["autoRailLabels"]' True
check_maintained "first start"
shot rail-expanded
expand true
# the generated tracks have no cover, so Ambient mode has nothing to blur; the view opens on the remembered lyrics
expect "the migrated full view opens on the remembered pane" "$(shows fullControls) $(ask viewPane | tr -d '\n')" "yes lyrics"
shot full-view-migrated
expand false
go collection
settle 1
expect "Library opens on Tracks" "$(ask objectProp pageTabs currentIndex)" 0
shot library
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
settle 1.5
expect "an album's cover stands beside its tracks" "$(ask props AlbumPage sideBySide)" "[true]"
shot album-side-by-side
cp "$UI" "$W/out/first-start.json"
start_on as_is
check_maintained "second start"
expect "a second start leaves the file alone" "$(cmp -s "$UI" "$W/out/first-start.json" && echo same)" same
# the rail's own state is remembered from here on
ui act railLabels ''
wait_until "the collapsed rail in the file" 10 file_has "$STATE" 'd["autoRailLabels"]' False
start_on as_is
expect "the rail stays collapsed after a restart" "$(pref railExpanded) $(pref navStyle)" 'false "rail"'

# --- the old bar without title bars, and Albums turned off
arranged() { old_files bar false albums; }
check_arranged() { # WHEN
    expect "$1: the four pages stay as they were" "$(nav_in_file)" "home playlists favorites tracks albums- artists explore collection- mostPlayed- search-"
    expect "$1: the window shows them" "$(ask navEntries)" "page:home page:playlists page:favorites page:tracks page:artists page:search"
    expect "$1: History, Genres and Statistics close Home" "$(ask homeShelves)" "recentlyAdded weather recentTracks genreChips statistics"
    expect "$1: the bar stays a bar, at the top" "$(pref navStyle) $(pref navBarPosition) $(shows railMenu)" '"bar" "top" no'
    expect "$1: its position is in the file" "$(jq "$UI" 'd["navBarPosition"]')" top
    expect "$1: the top bar keeps the title bar, the stored choice stays" "$(shows windowHeader) $(jq "$UI" 'd["windowTitleBars"]')" "yes False"
    expect "$1: the remembered rail state stays" "$(pref railExpanded)" true
    expect "$1: albums stay stacked" "$(jq "$UI" 'd["layout"]["lists"]["defaults"]["album"].get("detailLayout")')" None
    expect "$1: the old file's keys and parts are kept" "$(kept)" "[] True True True True"
}
start_on arranged
marked
check_arranged "first start"
shot top-bar
start_on as_is
check_arranged "second start"
# the position and the labels are the user's from here on
ui pref navBarPosition '"bottom"'
ui pref navLabelMode '"icons"'
wait_until "the picked position in the file" 10 file_has "$UI" '(d["navBarPosition"], d["navLabelMode"])' "('bottom', 'icons')"
start_on as_is
expect "a picked position and labels stay after a restart" "$(pref navStyle) $(pref navBarPosition) $(pref navLabelMode)" '"bar" "bottom" "icons"'
expect "a bar at the bottom needs no title bar" "$(shows windowHeader)" no

# --- the older version ran again on the upgraded files: its style counts, its state file has no mark
downgraded() {
    python3 -I - "$UI" "$STATE" <<'P'
import json, sys
ui, state = sys.argv[1:]
d = json.load(open(ui))
d["navStyle"] = "railLabels"
json.dump(d, open(ui, "w"))
s = json.load(open(state))
del s["navigationFormat"]
s["autoRailLabels"] = False
json.dump(s, open(state, "w"))
P
}
before=$(nav_in_file)
start_on downgraded
wait_until "the style in the file" 10 file_has "$UI" 'd["navStyle"]' rail
expect "a rail with labels set by the older version is expanded" "$(pref navStyle) $(pref railExpanded)" '"rail" true'
expect "its entries aren't upgraded again" "$(nav_in_file)" "$before"

# --- no settings file, but a state file from the older version: the defaults, and its Library tab is cleared once
state_only() {
    rm -f "$UI"
    echo '{"libraryTab": "albums", "statsDays": 30}' >"$STATE"
}
start_on state_only
expect "a fresh start has the default entries" "$(ask navEntries)" "page:home page:favorites page:playlists page:collection"
expect "a fresh start is Automatic with a narrow rail" "$(pref navStyle) $(pref railExpanded)" '"auto" false'
expect "a fresh start has automatic labels and its bar at the bottom" "$(pref navBarPosition) $(pref navLabelMode)" '"bottom" "auto"'
expect "an old tab is forgotten, the rest of the state isn't" "$(pref libraryTab) $(pref statsDays)" '"" 30'
ui act libraryTab albums
wait_until "the picked tab in the file" 10 file_has "$STATE" 'd["libraryTab"]' albums
start_on as_is
expect "a picked tab is remembered" "$(pref libraryTab)" '"albums"'

# --- the old labels switch: on becomes Labels, and the key it leaves behind never undoes a later choice
old_labels() { echo '{"navLabels": true}' >"$UI"; }
start_on old_labels
expect "an old file with labels on has Labels" "$(pref navLabelMode)" '"labels"'
ui pref navLabelMode '"icons"'
wait_until "the choice in the file" 10 file_has "$UI" 'd["navLabelMode"]' icons
start_on as_is
expect "the old key doesn't undo a later choice after a restart" "$(pref navLabelMode)" '"icons"'
ui pref navLabelMode '"auto"'
wait_until "the choice in the file" 10 file_has "$UI" 'd["navLabelMode"]' auto
start_on as_is
expect "Automatic stays too" "$(pref navLabelMode)" '"auto"'

# --- the header's lyrics and queue toggle opens the view the panel last showed, also after a restart
expect "nothing chosen yet: the queue opens" "$(pref panelView)" '""'
clickrect headerPanel
wait_until "the panel to open" 10 ask_is queue panel
ui act pane lyrics
wait_until "the lyrics in the state file" 10 file_has "$STATE" 'd["panelView"]' lyrics
clickrect headerPanel
wait_until "the toggle to close the panel" 10 ask_is "" panel
start_on as_is
expect "the panel stays closed after a restart" "$(ask panel | tr -d '\n')" ""
expect "the remembered view is kept" "$(pref panelView)" '"lyrics"'
clickrect headerPanel
wait_until "the toggle to open the lyrics again" 10 ask_is lyrics panel
clickrect headerPanel
wait_until "the toggle to close it" 10 ask_is "" panel

# --- the side panel's retired choice: a file with One panel loads without it, keeps the rest and opens on its last pane
one_panel() {
    echo '{"layout": {"version": 2, "looksFormat": 3, "navigationFormat": 2, "nowPlaying": {"playerLook": "card", "layout": "side", "sidePanes": "tabs", "seekbar": "bar", "seekWavy": false}}}' >"$UI"
    echo '{"lastPane": "queue"}' >"$STATE"
}
start_on one_panel
expect "a file with One panel keeps its other settings" "$(ask nowPlayingState | tr -d '\n')" '{"playerLook":"card","layout":"side","ambient":false,"controls":"card","seekbar":"bar","seekHandle":"bar","seekWavy":false}'
dp play "$W/music" >/dev/null
settle 2
dp pause >/dev/null
expand true
expect "the pane open last under One panel opens in its own" "$(ask viewPanes | tr -d '\n') $(shows fullLyrics) $(shows fullQueue)" "queue no yes"
shot full-view-one-panel
expand false

# --- the state is on disk before the settings that go with it
ui navStyle railLabels
marked
wait_until "the rail's state in the file" 10 file_has "$STATE" 'd["autoRailLabels"]' True
expect "the state file is written first" "$(python3 -I -c 'import os, sys; print(os.stat(sys.argv[1]).st_mtime_ns <= os.stat(sys.argv[2]).st_mtime_ns)' "$STATE" "$UI")" True
expect "a first write stores no navigation" "$(jq "$UI" '"navigation" in d["layout"]')" False
first=$(stat -c %i:%y "$UI")
start_on as_is
sleep 1
expect "the next start doesn't write the settings again" "$(stat -c %i:%y "$UI")" "$first"

[ "$failed" = 0 ]
