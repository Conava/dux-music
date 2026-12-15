# App search on a local and a server library: the top result, then the groups in section order with five entries at
# most and Settings last; a group's title opens all its matches and Back keeps the query; Enter in the field focuses
# the top result, the arrows move between lines and Up from the first goes back to the field, Enter on a track row
# plays it; a settings result opens the Settings window on its page with the row highlighted; with title bars off
# Search is a rail entry and locked in Settings, Pages; the Quit row of Settings, General is a settings result; the narrow
# window without a rail offers Settings at the foot of the empty Search page, and Quit ends the app. Real keys through
# wtype. Needs SERVER=1.
failed=0
fact() {
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
status() { rpc player.status '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin)["result"]; print(eval(sys.argv[1]))' "$1"; }
groups() { ask props .searchGroup searchGroup | tr -d '\n'; }
count() { ask countObjects "$1" | tr -d '\n'; }
focusName() { ask focusName | tr -d '\n'; }
inField() { case "$(ask focused)" in *TextField*) echo yes ;; *) echo "no: $(ask focused)" ;; esac; }
key() { wtype "$@"; settle 0.8 100; }
# the matches of every library for a query and kind, as the daemon answers them
matches() {
    local lib n=0 k
    for lib in $(rpc libraries.list '{}' | python3 -I -c 'import json, sys; print(*[l["id"] for l in json.load(sys.stdin)["result"]])'); do
        k=$(rpc browse.search "{\"library\":\"$lib\",\"query\":\"$1\",\"limit\":50}" | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin).get("result", {}).get(sys.argv[1]) or []))' "$2")
        n=$((n + k))
    done
    echo "$n"
}
# the field holds the text and every library answered for it
searched() { [ "$(ask searchText | tr -d '\n')" = "$1" ] && [ "$(ask props .searchDone searchDone)" = '[true]' ]; }
query() {
    ui focusSearch
    wtype -M ctrl -k a -m ctrl
    wtype "$1"
    wait_until "results for $1" 10 searched "$1"
    settle 1
}

# "top" first, "settings" last when it shows, the rest in the search page's default section order
inOrder() {
    python3 -I -c 'import json, sys
g = json.loads(sys.argv[1])
order = ["top", "tracks", "albums", "artists", "playlists", "catalog", "settings"]
print(g[:1] == ["top"] and [order.index(x) for x in g] == sorted(order.index(x) for x in g))' "$(groups)"
}
tiles() { ask props MediaTile kind | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))'; }
window_gone() { ! ask route; }
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dplayer*.sock 2>/dev/null)" ]; }
playing() { [ "$(status 'd["state"]')" = playing ] && [ "$(status 'd["track"]["title"]')" = "$1" ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2
go search

# a local match: the top result, then the groups, five entries at most, Settings last
query test
shot search-test
fact "test: top result, groups in section order, Settings last" "$(groups)" '["top","tracks","albums","artists","settings"]'
fact "test: the top result is the artist" "$(ask objectText searchTopTitle | tr -d '\n')" "Test Artist"
fact "test: five of the $(matches test tracks) tracks" "$(count searchTrackRow)" 5
[ "$(count searchSettingsRow)" -le 5 ] && settings=ok || settings="$(count searchSettingsRow) rows"
fact "test: five settings at most" "$settings" ok

# matches in both libraries: a group's title opens all its matches, Back comes back with the query
query server
shot search-server
fact "server: groups in section order" "$(inOrder)" True
fact "server: five of the $(matches server tracks) tracks" "$(count searchTrackRow)" 5
clicknamed "Albums, see all"
wait_until "the Albums group" 10 ask_is search/albums route
settle 1
shot search-server-albums
fact "the Albums group lists every match" "$(tiles)" "$(matches server albums)"
ui back
wait_until "the search page again" 10 ask_is search/ route
settle 1
fact "back keeps the query" "$(ask searchText | tr -d '\n')" server
fact "back shows the groups again" "$(inOrder)" True
clicknamed "Tracks, see all"
wait_until "the Tracks group" 10 ask_is search/tracks route
settle 1
fact "the Tracks group lists every match" "$(count searchTrackRow)" "$(matches server tracks)"
ui back
wait_until "the search page again" 10 ask_is search/ route
settle 1

# Enter in the field focuses the top result, Down the next line, Up from the first line goes back to the field
query test
key -k Return
n=$(focusName)
fact "enter in the field focuses the top result" "${n%%,*}" "Test Artist"
key -k Down
fact "down reaches the first track row" "$(focusName)" "Track 1, Test Artist"
key -k Up
n=$(focusName)
fact "up comes back to the top result" "${n%%,*}" "Test Artist"
key -k Up
fact "up from the first line goes back to the field" "$(inField)" yes
fact "the query stays" "$(ask searchText | tr -d '\n')" test
key -k Down
key -k Down
key -k Down
fact "down twice more reaches the second track row" "$(focusName)" "Track 2, Test Artist"
key -k Return
wait_until "Track 2 to play" 10 playing "Track 2"
fact "enter on a track row plays it" "$(status 'd["track"]["title"]')" "Track 2"
dp pause >/dev/null

# a settings result opens the Settings window on its page with the row highlighted
query pause
shot search-pause
read -r page title < <(ask appSearchSetting)
fact "pause: a settings result shows" "$([ -n "$title" ] && echo yes)" yes
clickrect searchSettingsRow
wait_until "the settings window on $page" 10 ask_is "$page" settingsPage
wait_until "the row $title highlighted" 10 ask_is "$title" settingsHighlight
calm settings 250 3 || true
shot search-pause-settings
fact "the settings result opens its page" "$(ask settingsPage | tr -d '\n')" "$page"
ui closeSettings
settle 1

# the Quit row at the foot of General is a settings result and opens General on it
query quit
shot search-quit
read -r page title < <(ask appSearchSetting)
fact "quit: the first settings result" "$page $title" "general Quit Dux Player"
clickrect searchSettingsRow
wait_until "the settings window on $page" 10 ask_is "$page" settingsPage
wait_until "the row $title highlighted" 10 ask_is "$title" settingsHighlight
calm settings 250 3 || true
shot search-quit-settings
ui closeSettings
settle 1

# title bars off: Search is a rail entry, and Settings, Pages shows it locked
ui titleBars false
settle 1.5
shot titlebars-off-search
fact "title bars off: Search is a rail entry" "$([ -n "$(ask namedUnder railDestinations Search)" ] && echo yes)" yes
ui settings pages
wait_until "Settings, Pages" 10 ask_is pages settingsPage
calm settings 250 3 || true
shot titlebars-off-pages
fact "title bars off: Pages shows Search locked" "$([ -n "$(ask settingsPoint "Shown while title bars are off" 0)" ] && echo yes)" yes
ui closeSettings
ui titleBars true
settle 1
fact "title bars on: the Search entry is gone again" "$(ask namedUnder railDestinations Search)" ""
# Settings has no other way in on a narrow window without a rail: the empty Search page offers it
clear_query() {
    ui focusSearch
    wtype -M ctrl -k a -m ctrl
    key -k BackSpace
    wait_until "the query to clear" 10 ask_is "" searchText
    settle 1
}
settings_link() { [ -n "$(ask rect searchSettingsLink)" ] && echo yes || echo no; }
go search
clear_query
fact "wide: the empty Search page has no Settings link" "$(settings_link)" no
hyprctl dispatch 'hl.dsp.window.resize({x=700,y=900})' >/dev/null
settle 2
fact "narrow: the empty Search page offers Settings" "$(settings_link)" yes
shot search-narrow-settings
clickrect searchSettingsLink
settle 2
fact "narrow: the Settings link opens the Settings window" "$(hyprctl clients -j | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))')" 2
ui closeSettings
settle 1
ui focusSearch
wtype z
settle 1
fact "narrow: typing hides the Settings link" "$(settings_link)" no
clear_query
ui titleBars false
settle 1.5
fact "narrow, title bars off: Settings is a bar entry, so no link" "$(settings_link)" no
ui titleBars true
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2

# Quit in Settings, General ends the window and the daemon
ui settings general
wait_until "Settings, General" 10 ask_is general settingsPage
fact "the Quit row shows in General" "$([ -n "$(ask settingsPoint "Quit Dux Player" 0)" ] && echo yes)" yes
fact "the Quit row is pressed" "$([ "$(ask press "Quit Dux Player" 0)" -gt 0 ] && echo yes)" yes
wait_until "the window to quit" 20 window_gone
wait_until "the daemon to quit" 20 no_socket
[ "$failed" = 0 ]
