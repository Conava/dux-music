# headless-nolib
# headless-timeout: 480
# headless-online-notice
# The first-run setup from a window with no library, against the real daemon, a generated music folder and the fake
# YouTube Music: with a Dux Shell detected, Style and Title bars on Appearance; no app, Next disabled and keys that do
# nothing; a music folder; YouTube Music signed in with the clipboard, removed and added again; the step titles; the
# Privacy step's choices, confirmed at the daemon by going on; the
# Interface step's defaults (navigation Home, Library, Favorites, Playlists, the service's library, the rest off; Home's shelves
# in the setup's order, the app's own suggestions among them), the miniature left of the lists (stacked above them on a narrow window), the player look
# and the miniature's bar, every page on at once, the Pages list's switches, remove buttons and the Add entry sheet,
# the shelf list's remove buttons and the Add shelf sheet, reordering by Ctrl+Down and by dragging a handle, the
# miniature following all of it; Appearance, Dependencies and Playback (Pause on disconnect reaching the daemon)
# against the daemon's answers; the stepper; Finish into the welcome page (Start playing under the heading, the
# shuffled library queued and paused, Home complete on the first reading); no setup after a restart; the setup again
# once every library is gone, YouTube Music added without an account there, ending in Open advanced settings; every
# step fitting the window's default size without a scroll bar while the Interface lists scroll under a fixed title
# and miniature; no QML warning and no cookie in any log. Needs YTM=1; run it with both backends
# Last, Restore backup on the first step: the narrow window and both themes, the file, the dialog and the restored app.
# (DMUSIC_BACKEND=builtin). With YouTube Music as the only library the welcome covers show its art, signed out the tiles still draw, with plates where no cover came.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
# jsonq EXPR: evaluates a Python expression on the JSON reply's `result` read from stdin, as `d`
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
yes_no() { "$@" && echo yes || echo no; }
# SAPISID's value is the fake's secret, too common a word to search the logs for; SID carries one that is
sid="sidcanary$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
cookie="SAPISID=headless; SID=$sid"
shell_file="$XDG_CONFIG_HOME/dms/settings.json"
# the music folder the Add source dialog starts with: the XDG one, as a localized system has it
printf 'XDG_MUSIC_DIR="%s"\n' "$W/music" >"$XDG_CONFIG_HOME/user-dirs.dirs"

# --- helpers ---
# conditions for wait_until: the output of CMD is WANT, isn't, is at least, is empty or is not
is() { [ "$("${@:2}" | tr -d '\n')" = "$1" ]; }
isnt() { [ "$("${@:2}" | tr -d '\n')" != "$1" ]; }
atleast() { [ "$("${@:2}" | tr -d '\n')" -ge "$1" ]; }
has() { [ -n "$("$@")" ]; }
gone() { [ -z "$("$@")" ]; }
shown() { [ -n "$(ask rect "$1")" ]; }
# the fifth field of ask rect: whether the item is enabled
enabled() { ask rect "$1" | awk '{print $5}'; }
prop() { ask objectProp "$1" "$2"; }
objectText() { ask objectText "$1" | tr -d '\n'; }
# a list row's switch is its eye (switchedOn), the card's own row has `checked`
checked() { prop "$1" checked; }
lists_end() { ui scrollList interfaceLists $(($(prop interfaceLists contentHeight | cut -d. -f1) - $(prop interfaceLists height | cut -d. -f1))); }
replay_gain() { rpc settings.get '{}' | jsonq 'd["settings"]["replayGainMode"]'; }
crossfade_on() { rpc settings.get '{}' | jsonq 'd["settings"]["crossfade"]["enabled"]'; }
client_count() { hyprctl -j clients | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))'; }
main_has() { [ "$(ask mainShown "$1")" -ge 1 ]; }
pref() { ask prefValue "$1" | tr -d '\n'; }
route() { ask route | tr -d '\n'; }
status() { rpc player.status '{}' | jsonq "$1"; }
queue_length() { rpc queue.list '{}' | jsonq 'len(d["items"])'; }
# the shelves' type, state and item count, one line each, without the items themselves
home_shape() { ask shelves | cut -d' ' -f1-3; }
libraries() { rpc libraries.list '{}' | jsonq "$1"; }
ytm_library() { libraries '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
local_library() { libraries '([l["id"] for l in d if l["kind"] == "local"] or [""])[0]'; }
library_count() { libraries 'len(d)'; }
# a dark surface has a low red channel
dark_surface() { local c; c=$(ask themeColor surface | tr -d '\n'); [ $((16#${c:1:2})) -lt 128 ] && echo yes || echo no; }
# the window at the size a fresh start gives it, where the setup has to fit
size_window() {
    local w h
    read -r w h < <(ask defaultSize)
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$w,y=$h})" >/dev/null
}
# fits: "fits", or by how many pixels the setup's body content outgrows the body
fits() {
    awk -v c="$(prop setupBody contentHeight)" -v h="$(prop setupBody height)" 'BEGIN { print (c <= h + 1 ? "fits" : "overflows by " c - h) }'
}
# hover NAME: the pointer on the middle of the item
hover() {
    local x y w h wx wy
    read -r x y w h _ < <(ask rect "$1")
    read -r wx wy < <(winat)
    pointer m "$((wx + x + w / 2 - 2))" "$((wy + y + h / 2))"
    sleep 0.1
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
}
# resize_window WIDTH HEIGHT: the floating window at that size
resize_window() { hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null; }
# restart_window: the window alone; the daemon and its libraries stay
restart_window() {
    qs kill -p "$W/tree" >/dev/null
    sleep 2
    dp show -c "$W/tree" >/dev/null
    wait_until "the window to answer" 30 ask route
    size_window
    settle 2
}
step_is() { ask_is "$1" objectProp setupView shown; }
# next_to N: presses Next until the step shows
next_to() {
    while [ "$(prop setupView step | tr -d '\n')" -lt "$1" ]; do
        wait_until "Next enabled" 20 is true enabled setupNext
        clickrect setupNext
        settle 0.6
    done
    wait_until "step $1" 10 step_is "$1"
    settle 1
    footer_check "step $1"
}
# footer_check NAME: the footer's round buttons are square and the footer sits at the same y on every step
footer_check() {
    local y w h
    read -r _ _ w h _ < <(ask rect setupNext)
    fact "$1: Next is round" "$([ "$w" = "$h" ] && echo yes || echo "no ${w}x$h")" yes
    y=$(ask rect setupNext | awk '{print $2}')
    if [ -z "${footer_y:-}" ]; then
        footer_y=$y
    fi
    fact "$1: the footer's y" "$y" "$footer_y"
    fact "$1: Back is level with Next" "$(ask rect setupBack | awk '{print $2}')" "$y"
}
library_row() { [ -n "$(ask rect "libraryRow-$1")" ]; }
scanned() { [ "$(libraries '[l for l in d if l["id"] == "'"$1"'"][0].get("scanning", False)')" = False ]; }
# browse_offset: yes when Browse's vertical center is within 1 px of the field outline's center
browse_offset() {
    local field top box browse
    field=$(ask rect folderField)
    browse=$(ask rect browseFolder)
    top=$(prop folderField containerTop)
    box=$(prop folderField containerHeight)
    awk -v f="$field" -v b="$browse" -v t="$top" -v h="$box" 'BEGIN {
        split(f, fa, " "); split(b, ba, " ")
        d = (ba[2] + ba[4] / 2) - (fa[2] + t + h / 2)
        print (d < 1 && d > -1) ? "yes" : "no " d
    }'
}
# add_folder: Music folder card, the music folder the dialog starts with, then one click on Add
add_folder() {
    local count
    count=$(library_count)
    clickrect kindCard-local
    wait_until "the folder step" 10 main_has "Browse…"
    wait_until "the music folder in the path field" 10 main_has "$W/music"
    settle 0.5
    fact "Browse is centered on the field's outline" "$(browse_offset)" yes
    fact "nothing is added before Add" "$(library_count)" "$count"
    fact "the folder isn't listed before Add" "$(ask mainShown "Folders in this source" | tr -d '\n')" 0
    shot folder-prefilled
    clicknamed Add
}
# sign_in_ytm: YouTube Music with the cookie on the clipboard, then Add
sign_in_ytm() {
    wl-copy "$cookie"
    clickrect kindCard-ytmusic
    wait_until "the paste option" 10 main_has "Paste cookies"
    settle 0.5
    clicknamed "Paste cookies"
    wait_until "Signed in as Headless" 30 main_has "Signed in as Headless, headless@example.com"
    clicknamed Add
    wait_until "the library to be added" 30 has ytm_library
    wait_until "the dialog to close" 15 is 0 ask mainShown "Signed in as Headless, headless@example.com"
}
nav_pair() { ask navEntries | cut -d' ' -f1-2; }
shelf_head() { ask homeShelves | cut -d' ' -f1-3; }
ask_focus() { ask objectProp "$1" activeFocus; }
# drag_row FROM TO: holds FROM's handle with the real pointer and drops it onto TO's place, one step per 60 ms
drag_row() {
    local hx hy x y w h ty step
    read -r hx hy < <(ask handleUnder "$1")
    read -r x y w h _ < <(ask rect "$1")
    read -r _ ty _ < <(ask rect "$2")
    local wx wy
    read -r wx wy < <(winat)
    pointer m "$((wx + hx - 3))" "$((wy + hy))"
    sleep 0.2
    pointer m "$((wx + hx))" "$((wy + hy))"
    sleep 0.3
    pointer d
    sleep 0.2
    for step in 1 2 3 4 5 6; do
        pointer m "$((wx + hx))" "$((wy + hy + (ty - y) * step / 6))"
        sleep 0.06
    done
    sleep 0.4
    pointer u
    settle 1
}
# remove_row NAME: the row's x, then the row is gone
remove_row() {
    ask reveal "$1" >/dev/null
    settle 0.5 150
    clickunder "$1" "Remove $(prop "$1" title | tr -d '"\n')"
    wait_until "$1 to go" 5 gone ask rect "$1"
    settle 0.4
}
pick_main() { [ "$(ask pickMain "$1")" = true ]; }
has_shown_nav() { ask shownEntries | tr ' ' '\n' | grep -q "^$1"; }
noticed() { ask notices | grep -qxF "$1"; }
has_nav() { ask navEntries | tr ' ' '\n' | grep -qx "$1"; }
has_shelf() { ask homeShelves | tr ' ' '\n' | grep -qx "$1"; }
# switchable NAME: whether the card's own row can be used
switchable() { enabled "$1"; }
# toggle NAME: clicks the card's own row and waits for it to flip
toggle() {
    local was
    was=$(checked "$1" | tr -d '\n')
    ask reveal "$1" >/dev/null
    settle 0.5 150
    clickrect "$1"
    wait_until "$1 to flip" 5 isnt "$was" checked "$1"
    settle 0.4
}
# add_entry LABEL: Add entry, then the sheet's row with that label
add_entry() {
    ask reveal addEntry >/dev/null
    settle 0.5 150
    clickrect addEntry
    settle 1.5
    wait_until "$1 in the entry sheet" 10 pick_main "$1"
    settle 1
}

size_window
settle 2

# 1. a detected Dux Shell: Style on Appearance
mkdir -p "$(dirname "$shell_file")"
# a translucent window, as the shell's popup transparency makes it
echo '{"popupTransparency":0.7,"foregroundLayerTransparency":0.6}' >"$shell_file"
restart_window
wait_until "the setup" 30 has ask rect setupView
# the later steps need a library; adding one now doesn't close a setup that is already open
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Shell leg\",\"folders\":[\"$W/music\"]}" >/dev/null
wait_until "Next enabled" 20 is true enabled setupNext
seen() { rpc services.seen '{}' | jsonq 'd["seen"]'; }
next_to 1
fact "nothing is confirmed while Privacy shows" "$(seen)" False
next_to 2
wait_until "the answer at the daemon" 10 is True seen
settle 1
shot pages-shell
fact "without its library Explore has no row" "$(ask rect page-explore)" ""
fade_h=$(ask rect interfaceLists | awk '{print $4}')
echo '{"popupTransparency":0.7,"foregroundLayerTransparency":0.6,"scrollShadowsEnabled":false}' >"$shell_file"
wait_until "the end fade to switch off" 10 gone ask rect interfaceEndFade
settle 1
fact "with scroll shadows off the lists reach the footer" "$(($(ask rect interfaceLists | awk '{print $4}') - fade_h))" 24
echo '{"popupTransparency":0.7,"foregroundLayerTransparency":0.6}' >"$shell_file"
wait_until "the end fade to switch on" 10 shown interfaceEndFade
settle 1
next_to 3
fact "Style shows with a Dux Shell" "$(yes_no shown styleRow)" yes
fact "Style starts on Dux Shell" "$(prop styleRow currentIndex)" 0
fact "the shell's own colors, no Custom card" "$(yes_no shown customCard)" no
shot shell-appearance
fact "the cover colors row shows with Dux Shell" "$(yes_no shown coverColorRow)" yes
fact "Appearance with Dux Shell fits the default window" "$(fits)" fits
cover_y=$(ask rect coverColorRow | awk '{print $2}')
clicknamed "Whole app"
wait_until "Whole app at the settings" 5 is '"app"' pref artColorMode
fact "the row writes the cover color mode while Dux Shell is in use" "$(pref artColorMode) $(prop coverColorRow currentIndex)" '"app" 2'
ui pref artColorMode '"off"'
clickrect modeCard-light
wait_until "the Light patch" 5 is '"light"' pref themeMode
fact "Light follows the shell's colors, not the app's" "$(pref followShell) $(pref styleGroups)" 'false {"colors":"shell","mode":"custom","font":"shell","transparency":"shell","motion":"shell"}'
clicknamed Custom
wait_until "the Custom card" 5 shown customCard
fact "Custom writes its patch" "$(pref styleGroups) $(pref colorScheme)" '{"colors":"custom","mode":"custom","font":"shell","transparency":"shell","motion":"shell"} "stock"'
shot shell-custom
fact "the cover colors row keeps its place when Custom shows" "$(ask rect coverColorRow | awk '{print $2}')" "$cover_y"
echo "appearance shell+custom: $(fits)" >>"$W/out/gaps.txt"
# the Title bars row came after this step was sized: with Style and the Custom card the last row scrolls in, no more than a row and a half
fact "title bars bring the window layouts, as in Settings" "$(yes_no shown windowLayoutRow)" yes
read -r _ sty _ sth _ < <(ask rect styleRow)
read -r _ cuy _ cuh _ < <(ask rect customCard)
read -r _ tby _ _ _ < <(ask rect titleBarsCard)
fact "Title bars sits in its own card with the gap the custom card has" "$([ $((tby - cuy - cuh)) -gt 0 ] && [ $((tby - cuy - cuh)) -eq $((cuy - sty - sth)) ] && echo yes || echo "no style $sty+$sth custom $cuy+$cuh titlebars $tby")" yes
ask reveal titleBarsRow >/dev/null
settle 0.5 150
clickrect titleBarsRow
wait_until "Title bars off" 5 is false pref windowTitleBars
fact "Title bars switch the window's own and turn transparency to Custom" "$(pref windowTitleBars) $(pref styleGroups)" 'false {"colors":"custom","mode":"custom","font":"shell","transparency":"custom","motion":"shell"}'
fact "without title bars there is no layout to pick" "$(yes_no shown windowLayoutRow)" no
ui pref windowTitleBars true
clicknamed "Dux Shell"
wait_until "the shell's colors again" 5 is no yes_no shown customCard
clickrect modeCard-auto
wait_until "Follow Dux Shell" 5 is true pref followShell
fact "System with Dux Shell follows the shell again" "$(pref followShell)" true
# the next legs start from the defaults
ui pref themeMode '"auto"'
ui pref styleGroups '{}'
ui pref colorScheme '""'
ui pref artColorMode '"off"'
rpc libraries.remove "{\"library\":\"$(local_library)\"}" >/dev/null
wait_until "the library to be gone" 10 is 0 library_count
rm -f "$shell_file"
restart_window

# 2. first start
wait_until "the setup" 30 has ask rect setupView
fact "the setup shows" "$(yes_no shown setupView)" yes
fact "the window has its default size" "$(hyprctl -j clients | python3 -I -c 'import json, sys; print(*json.load(sys.stdin)[0]["size"])')" "$(ask defaultSize | tr -d '\n')"
fact "no pages" "$(yes_no shown pagePane)" no
fact "no rail" "$(yes_no shown railDestinations)" no
fact "Next is disabled" "$(enabled setupNext)" false
fact "the reason shows" "$(yes_no shown setupReason)" yes
fact "no Style row without a shell" "$(yes_no shown styleRow)" no
fact "the first step is titled Add your music" "$(objectText setupHeading)" "Add your music"
before="$(route) $(status 'd["state"]') $(ask nowPlaying | tr -d '\n')"
wtype -M alt -k Left -m alt
settle 0.6 150
wtype -M ctrl -k f -m ctrl
settle 0.6 150
wtype -M ctrl -M shift -k f -m shift -m ctrl
settle 0.6 150
# Space on the focused kind card opens its dialog, as on any button; it must not reach the player
wtype -k space
settle 0.6 150
wtype -k Escape
settle 0.6 150
fact "Alt+Left, Ctrl+F, Ctrl+Shift+F and Space do nothing to the route or the player" "$(route) $(status 'd["state"]') $(ask nowPlaying | tr -d '\n')" "$before"
shot first-start

# 3. a music folder
add_folder
wait_until "a library row" 15 has local_library
local_id=$(local_library)
wait_until "the row" 10 library_row "$local_id"
wait_until "the scan" 30 scanned "$local_id"
wait_until "Next enabled" 10 is true enabled setupNext
fact "the folder shows as a library row" "$(yes_no library_row "$local_id")" yes
fact "the reason is gone" "$(yes_no shown setupReason)" no
shot folder-added

# 4. YouTube Music
sign_in_ytm
ytm_id=$(ytm_library)
fact "no Add pages step" "$(ask mainShown "Home shelves" | tr -d '\n')" 0
wait_until "the YouTube Music row" 10 library_row "$ytm_id"
fact "the kind card is disabled" "$(enabled kindCard-ytmusic)" false
fact "it says Already added" "$([ "$(ask mainShown "Already added")" -ge 1 ] && echo yes || echo no)" yes
wait_until "the library pinned" 20 has_nav "library:$ytm_id"
wait_until "the service shelves" 20 has_shelf serviceShelf:mixes
fact "the library is in the navigation" "$(yes_no has_nav "library:$ytm_id")" yes
fact "Explore is not" "$(yes_no has_nav page:explore)" no
fact "the service shelf is on Home" "$(ask homeShelves | tr ' ' '\n' | grep -c '^serviceShelf:')" 1
shot ytm-added

# 5. remove it and sign in again, to an account with no saved albums (browse.albums answers null)
saved_albums=$(ytstate '" ".join(d["albums"])')
for al in $saved_albums; do
    rpc marks.setFavorite "{\"library\":\"$ytm_id\",\"kind\":\"album\",\"id\":\"$al\",\"favorite\":false}" >/dev/null
done
wait_until "the albums unsaved at the service" 15 is 0 ytstate 'len(d["albums"])'
clickrect "libraryRemove-$ytm_id"
wait_until "the confirm dialog" 10 atleast 1 ask mainShown "Remove \"YouTube Music\"?"
pointer m 100 100
settle 1
clicknamed Remove
wait_until "the library to be removed" 15 gone ytm_library
wait_until "the card to be enabled" 10 is true enabled kindCard-ytmusic
fact "the YouTube Music row is gone" "$(yes_no library_row "$ytm_id")" no
sign_in_ytm
ytm_id=$(ytm_library)
wait_until "the library pinned again" 20 has_nav "library:$ytm_id"
wait_until "the service shelves again" 20 has_shelf serviceShelf:mixes
fact "signed in again" "$(yes_no library_row "$ytm_id")" yes
for al in $saved_albums; do
    rpc marks.setFavorite "{\"library\":\"$ytm_id\",\"kind\":\"album\",\"id\":\"$al\",\"favorite\":true}" >/dev/null
done
settle 1
fact "Sources with two sources fits the default window" "$(fits)" fits
footer_check "step 0"

# 5. what goes online and what is kept: asked before anything new is sent, and answered by going on
setting() { rpc settings.get '{}' | jsonq "d['settings'].get('$1')"; }
next_to 1
fact "the Online step is titled Online Services & Data Collection" "$(objectText setupHeading)" "Online Services & Data Collection"
fact "its choices start on" "$(checked choiceOnlineSearch) $(checked choiceSimilarArtists) $(checked choiceHistory) $(checked choiceSuggestions) $(checked choiceDiscord) $(checked choiceDiscordCover) $(checked choiceHideAI)" "true true true true true true true"
fact "reporting plays and skipping parts start off" "$(checked choiceReportPlays) $(checked choiceSkipNonMusic)" "false false"
fact "no links in the form" "$(ask rect lyricsLink)$(ask rect scrobblingLink)" ""
fact "lyrics and artist info are switches there" "$(checked choiceLyrics) $(checked choiceArtistInfo)" "true true"
fact "the cover's label makes sense alone" "$(prop choiceDiscordCover text)" '"Album cover on Discord"'
read -r _ dy _ dh _ < <(ask rect choiceDiscord)
read -r _ cy _ < <(ask rect choiceDiscordCover)
fact "and stands right under Discord" "$([ $((cy - dy - dh)) -ge 0 ] && [ $((cy - dy - dh)) -le 4 ] && echo yes || echo "no $dy+$dh $cy")" yes
shot online
resize_window 480 "$(ask defaultSize | cut -d' ' -f2)"
settle 1.5
fact "the long title wraps in a narrow window" "$(prop setupHeading truncated) $([ "$(prop setupHeading lineCount)" -ge 2 ] && echo wraps)" "false wraps"
shot online-narrow
ask reveal choiceSuggestions >/dev/null
settle 0.5 150
read -r _ sy _ sh _ < <(ask rect choiceSuggestions)
read -r _ by _ bh _ < <(ask rect setupBody)
fact "the last choice scrolls into view in a narrow window" "$([ "$sy" -ge "$by" ] && [ $((sy + sh)) -le $((by + bh)) ] && echo yes || echo "no $sy+$sh in $by+$bh")" yes
shot online-narrow-end
ask reveal choiceOnlineSearch >/dev/null
resize_window $(ask defaultSize)
settle 1.5
clickrect choiceOnlineSearch
wait_until "the daemon to take the online search off" 10 is False setting onlineSearch
fact "search leaves YouTube Music out" "$(ask catalogSearch | tr -d '\n')" 0
clickrect choiceOnlineSearch
wait_until "the daemon to take it on again" 10 is True setting onlineSearch

# 6. Pages
next_to 2
shot pages
fact "the Interface step is titled Make it yours" "$(objectText setupHeading)" "Make it yours"
# the miniature stands left of the lists, as tall as they are from the top
read -r px py pw _ _ < <(ask rect interfacePreview)
read -r lx ly _ _ _ < <(ask rect interfaceLists)
fact "the miniature is left of the lists" "$([ $((px + pw)) -le "$lx" ] && echo yes || echo "no $px $pw $lx")" yes
fact "and starts one margin lower than the lists' top" "$((py - ly))" 24
# the setup writes the defaults once: Home, Library, Favorites, Playlists, the libraries, the rest off; Home's shelves in the setup's order
nav_order() { ask navEntries | cut -d' ' -f1-5; }
fact "the rail starts with Home, Library, Favorites, Playlists and the service's library" "$(nav_order)" "page:home page:collection page:favorites page:playlists library:$ytm_id"
fact "the other pages are off" "$(ask shownEntries | tr ' ' '\n' | grep -c '^page:')" 4
fact "Home's shelves start in the setup's order" "$(ask homeShelves)" "search continue suggested:keepListening playlists suggested:because suggested:newReleases favoriteTracks recentlyAdded serviceShelf:mixes mostPlayed suggested:discover statistics"
fact "the Pages list shows the service's library" "$(yes_no shown "entry-library-$ytm_id")" yes
fact "Search has no row" "$(ask rect page-search)" ""
fact "pages that are off aren't listed" "$(ask rect page-explore)$(ask rect page-tracks)$(ask rect page-mostPlayed)" ""
wait_until "the first page row to hold the focus" 10 is true ask_focus page-home
wtype -M ctrl -k Down -m ctrl
wait_until "Home to move below Library" 10 is "page:collection page:home page:favorites page:playlists library:$ytm_id" nav_order
# every shown entry but Home can be removed; removing a page turns it off and keeps its row
rm_x() { ask namedUnder "$1" "Remove $(prop "$1" title | tr -d '"\n')" | tr -d '\n'; }
fact "Library, Favorites and the service's library have a remove x, Home has none" "$([ -n "$(rm_x page-collection)" ] && echo x || echo -) $([ -n "$(rm_x page-favorites)" ] && echo x || echo -) $([ -n "$(rm_x "entry-library-$ytm_id")" ] && echo x || echo -) $([ -n "$(rm_x page-home)" ] && echo x || echo -)" "x x x -"
clickunder page-favorites "Remove Favorites"
wait_until "Favorites to leave the list" 5 gone ask rect page-favorites
fact "removing Favorites takes its row and its rail entry away" "$(yes_no shown page-favorites) $(yes_no has_nav page:favorites) $(ask previewKeys previewRail | tr ' ' '\n' | grep -c '^page:favorites$')" "no no 0"
add_entry Favorites
wait_until "Favorites back in the rail" 10 has_nav page:favorites
fact "Add entry puts Favorites back in the list and the miniature" "$(yes_no shown page-favorites) $(ask previewKeys previewRail | tr ' ' '\n' | grep -c '^page:favorites$')" "yes 1"
fact "and the rail keeps its first entries" "$(nav_order | cut -d' ' -f1-2)" "page:collection page:home"
# the end fade shows while more follows and the settled step draws nothing (setupscroll.sh times the scrolling)
fact "the end fade can be drawn" "$(prop interfaceEndFade painting)" true
fact "and shows while more follows" "$(prop interfaceEndFade shown)" true
ui scrollList interfaceLists 0
settle 1
# a tick of the daemon's player status can repaint two frames now and then (also without the end fade), so the quietest of three seconds counts
idle_min=999
for _ in 1 2 3; do
    n=$(idleframes 1000 | tr -d '\n')
    [ "$n" -lt "$idle_min" ] && idle_min=$n
done
fact "the settled Interface step draws no frame" "$idle_min" 0
# the title and the miniature stay put while the lists scroll
heading_before=$(ask rect setupHeading)
preview_before=$(ask rect interfacePreview)
fact "the Interface step fits the default window" "$(fits)" fits
lists_end
settle 0.5 150
fact "the Interface list scrolls" "$([ "$(prop interfaceLists contentY | cut -d. -f1)" -gt 0 ] && echo yes || echo no)" yes
fact "the title stays while the list scrolls" "$(ask rect setupHeading)" "$heading_before"
fact "the end fade is gone at the end of the lists" "$(prop interfaceEndFade shown)" false
fact "the miniature stays while the list scrolls" "$(ask rect interfacePreview)" "$preview_before"
shot pages-scrolled
ask reveal page-home >/dev/null
settle 0.5 150
# the miniature draws the rail and Home as they will be, Settings at the rail's bottom
preview_shelves() { ask previewKeys previewHome | tr ' ' '\n' | sed 's/^shelf://' | paste -sd' '; }
fact "the miniature's rail is the navigation" "$(ask previewKeys previewRail)" "$(ask navEntries)"
fact "the miniature's Home is Home's shelves" "$(preview_shelves)" "$(ask homeShelves)"
# each shelf draws as its own layout does on Home: a list in two columns with automatic columns, the type only for the special ones
expected_looks=""
for entry in $(ask homeLayouts); do
    IFS=: read -r type layout columns <<<"$entry"
    case "$type:$layout:$columns" in
    search:*) look=search ;;
    continue:*) look=card ;;
    genreChips:*) look=chips ;;
    speedDial:*) look=tiles ;;
    *:list:auto) look=rows2 ;;
    *:list:*) look=rows ;;
    *:ranked:* | *:grid:* | *:lead:*) look=$layout ;;
    *) look=tiles ;;
    esac
    expected_looks="$expected_looks $look"
done
fact "the miniature draws each shelf as its Home layout" "$(ask previewLooks)" "${expected_looks# }"
for name in shelf-discover shelf-mostPlayed; do
    ask reveal "$name" >/dev/null
    settle 0.5 150
    hover "$name"
    sleep 1
    shot "pages-look-$name"
done
pointer m 5 5
fact "the miniature has Settings at the rail's bottom" "$(yes_no shown previewSettings)" yes
fact "the miniature is no focus stop" "$(prop interfacePreview enabled)" false
on_pages() { ask shownEntries | tr ' ' '\n' | grep '^page:' | grep -v search | xargs; }
fact "the default pages are on, Home where the keys put it" "$(on_pages)" "page:collection page:home page:favorites page:playlists"
fact "History and Genres aren't pages" "$(ask rect page-history)$(ask rect page-genres)" ""
# the player look: Card writes the look and the miniature's bar follows
fact "the player starts floating" "$(prop playerLookRow currentIndex) $(prop interfacePreview floatingBar)" "0 true"
ask reveal playerLookRow >/dev/null
settle 0.5 150
clicknamed Card
wait_until "the miniature's bar to join the window" 5 is false prop interfacePreview floatingBar
fact "Card writes the look" "$(prop playerLookRow currentIndex) $(prop interfacePreview floatingBar)" "1 false"
shot pages-card
clicknamed Floating
wait_until "the miniature's bar to float again" 5 is true prop interfacePreview floatingBar
fact "Floating writes it back" "$(prop playerLookRow currentIndex)" 0
# no limit: every page can be on at once
for p in Explore Tracks Albums Artists "Most played"; do add_entry "$p"; done
fact "all nine pages are on" "$(on_pages | wc -w)" 9
shot pages-all
fact "Explore, Mixes for you and New from followed artists carry the service's badge" "$(ask countObjects serviceBadge | tr -d '\n')" 3
remove_row page-tracks
fact "Tracks leaves the list and the miniature's rail" "$(yes_no shown page-tracks) $(ask previewKeys previewRail | tr ' ' '\n' | grep -c '^page:tracks$')" "no 0"
for n in serviceShelf-mixes shelf-discover shelf-newReleases shelf-keepListening shelf-because; do
    fact "$n is a shelf of the list" "$(yes_no shown "$n")" yes
    fact "$n has no eye" "$(ask namedUnder "$n" "Show $(prop "$n" title | tr -d '"\n')" | tr -d '\n')" ""
done
fact "Artists reaches the navigation" "$(ask shownEntries | tr ' ' '\n' | grep -cx page:artists)" 1
fact "and the miniature's rail" "$(ask previewKeys previewRail | tr ' ' '\n' | grep -c '^page:artists$')" 1
remove_row page-mostPlayed
hover page-albums
wait_until "the miniature to mark Albums" 5 is '"page:albums"' prop interfacePreview marked
fact "the row under the pointer marks its entry in the miniature" "$(prop interfacePreview marked)" '"page:albums"'
shot pages-marked
pointer m 5 5
wait_until "the mark to go" 5 is '""' prop interfacePreview marked
ask reveal shelf-recentlyAdded >/dev/null
settle 0.5 150
hover shelf-recentlyAdded
wait_until "the miniature to mark Recently added" 5 is '"shelf:recentlyAdded"' prop interfacePreview marked
pointer m 5 5
# a shelf's x removes it from Home, and Add shelf puts it back at the end
remove_row shelf-mostPlayed
fact "Most played leaves Home" "$(yes_no has_shelf mostPlayed)" no
fact "and the list" "$(yes_no shown shelf-mostPlayed)" no
remove_row serviceShelf-mixes
fact "Mixes for you leaves Home" "$(yes_no has_shelf serviceShelf:mixes)" no
open_shelf_sheet() {
    ask reveal addShelf >/dev/null
    settle 0.5 150
    clickrect addShelf
    wait_until "the shelf sheet" 10 atleast 1 ask mainShown "Suggested"
    settle 1.5
}
open_shelf_sheet
wait_until "Mixes for you picked" 10 pick_main "Mixes for you"
wait_until "Mixes for you back on Home" 10 has_shelf serviceShelf:mixes
wait_until "the sheet to close" 10 is 0 ask mainShown "Suggested"
open_shelf_sheet
shot pages-add-shelf
wait_until "Most played picked" 10 pick_main "Most played"
wait_until "Most played back on Home" 10 has_shelf mostPlayed
fact "Add shelf appends the shelf" "$(ask homeShelves | tr ' ' '\n' | tail -1)" mostPlayed
wait_until "the sheet to close" 10 is 0 ask mainShown "Suggested"
fact "the shelf has its row again" "$(yes_no shown shelf-mostPlayed)" yes
# a pinned playlist of the service: Add entry lists it, picking it adds a row with a remove x, which takes it out again
ask reveal addEntry >/dev/null
settle 0.5 150
clickrect addEntry
settle 1.5
wait_until "the entry sheet" 10 has ask namedAll "Road Mix"
settle 1
shot pages-add-entry
wait_until "the playlist in the sheet" 10 pick_main "Road Mix"
wait_until "the playlist in the navigation" 10 has_shown_nav playlist:
fact "Add entry pins the playlist" "$(ask shownEntries | tr ' ' '\n' | grep -c '^playlist:')" 1
settle 1
play_row=$(ask shownEntries | tr ' ' '\n' | grep '^playlist:' | cut -d: -f2-)
fact "its row has a remove x" "$(yes_no shown "entry-playlist-$play_row")" yes
remove_row "entry-playlist-$play_row"
fact "the x takes the entry out of the navigation" "$(ask shownEntries | tr ' ' '\n' | grep -c '^playlist:')" 0
# remove every page but Home, then the service's library: Home is the last entry and has no remove x
for t in collection favorites explore albums artists playlists; do remove_row "page-$t"; done
remove_row "entry-library-$ytm_id"
fact "Home stays alone" "$(ask shownEntries | tr ' ' '\n' | grep -vc '^page:search$') $(rm_x page-home)" "1 "
shot pages-one-left
# back to a normal navigation
add_entry Library
add_entry Favorites
add_entry Playlists
add_entry "YouTube Music"
wait_until "the library entry" 10 has_nav "library:$ytm_id"
fact "Home, Library, Favorites, Playlists and the service's library are back" "$(ask shownEntries | tr ' ' '\n' | grep -v '^page:search$' | xargs)" "page:collection page:home page:favorites page:playlists library:$ytm_id"

# a real drag of a page handle and of a shelf handle, one row below the next
shot pages-before-drag
ask reveal page-collection >/dev/null
settle 0.5 150
drag_row page-collection page-home
wait_until "the page drop" 10 is "page:home page:collection" nav_pair
fact "dragging Library below Home reorders the rail" "$(nav_pair)" "page:home page:collection"
ask reveal shelf-continue >/dev/null
settle 0.5 150
shelf_before=$(ask homeShelves | cut -d' ' -f1-3)
fact "Home's shelves start in the setup's order" "$shelf_before" "search continue suggested:keepListening"
drag_row shelf-continue shelf-keepListening
wait_until "the shelf drop" 10 is "search suggested:keepListening continue" shelf_head
fact "dragging Continue listening below Keep listening reorders Home" "$(shelf_head)" "search suggested:keepListening continue"
shot pages-dragged
dragged_nav=$(ask navEntries)
dragged_home=$(ask homeShelves)
fact "the miniature follows the dragged pages" "$(ask previewKeys previewRail)" "$dragged_nav"
fact "and the dragged shelves" "$(preview_shelves)" "$dragged_home"

# a window below the split width puts the miniature above the lists, and the lists scroll under it
ui pref themeMode '"light"'
settle 1
shot pages-light
ui pref themeMode '"dark"'
settle 1
shot pages-dark
# the covers read on other palettes in both modes
orig_scheme=$(pref colorScheme)
orig_preset=$(pref presetTheme)
ui pref colorScheme '"stock"'
for preset in dux solarized dracula; do
    for mode in light dark; do
        ui pref presetTheme "\"$preset\""
        ui pref themeMode "\"$mode\""
        settle 1
        shot "pages-$preset-$mode"
    done
done
ui pref colorScheme "$orig_scheme"
ui pref presetTheme "$orig_preset"
ui pref themeMode '"light"'
settle 1
resize_window 700 "$(ask defaultSize | cut -d' ' -f2)"
settle 1.5
fact "a narrow window stacks the miniature" "$(prop interfacePreview stacked)" true
read -r _ py _ ph _ < <(ask rect interfacePreview)
read -r _ ly _ _ _ < <(ask rect interfaceLists)
fact "above the lists" "$([ "$ly" -ge $((py + ph)) ] && echo yes || echo no)" yes
fact "the stacked step fits" "$(fits)" fits
shot pages-narrow-light
stacked_before=$(ask rect interfacePreview)
lists_end
settle 0.5 150
fact "the stacked miniature stays while the list scrolls" "$(ask rect interfacePreview)" "$stacked_before"
shot pages-narrow-end
ui pref themeMode '"dark"'
settle 1
shot pages-narrow-dark
ui pref themeMode '"auto"'
resize_window $(ask defaultSize)
settle 1.5
fact "a wide window puts it beside the lists again" "$(prop interfacePreview stacked)" false

# 7. Appearance without a shell
next_to 3
fact "the Appearance step is titled Choose your style" "$(objectText setupHeading)" "Choose your style"
fact "no Style row" "$(yes_no shown styleRow)" no
fact "the cover colors row shows without a shell" "$(yes_no shown coverColorRow)" yes
fact "the Custom card shows" "$(yes_no shown customCard)" yes
fact "title bars bring the window layouts" "$(yes_no shown windowLayoutRow)" yes
ask reveal windowLayoutRow >/dev/null
settle 0.5 150
shot appearance-layouts
ask reveal modeCard-light >/dev/null
# the legs below need a step that doesn't scroll
ui pref windowTitleBars false
settle 1
fact "without the layouts Appearance fits the default window" "$(fits)" fits
clickrect modeCard-light
wait_until "light" 5 is '"light"' pref themeMode
settle 1
fact "light window" "$(dark_surface)" no
clickrect modeCard-dark
wait_until "dark" 5 is '"dark"' pref themeMode
settle 1
fact "Dark sets the mode and the window turns dark" "$(pref themeMode) $(dark_surface)" '"dark" yes'
shot appearance-dark
wtype -k Left
wait_until "Left moves the selection" 5 is '"light"' pref themeMode
wtype -k Right
wait_until "Right moves the selection" 5 is '"dark"' pref themeMode
fact "the arrow keys move the selection" "$(pref themeMode)" '"dark"'
# a theme card sets the preset and re-themes the window
fact "the theme cards are one row that scrolls sideways" "$(awk -v c="$(prop themeRow contentWidth)" -v w="$(prop themeRow width)" 'BEGIN { print (c > w + 1 ? "scrolls" : "fits") }')" scrolls
clickrect themeCard-nord
wait_until "the Nord card" 5 is '"nord"' pref presetTheme
fact "a theme card picks the Preset" "$(pref colorScheme) $(pref presetTheme)" '"stock" "nord"'
shot appearance-themes
# RTL: Left is the screen side and moves on to the next card
ui pref language '"ar"'
settle 2
shot appearance-themes-rtl
clickrect setupBack
wait_until "the Interface step in RTL" 10 step_is 2
settle 1
shot pages-rtl
fact "RTL: the heading sits at the right edge" "$(prop setupHeading effectiveHorizontalAlignment)" 2
read -r first_x _ < <(ask namedAll "Sources, step 1 of 6" | sed -n 1p)
read -r last_x _ < <(ask namedAll "Playback, step 6 of 6" | sed -n 1p)
fact "RTL: the stepper runs right to left" "$([ "$first_x" -gt "$last_x" ] && echo yes || echo "no $first_x $last_x")" yes
clickrect setupNext
wait_until "Appearance in RTL" 10 step_is 3
settle 1
clickrect themeCard-nord
wait_until "the Nord card in RTL" 5 is '"nord"' pref presetTheme
wtype -k Left
wait_until "Left to move on in RTL" 5 is '"tokyonight"' pref presetTheme
ui pref language '""'
settle 1.5
clickrect themeCard-nord
wait_until "the Nord card again" 5 is '"nord"' pref presetTheme
# the arrows walk along the row and keep the focused card in view
for _ in 1 2 3 4 5 6; do wtype -k Right; sleep 0.2; done
wait_until "the arrows to reach One Dark" 5 is '"onedark"' pref presetTheme
settle 1
inview() { # NAME: the card lies inside the row
    local cx cy cw ch rx ry rw rh
    read -r cx cy cw ch _ < <(ask rect "themeCard-$1")
    read -r rx ry rw rh _ < <(ask rect themeRow)
    awk -v a="$cx" -v b="$cw" -v c="$rx" -v d="$rw" 'BEGIN { print (a >= c - 1 && a + b <= c + d + 1 ? "yes" : "no") }'
}
fact "the focused card stays in view" "$(inview onedark)" yes
shot appearance-themes-end
# back at the start the last card lies past the first screen: a sideways wheel brings it in and a click picks it
for _ in 1 2 3 4 5 6 7 8 9; do wtype -k Left; sleep 0.2; done
wait_until "the arrows to reach Dux" 5 is '"dux"' pref presetTheme
settle 1
fact "Kanagawa lies past the first screen" "$(inview kanagawa)" no
read -r rx ry rw rh _ < <(ask rect themeRow)
read -r wx wy < <(winat)
pointer m "$((wx + rx + rw / 2))" "$((wy + ry + rh / 2))"
for _ in 1 2 3 4 5 6 7 8; do pointer h 3; sleep 0.15; done
settle 1
fact "a sideways wheel scrolls the row to Kanagawa" "$(inview kanagawa)" yes
clickrect themeCard-kanagawa
wait_until "the Kanagawa card" 5 is '"kanagawa"' pref presetTheme
fact "a click on a card past the first screen picks it" "$(pref presetTheme)" '"kanagawa"'
# a plain wheel over the cards scrolls the row sideways while the step can't scroll, down towards the last card
over_row() {
    local rx ry rw rh wx wy
    read -r rx ry rw rh _ < <(ask rect themeRow)
    read -r wx wy < <(winat)
    pointer m "$((wx + rx + rw / 2))" "$((wy + ry + rh / 2))"
}
wheel() { # NOTCHES: that many notches of vertical wheel with the pointer on the row
    over_row
    for _ in $(seq 1 10); do pointer w "$1"; sleep 0.1; done
    settle 1
}
wheel -3
fact "a wheel up brings the first card in" "$(inview dux) $(prop setupBody contentY)" "yes 0"
wheel 3
fact "a wheel down brings the last card in" "$(inview kanagawa) $(prop setupBody contentY)" "yes 0"
ui pref language '"ar"'
settle 2
wheel -3
fact "RTL: a wheel up goes back to the first card" "$(inview dux)" yes
wheel 3
fact "RTL: a wheel down goes on to the last card" "$(inview kanagawa)" yes
ui pref windowTitleBars true
shot appearance-wheel-rtl
ui pref language '""'
settle 1.5
# a step that can scroll keeps the wheel for the page and leaves the row where it is
resize_window "$(ask defaultSize | cut -d' ' -f1)" 520
settle 1.5
fact "the short window scrolls the step" "$(fits | cut -d' ' -f1)" overflows
ask reveal themeRow >/dev/null
settle 0.5 150
row_x=$(prop themeRow contentX)
body_y=$(prop setupBody contentY)
wheel -3
fact "a wheel over the cards scrolls the page while it can scroll" "$(awk -v a="$body_y" -v b="$(prop setupBody contentY)" 'BEGIN { print (b < a ? "page" : "stuck") }') $([ "$(prop themeRow contentX)" = "$row_x" ] && echo row-still)" "page row-still"
resize_window $(ask defaultSize)
settle 1.5
clickrect themeCard-nord
seed_before=$(pref seedColor)
clicknamed "From a color"
wait_until "the swatches" 5 shown swatch
clicknamed Teal
wait_until "the seed color to change" 5 isnt "$seed_before" pref seedColor
fact "From a color and a swatch set the seed" "$(pref colorScheme)" '"seed"'
shot appearance-seed

# 8. Dependencies
next_to 4
wait_until "the dependencies card" 15 shown dependenciesCard
fact "the Dependencies step is titled Dependencies" "$(objectText setupHeading)" "Dependencies"
mapfile -t comps < <(rpc system.components '{}' | jsonq '"\n".join(c["id"] + "|" + c["status"] + "|" + c.get("version", "") for c in d["components"])')
fact "yt-dlp is listed" "$(printf '%s\n' "${comps[@]}" | grep -c '^yt-dlp|')" 1
for c in "${comps[@]}"; do
    IFS='|' read -r id status version <<<"$c"
    want=$([ "$status" = ok ] && echo "${version:-Installed}" || echo "Not installed")
    fact "component-$id says $want" "$(prop "component-$id" trailingBadge | tr -d '"\n')" "$want"
done
fact "Dux Shell is listed as not installed" "$(prop component-dux-shell trailingBadge | tr -d '"\n')" "Not installed"
fact "Dependencies fits the default window" "$(fits)" fits
shot dependencies

# 9. Playback
next_to 5
fact "Normalize volume starts on Track" "$(prop replayGainRow currentIndex)" 1
clicknamed Album
wait_until "Album at the daemon" 10 is album replay_gain
fact "Album reaches the daemon" "$(replay_gain)" album
# the switch sends only {enabled}; the duration slider keeps its value meanwhile
if [ "$(enabled crossfadeRow)" = true ]; then
    clickrect crossfadeRow
    wait_until "crossfade at the daemon" 10 is True crossfade_on
fi
fact "Playback fits the default window" "$(fits)" fits
fact "the Playback step is titled Play it your way" "$(objectText setupHeading)" "Play it your way"
pause_pref() { rpc devices.list '{}' | jsonq 'd["pauseOnDisconnect"]'; }
fact "Pause on disconnect starts on" "$(pause_pref) $(prop pauseOnDisconnectRow checked)" "True true"
clickrect pauseOnDisconnectRow
wait_until "the daemon to take Pause on disconnect off" 10 is False pause_pref
fact "the row reaches the daemon" "$(pause_pref) $(prop pauseOnDisconnectRow checked)" "False false"
shot playback

# 10. the stepper
clicknamed "Interface, step 3 of 6"
wait_until "the Interface step" 10 step_is 2
clicknamed "Playback, step 6 of 6"
wait_until "the Playback step" 10 step_is 5
fact "the stepper goes back and forward" "$(prop setupView step)" 5

# 11. Finish
clickrect setupNext
wait_until "the welcome page" 15 shown welcomePage
settle 1
fact "the welcome art keeps its full size" "$(prop welcomePage fit)" 1
shot welcome
fact "Start playing is offered" "$(yes_no shown welcomeStart)" yes
read -r hx hy hw hh _ < <(ask rect welcomeHeading)
read -r sx sy sw sh _ < <(ask rect welcomeStart)
read -r ax ay aw ah _ < <(ask rect welcomeAdvanced)
fact "Start playing sits right under the heading" "$([ "$sy" -ge $((hy + hh)) ] && [ "$sy" -lt $((hy + hh + 80)) ] && echo yes || echo "no $hy $hh $sy")" yes
fact "Open advanced settings is below it, centered" "$([ "$ay" -gt "$sy" ] && [ $((2 * ax + aw - 2 * hx - hw)) -lt 4 ] && [ $((2 * ax + aw - 2 * hx - hw)) -gt -4 ] && echo yes || echo "no $ay $sy $ax $aw $hx $hw")" yes
fact "and lies in the lower part of the page" "$(prop welcomePage height | awk -v y="$ay" '{ print (y > $1 / 2 ? "yes" : "no") }')" yes
clickrect welcomeStart
wait_until "the app" 20 shown pagePane
# Home was built behind the setup: the shelves and their items are all there on the first reading after Finish
first=$(home_shape)
wait_until "the setup to end" 20 gone ask rect setupView
wait_until "the queue" 20 atleast 2 queue_length
settle 1
fact "Home is complete on the first frame after Finish" "$first" "$(home_shape)"
fact "Home shows a service shelf on the first frame" "$([ "$(grep -c '^serviceShelf shown' <<<"$first")" -ge 1 ] && echo yes || echo no)" yes
fact "the setup is gone" "$(yes_no shown setupView)" no
fact "the app shows its first entry" "$(route | cut -d/ -f1)" "$(ask navEntries | cut -d' ' -f1 | cut -d: -f2)"
fact "the dragged page order is the rail's" "$(ask navEntries)" "$dragged_nav"
fact "the dragged shelf order is Home's" "$(ask homeShelves)" "$dragged_home"
fact "Library is in the rail" "$(ask navEntries | tr ' ' '\n' | grep -c '^page:collection$')" 1
fact "Library shows" "$([ "$(ask namedAll Library | grep -c .)" -ge 1 ] && echo yes || echo no)" yes
fact "Home has Most played again, added back last" "$(yes_no has_shelf mostPlayed) $(ask homeShelves | tr ' ' '\n' | tail -1)" "yes mostPlayed"
fact "Home keeps Discover" "$(yes_no has_shelf suggested:discover)" yes
read -r _ sy _ sh _ < <(ask rect railSettings)
read -r _ _ _ ph _ < <(ask rect pagePane)
fact "Settings sits at the rail's bottom" "$([ -n "$sy" ] && [ $((sy + sh)) -gt $((ph / 2)) ] && echo yes || echo no)" yes
fact "Start playing fills the queue and stays paused" "$(status 'd["state"]') $([ "$(queue_length)" -ge 2 ] && echo queued) $(status 'd["track"] is not None')" "paused queued True"
sleep 2
fact "nothing plays by itself" "$(status 'd["state"]') $(status 'd["position"] == 0 or d["position"] < 0.5')" "paused True"
shot app
# Playlists has its own entry, so Library has no tab for it
go collection
settle 2
fact "Library has no Playlists tab" "$(ask props PageHeader tabs | python3 -I -c 'import json, sys; print(" ".join(t["value"] for t in json.load(sys.stdin)[0]))')" "tracks albums artists sources"
shot library

# 12. a restart shows no setup
restart_window
fact "no setup after a restart" "$(yes_no shown setupView)" no
fact "the app shows" "$(yes_no shown pagePane)" yes

# 13. no library again
for id in $(libraries '" ".join(l["id"] for l in d)'); do
    rpc libraries.remove "{\"library\":\"$id\"}" >/dev/null
done
wait_until "no library" 15 is 0 library_count
restart_window
wait_until "the setup again" 30 has ask rect setupView
fact "the setup shows again" "$(yes_no shown setupView)" yes
# YouTube Music without an account: the Log in step adds it at once and no pages offer follows; the fake answers 401 to
# any request that carries a session, so the library can't have used one
touch "$W/ytm/anonymous"
clickrect kindCard-ytmusic
wait_until "Without account" 10 main_has "Without account"
settle 1
shot setup-without-account
clicknamed "Without account"
wait_until "the library to be added" 30 has ytm_library
wait_until "the dialog to close" 15 is 0 ask mainShown "Without account"
fact "no Add pages step in the setup" "$(ask mainShown "Navigation pages" | tr -d '\n')" 0
wait_until "the library pinned" 20 has_nav "library:$(ytm_library)"
add_folder
wait_until "a library" 15 has local_library
wait_until "Next enabled" 20 is true enabled setupNext
next_to 2
fact "the service's Home shelves aren't listed without a session" "$(yes_no shown serviceShelf-mixes)" no
fact "the YouTube Music library is in the Pages list" "$(yes_no shown "entry-library-$(ytm_library)")" yes
fact "Explore isn't listed by default" "$(yes_no shown page-explore)" no
lists_end
settle 0.5 150
shot setup-without-account-pages
fact "the service saw no session" "$(ytstate '"sessionInAnonymous" in d["calls"]')" False
next_to 5
clickrect setupNext
wait_until "the welcome page" 15 shown welcomePage
settle 1
clickrect welcomeAdvanced
wait_until "the app" 15 shown pagePane
wait_until "the setup to be gone" 15 gone ask rect setupView
wait_until "the settings window" 15 is true ask settingsFocused
fact "Open advanced settings ends the setup and opens the settings" "$(yes_no shown setupView) $(ask settingsFocused | tr -d '\n')" "no true"
fact "the main window shows the app" "$(yes_no shown pagePane) $(yes_no shown setupView)" "yes no"
shot setup-finished

# 14. YouTube Music as the only library: the welcome page's covers come from its recommendations, with no account the plates stay
only_ytm() { # MODE: anonymous or account
    local id
    for id in $(libraries '" ".join(l["id"] for l in d)'); do
        rpc libraries.remove "{\"library\":\"$id\"}" >/dev/null
    done
    wait_until "no library" 15 is 0 library_count
    restart_window
    wait_until "the setup again" 30 has ask rect setupView
    if [ "$1" = anonymous ]; then
        touch "$W/ytm/anonymous"
        clickrect kindCard-ytmusic
        wait_until "Without account" 10 main_has "Without account"
        clicknamed "Without account"
        wait_until "the library to be added" 30 has ytm_library
        wait_until "the dialog to close" 15 is 0 ask mainShown "Without account"
    else
        rm -f "$W/ytm/anonymous"
        sign_in_ytm
    fi
    wait_until "Next enabled" 20 is true enabled setupNext
    next_to 5
    clickrect setupNext
    wait_until "the welcome page" 15 shown welcomePage
}
only_ytm anonymous
settle 3
# the service's public recommendations carry covers without a session; the tiles it can't fill keep their plates
fact "without an account all six tiles draw" "$(yes_no shown welcomeCover-5)" yes
shot welcome-ytm-anonymous
clickrect welcomeStart
wait_until "the setup to be gone" 20 gone ask rect setupView
only_ytm account
# chosen and decoded during the setup: the tiles hold their art from the page's first poll, no placeholder to fill in
fact "every welcome cover shows the service's art as the page opens" "$(ask welcomeArts | tr -d '\n')" 6
settle 3
shot welcome-ytm-only
clickrect welcomeStart
wait_until "the setup to be gone" 20 gone ask rect setupView

# Restore backup: the first step offers it, for someone who has been here before. With a backup of a folder library and
# the signed-in one, the restore replaces everything, the setup stays away and the account asks to sign in again.
sock() { ls "$socket_dir"/dmusic-*.sock 2>/dev/null | head -1; }
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Shelf\",\"folders\":[\"$W/music\"]}" >/dev/null
wait_until "two libraries" 30 is 2 library_count
rpc backup.create "{\"path\":\"$HOME/x.dmbackup\"}" >/dev/null
wait_until "the backup file" 20 test -s "$HOME/x.dmbackup"
for id in $(libraries '" ".join(l["id"] for l in d)'); do
    rpc libraries.remove "{\"library\":\"$id\"}" >/dev/null
done
wait_until "no library" 15 is 0 library_count
restart_window
wait_until "the setup again" 30 has ask rect setupRestore
resize_window 480 "$(ask defaultSize | cut -d' ' -f2)"
for mode in light dark; do
    ui pref themeMode "\"$mode\""
    settle 1
    shot "setup-restore-narrow-$mode"
done
read -r x _ w _ < <(ask rect setupRestore)
fact "Restore backup is inside a narrow window" "$([ "$x" -ge 0 ] && [ $((x + w)) -le 480 ] && echo yes || echo "no $x+$w")" yes
resize_window $(ask defaultSize)
ui pref themeMode '"light"'
settle 1
shot setup-restore-light
ui pref themeMode '"dark"'
settle 1
shot setup-restore-dark
clickrect setupRestore
# the picker is its own window: the file's row, then Open
settle 2
shot setup-restore-picker
click 1192 575
settle 0.5
click 1655 991
wait_until "the restore dialog" 20 main_has "Restore backup?"
settle 1
shot setup-restore-dialog
fact "the parts are preset to Replace and ticked" "$(checked restore-libraries | tr -d '\n') $(checked restore-favorites | tr -d '\n')" "true true"
old=$(sock)
# the first "Restore" is the title bar's
clicknamed Restore 2
restarted() { [ -n "$(sock)" ] && [ "$(sock)" != "$old" ] && ask route; }
wait_until "the player to come back" 90 restarted
size_window
settle 3
shot setup-restored
fact "the restored libraries" "$(libraries '" ".join(sorted(l["kind"] for l in d))')" "local ytmusic"
fact "the setup stays away" "$(yes_no shown setupView)" no
ui settings libraries
settle 3
shot setup-restored-libraries
ui closeSettings

# 15. no QML warning, no cookie in a log
save_ui_log
# the portal has no color scheme in this session; a removed library may still be asked for its albums once
# and a window that closes lets its color bindings go one by one; the restored account has no login, so Home says so
fact "no QML warning" "$(sed -e 's/\x1b\[[0-9;]*m//g' -e '/Exiting due to IPC request/,/Launching config/d' "$W/out/ui.log" | grep -E 'WARN|ERROR' | grep -v -e "the desktop portal didn't report" -e 'browse.albums library .*: not found' -e 'catalog.homeShelf sign in again' | cut -c1-160)" ""
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
