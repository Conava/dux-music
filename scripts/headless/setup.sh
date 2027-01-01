# headless-nolib
# headless-online-notice
# The first-run setup from a window with no library (music folder, YouTube Music sign-in, the privacy step confirmed at
# the daemon, the Interface step's rows for YouTube Music alone, beside a large library and without an account, its
# default pages with one removed and added again, Playback reaching the daemon), Finish into the welcome
# page, Start playing queues the library paused, no setup after a restart, no QML warning, no cookie in a log. Needs YTM=1.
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
# the music folder the Add source dialog starts with: the XDG one, as a localized system has it
printf 'XDG_MUSIC_DIR="%s"\n' "$W/music" >"$XDG_CONFIG_HOME/user-dirs.dirs"

# --- helpers ---
# conditions for wait_until: the output of CMD is WANT, isn't, is at least, is empty or is not
is() { [ "$("${@:2}" | tr -d '\n')" = "$1" ]; }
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
replay_gain() { rpc settings.get '{}' | jsonq 'd["settings"]["replayGainMode"]'; }
main_has() { [ "$(ask mainShown "$1")" -ge 1 ]; }
route() { ask route | tr -d '\n'; }
status() { rpc player.status '{}' | jsonq "$1"; }
queue_length() { rpc queue.list '{}' | jsonq 'len(d["items"])'; }
libraries() { rpc libraries.list '{}' | jsonq "$1"; }
ytm_library() { libraries '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
local_library() { libraries '([l["id"] for l in d if l["kind"] == "local"] or [""])[0]'; }
library_count() { libraries 'len(d)'; }
# the window at the size a fresh start gives it, where the setup has to fit
size_window() {
    local w h
    read -r w h < <(ask defaultSize)
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$w,y=$h})" >/dev/null
}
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
    wait_until "the folder step" 10 main_has "Browse"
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
pick_main() { [ "$(ask pickMain "$1")" = true ]; }
has_nav() { ask navEntries | tr ' ' '\n' | grep -qx "$1"; }
has_shelf() { ask homeShelves | tr ' ' '\n' | grep -qx "$1"; }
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

# first start
wait_until "the setup" 30 has ask rect setupView
fact "the setup shows" "$(yes_no shown setupView)" yes
fact "the window has its default size" "$(hyprctl -j clients | python3 -I -c 'import json, sys; print(*json.load(sys.stdin)[0]["size"])')" "$(ask defaultSize | tr -d '\n')"
fact "no pages" "$(yes_no shown pagePane)" no
fact "no rail" "$(yes_no shown railDestinations)" no
fact "Next is disabled" "$(enabled setupNext)" false
fact "the reason shows" "$(yes_no shown setupReason)" yes
fact "no Style row without a shell" "$(yes_no shown styleRow)" no
fact "the first step is titled Add your music" "$(objectText setupHeading)" "Add your music"
shot first-start

# a music folder
add_folder
wait_until "a library row" 15 has local_library
local_id=$(local_library)
wait_until "the row" 10 library_row "$local_id"
wait_until "the scan" 30 scanned "$local_id"
wait_until "Next enabled" 10 is true enabled setupNext
fact "the folder shows as a library row" "$(yes_no library_row "$local_id")" yes
fact "the reason is gone" "$(yes_no shown setupReason)" no
shot folder-added

# YouTube Music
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
fact "the service shelf is on Home, the start page is not" "$(ask homeShelves | tr ' ' '\n' | grep '^serviceShelf:')" serviceShelf:mixes
shot ytm-added

# what goes online and what is kept: asked before anything new is sent, and answered by going on
setting() { rpc settings.get '{}' | jsonq "d['settings'].get('$1')"; }
next_to 1
fact "its choices start on" "$(checked choiceOnlineSearch) $(checked choiceSimilarArtists) $(checked choiceHistory) $(checked choiceSuggestions) $(checked choiceDiscord) $(checked choiceDiscordCover) $(checked choiceHideAI)" "true true true true true true true"
fact "reporting plays and skipping parts start off" "$(checked choiceReportPlays) $(checked choiceSkipNonMusic)" "false false"
shot online
clickrect choiceOnlineSearch
wait_until "the daemon to take the online search off" 10 is False setting onlineSearch
clickrect choiceOnlineSearch
wait_until "the daemon to take it on again" 10 is True setting onlineSearch

# the window getting the focus back leaves the scroll alone, Tab still brings the focused row into view
scrolled() { prop setupBody contentY; }
focus_is() { [ "$(ask focused | grep -c .)" = "$1" ]; }
read -r x y w h _ < <(ask rect setupBody)
read -r wx wy < <(winat)
pointer m "$((wx + x + 20))" "$((wy + y + h / 2))"
pointer w 20
settle 1
at=$(scrolled)
hyprctl dispatch 'hl.dsp.focus({workspace="2"})' >/dev/null
wait_until "the window to lose the focus" 10 focus_is 0
hyprctl dispatch 'hl.dsp.focus({workspace="1"})' >/dev/null
wait_until "the focus back" 10 focus_is 1
settle 1
fact "the focus coming back doesn't scroll" "$(scrolled)" "$at"
wtype -k Tab
settle 1
fact "Tab scrolls to the focused row" "$([ "$(scrolled)" != "$at" ] && echo yes || echo no)" yes

# Pages
next_to 2
# with hardly any other music, "YouTube Music home" is a row of Home and the rows it replaces and its page are not listed
wait_until "YouTube Music home on Home" 10 has_shelf serviceShelf:feed
row() { yes_no shown "$1"; }
# the shelf rows and whether the service's page is in the navigation
rows() { echo "$(row serviceShelf-feed) $(row serviceShelf-mixes) $(row shelf-newReleases) $(yes_no has_nav "library:$ytm_id")"; }
show_lists() {
    ask reveal addShelf >/dev/null
    settle 0.6
}
pointer_away() { pointer m 5 5; }
remove_library() {
    rpc libraries.remove "{\"library\":\"$1\"}" >/dev/null
    wait_until "the library removed" 30 is 0 libraries 'len([l for l in d if l["id"] == "'"$1"'"])'
}
add_local() {
    rpc libraries.add "{\"kind\":\"local\",\"name\":\"Music\",\"folders\":[\"$W/music\"]}" >/dev/null
    wait_until "the folder added" 30 has local_library
    local_id=$(local_library)
    wait_until "the scan" 60 scanned "$local_id"
}
add_ytm() {
    rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",$1}" >/dev/null
    wait_until "the YouTube Music library" 30 has ytm_library
    ytm_id=$(ytm_library)
}
fact "the switches are gone" "$(ask countObjects sourcePageSwitch | tr -d '\n') $(ask countObjects offer-feed | tr -d '\n')" "0 0"
pointer_away
show_lists
fact "8 other tracks: YouTube Music home listed, what it replaces and its page not" "$(rows)" "yes no no no"
fact "its note is the row's second line" "$(main_has "Replaces all individual YouTube Music shelves." && echo yes)" yes
shot pages-feed
remove_library "$local_id"
wait_until "the rows with YouTube Music alone" 10 has_shelf serviceShelf:feed
settle 0.6
shot pages-ytm-only

# a large library turns up while the pointer is on the list: nothing moves until it leaves
read -r x y w h _ < <(ask rect serviceShelf-feed)
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
for i in $(seq 1 100); do cp "$W/music/Test Artist/Test Album/1.flac" "$W/music/Test Artist/Test Album/copy$i.flac"; done
add_local
settle 1.5
fact "under the pointer the rows stay" "$(row serviceShelf-feed)" yes
pointer_away
gone_feed() { ! has_shelf serviceShelf:feed; }
wait_until "the usual shelves once the pointer left" 10 gone_feed
show_lists
fact "100 other tracks: the usual shelves and the page" "$(rows)" "no yes yes yes"
shot pages-large
rm "$W/music/Test Artist/Test Album"/copy*.flac
remove_library "$local_id"
add_local

# without an account the selected single shelves are rows
remove_library "$ytm_id"
: >"$W/ytm/anonymous"
add_ytm '"anonymous":true'
wait_until "the shelves without account" 20 has_shelf serviceShelf:trending
settle 1
show_lists
fact "without an account: single shelves, no YouTube Music home" "$(row serviceShelf-trending) $(row serviceShelf-new-releases) $(row serviceShelf-feed)" "yes yes no"
shot pages-anonymous
remove_library "$ytm_id"
rm "$W/ytm/anonymous"
ticket=$(rpc libraries.importSession "{\"kind\":\"ytmusic\",\"cookies\":\"$cookie\"}" | jsonq 'd["ticket"]')
add_ytm "\"session\":\"$ticket\""
wait_until "YouTube Music home again" 20 has_shelf serviceShelf:feed
settle 1
show_lists
fact "signed in again" "$(rows)" "yes no no no"

# X brings back in place what it replaced, and the page nobody touched
home_order() { ask homeShelves | tr ' ' '\n' | grep .; }
kept=$(home_order | grep -vx serviceShelf:feed)
clickunder serviceShelf-feed "Remove YouTube Music home"
wait_until "the replaced shelves" 10 shown serviceShelf-mixes
settle 0.6
fact "removed: the single shelves and the page are back" "$(rows)" "no yes yes yes"
fact "and every other shelf stays where it was" "$(home_order)" "$kept"
shot pages-removed
add_shelf() {
    clickrect addShelf
    settle 1.5
    wait_until "$1 in the shelf sheet" 10 pick_main "$1"
    settle 1
}
add_shelf "YouTube Music home"
wait_until "it in the list" 10 shown serviceShelf-feed
fact "added again, the page goes" "$(rows)" "yes no no no"
# added by hand, the page stays beside it
ask reveal addEntry >/dev/null
settle 0.5 150
clickrect addEntry
settle 1.5
fact "the sheet says the page is included" "$(main_has "Included in Home" && echo yes)" yes
ask sheetScroll + >/dev/null
settle 0.6
shot pages-entry-sheet
wait_until "the page in the entry sheet" 10 pick_main "YouTube Music"
settle 1
fact "the page added beside YouTube Music home" "$(rows)" "yes no no yes"
ask reveal playerLookRow >/dev/null
settle 0.6
shot pages
# the setup writes the defaults once: Home, Library, Favorites, Playlists, the libraries, the rest off; Home's shelves in the setup's order
nav_order() { ask navEntries | cut -d' ' -f1-5; }
fact "the rail starts with Home, Library, Favorites and Playlists" "$(nav_order | cut -d' ' -f1-4)" "page:home page:collection page:favorites page:playlists"
fact "the other pages are off" "$(ask shownEntries | tr ' ' '\n' | grep -c '^page:')" 4
clickunder page-favorites "Remove Favorites"
wait_until "Favorites to leave the list" 5 gone ask rect page-favorites
add_entry Favorites
wait_until "Favorites back in the rail" 10 has_nav page:favorites
fact "Add entry puts Favorites back in the list and the miniature" "$(yes_no shown page-favorites) $(ask previewKeys previewRail | tr ' ' '\n' | grep -c '^page:favorites$')" "yes 1"
fact "and the rail keeps its first entries" "$(nav_order | cut -d' ' -f1-2)" "page:home page:collection"

# Appearance, then Playback
next_to 5
fact "Normalize volume starts on Track" "$(prop replayGainRow currentIndex)" 1
clicknamed Album
wait_until "Album at the daemon" 10 is album replay_gain
fact "Album reaches the daemon" "$(replay_gain)" album
shot playback

# Finish
clickrect setupNext
wait_until "the welcome page" 15 shown welcomePage
settle 1
fact "the welcome art keeps its full size" "$(prop welcomePage fit)" 1
shot welcome
fact "Start playing is offered" "$(yes_no shown welcomeStart)" yes
clickrect welcomeStart
wait_until "the app" 20 shown pagePane
wait_until "the setup to end" 20 gone ask rect setupView
wait_until "the queue" 20 atleast 2 queue_length
fact "the app shows its first entry" "$(route | cut -d/ -f1)" "$(ask navEntries | cut -d' ' -f1 | cut -d: -f2)"
fact "Start playing fills the queue and stays paused" "$(status 'd["state"]') $([ "$(queue_length)" -ge 2 ] && echo queued) $(status 'd["track"] is not None')" "paused queued True"
shot app

# a restart shows no setup
restart_window
fact "no setup after a restart" "$(yes_no shown setupView)" no
fact "the app shows" "$(yes_no shown pagePane)" yes

# no QML warning, no cookie in a log
save_ui_log
# the portal has no color scheme in this session, and a window that closes lets its color bindings go one by one
fact "no QML warning" "$(sed -e 's/\x1b\[[0-9;]*m//g' -e '/Exiting due to IPC request/,/Launching config/d' "$W/out/ui.log" | grep -E 'WARN|ERROR' | grep -v -e "the desktop portal didn't report" | cut -c1-160)" ""
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
