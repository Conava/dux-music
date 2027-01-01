# YouTube Music set up from Home against the fake server (fakeytmusic.py): the default Home shows one setup card for
# the service shelf, its X removes it with Undo, its Log in opens Add source at Log in, a cookie on the
# clipboard signs in at once, Change and an empty clipboard open the paste step with its cookie guide collapsed,
# expanding and collapsing on a click. Sign in to YouTube Music opens the sign-in window (fakebrowser.py): the row waits
# and says extensions are missing there, Cancel closes the window and deletes its profile, a window closed without a
# sign-in offers Try again, a sign-in there finishes on its own and asks to close the window until it is closed. A
# signed-in Firefox profile in the sandbox HOME signs in at once through Share a browser's login, the Flatpak guide to
# browser access stays hidden while the daemon names its folders, the shelf fills behind the Add pages step, Mixes for you
# switched off there stays off Home while the library is pinned and Search shows the YouTube Music group, the kind card
# then says Already added, the one account of the session shows as a row of its own, added without an account it offers
# its own shelves, and no log holds the cookie.
# Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
# SAPISID's value is the fake's secret, too common a word to search the logs for; SID carries one that is
sid="sidcanary$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
cookie="SAPISID=headless; SID=$sid"
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
yes_no() { "$@" && echo yes || echo no; }
# the home shelves of one type, or with "shown" only those that show
services() { ask shelves | grep -c "^serviceShelf${1:+ $1}"; }
cards() { ask countObjects serviceSetupCard; }
undo_shown() { [ -n "$(ask namedAll Undo)" ]; }
filled() { [ "$(ask shelves | grep -c '^serviceShelf shown [1-9]')" = 1 ]; }
online_found() { ask props .searchGroup online | grep -q '"[^"]'; }
# where the shelf that holds the setup card sits in Home's layout, 1-based
layout_card_shelf() { ask homeShelves | tr ' ' '\n' | grep -n -m1 '^serviceShelf:mixes' | cut -d: -f1; }
# a Python expression over the JSON list of `ask props TYPE PROP` as `d`
propq() { ask props "$1" "$2" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$3"; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
go home

# 1. the service shelves show as one setup card; its X removes it, Undo brings it back
fact "Home holds the service shelf" "$(services)" 1
fact "one of them draws, as the setup card" "$(services shown)" 1
fact "the setup card stands where the service shelves are" "$(ask shelves | sed -n "$(layout_card_shelf)p" | cut -d' ' -f1-3)" "serviceShelf shown 0"
fact "the service shelves follow continue and favorites" "$(ask homeShelves | tr ' ' '\n' | head -n "$(layout_card_shelf)" | grep -c '^\(continue\|favoriteTracks\)$')" 2
fact "one setup card" "$(cards)" 1
fact "no service shelf header shows" "$(propq ShelfHeader tagText '[t for t in d if t]')" "[]"
shot setup-card
clickrect serviceSetupRemove
wait_until "the Undo toast" 5 undo_shown
fact "the X removes the service shelves" "$(services)" 0
fact "no card after the X" "$(cards)" 0
clicknamed Undo
services_are() { [ "$(services)" = "$1" ]; }
wait_until "Undo to bring the shelf back" 5 services_are 1
fact "Undo brings one card back" "$(cards)" 1

# 2. Log in opens Add source at its Log in step
clickrect serviceSetupLogIn
wait_until "the Log in step" 15 in_settings "Paste cookies"
fact "Log in skips the kind cards" "$(yes_no in_settings "Music folder")" no
fact "the Log in step offers the sign-in window" "$(yes_no in_settings "Sign in to YouTube Music")" yes
fact "and sharing a browser's login, with what follows from it" "$(yes_no in_settings "Logging out in the browser also signs out Dux Music.")" yes
fact "the Flatpak guide to browser access stays hidden outside Flatpak" "$(yes_no in_settings "Restart Dux Music")" no
fact "the guide's folders for Firefox" "$(rpc libraries.browserFolders '{}' | jsonq '" ".join(next(i["folders"] for i in d if i["browser"] == "firefox" and i["source"] == "system"))')" "~/.mozilla/firefox xdg-config/mozilla/firefox"
calm settings
shot login-step

# 3. a cookie on the clipboard signs in at once
wl-copy "$cookie"
ask press "Paste cookies" 0 >/dev/null
wait_until "Signed in as Headless from the clipboard" 30 in_settings "Signed in as Headless, headless@example.com"
fact "the clipboard path shows no field" "$(yes_no in_settings "Cookie header from a signed-in browser request.")" no
wait_until "the single account as a row" 10 in_settings "headless@example.com"
add_enabled() { [ "$(ask rect addLibraryAdd | cut -d' ' -f5)" = true ]; }
wait_until "Add to be enabled" 10 add_enabled
fact "one account asks for no choice" "$(yes_no in_settings "Choose an account to continue.")" no
shot signed-clipboard

# 4. Change, then an empty clipboard, opens the paste step
ask press Change 0 >/dev/null
wait_until "the options after Change" 10 in_settings "Share a browser's login"
wl-copy --clear
ask press "Paste cookies" 0 >/dev/null
wait_until "the paste step" 10 in_settings "Cookie header from a signed-in browser request."
fact "an empty clipboard doesn't sign in" "$(yes_no in_settings "Signed in as Headless, headless@example.com")" no
guide_step="Press F12 and open the Network tab."
fact "the cookie guide starts collapsed outside Flatpak" "$(yes_no in_settings "$guide_step")" no
shot paste-step
ask press "How to get the cookies" 0 >/dev/null
wait_until "the cookie guide's steps" 5 in_settings "$guide_step"
fact "the cookie guide names the site" "$(yes_no in_settings "Sign in at music.youtube.com in a browser.")" yes
calm settings
shot paste-guide
ask press "How to get the cookies" 0 >/dev/null
guide_gone() { ! in_settings "$guide_step"; }
wait_until "the cookie guide's steps to leave" 5 guide_gone
ask press Back -1 >/dev/null
wait_until "the options after Back" 10 in_settings "Share a browser's login"

# 5. the sign-in window
waiting_text="Waiting for sign-in in Firefox"
note="Browser extensions aren't available in the sign-in window."
add_visible() { [ -n "$(ask rect addLibraryAdd)" ]; }
no_profile() { [ "$(signin_profiles)" = 0 ]; }
open_window() {
    ask press "$1" 0 >/dev/null
    wait_until "the sign-in window" 15 signin_window
    wait_until "the row to wait for it" 10 in_settings "$waiting_text"
}
cancels=$(ask shown Cancel)
open_window "Sign in to YouTube Music"
wait_until "the note on extensions" 5 in_settings "$note"
fact "the wait offers Cancel" "$(ask shown Cancel)" "$((cancels + 1))"
calm settings
shot window-waiting
ask press Cancel 0 >/dev/null
wait_until "Cancel to end the wait" 5 ask_is 0 shown "$waiting_text"
wait_until "the cancelled window's profile to go" 15 no_profile
fact "Cancel keeps the dialog open" "$(yes_no in_settings "Paste cookies")" yes
open_window "Sign in to YouTube Music"
window_close
wait_until "the closed window reported" 15 in_settings "Sign-in window closed"
fact "a closed window offers another try" "$(yes_no in_settings "Try again")" yes
fact "and its profile is gone" "$(signin_profiles)" 0
shot window-closed
open_window "Try again"
window_signin "$cookie"
wait_until "Signed in as Headless from the window" 30 in_settings "Signed in as Headless, headless@example.com"
fact "the window still open is to be closed" "$(yes_no in_settings "Close the sign-in window")" yes
wait_until "Add to be enabled after the window" 10 add_enabled
calm settings
shot window-signed
window_close
wait_until "the hint to leave with the window" 15 ask_is 0 shown "Close the sign-in window"
wait_until "the signed-in window's profile to go" 15 no_profile
fact "the sign-in stays" "$(yes_no add_visible)" yes
ask press Change 0 >/dev/null
wait_until "the options after Change" 10 in_settings "Share a browser's login"

# 6. a signed-in Firefox profile signs in at once through Share a browser's login
ff="$HOME/.mozilla/firefox"
mkdir -p "$ff/abc.default"
printf '[Profile0]\nName=default\nIsRelative=1\nPath=abc.default\nDefault=1\n' >"$ff/profiles.ini"
python3 -I -c '
import sqlite3, sys, time
db = sqlite3.connect(sys.argv[1])
db.execute("CREATE TABLE moz_cookies (id INTEGER PRIMARY KEY, originAttributes TEXT NOT NULL DEFAULT \"\", name TEXT, value TEXT, host TEXT, path TEXT, expiry INTEGER, lastAccessed INTEGER, creationTime INTEGER, isSecure INTEGER, isHttpOnly INTEGER)")
for n, v in (("SAPISID", "headless"), ("SID", sys.argv[2])):
    db.execute("INSERT INTO moz_cookies (originAttributes, name, value, host, path, expiry, isSecure, isHttpOnly) VALUES (\"\", ?, ?, \".youtube.com\", \"/\", ?, 1, 0)", (n, v, int(time.time()) + 86400))
db.commit()
' "$ff/abc.default/cookies.sqlite" "$sid"
ask press "Share a browser's login" 0 >/dev/null
wait_until "Signed in as Headless from the profile" 30 in_settings "Signed in as Headless, headless@example.com"
fact "the profile path shows no field" "$(yes_no in_settings "Cookie header from a signed-in browser request.")" no
fact "and no window to close" "$(yes_no in_settings "Close the sign-in window")" no
shot signed-profile

# 7. Add: the shelf fills behind the Add pages step. With 100 other tracks "YouTube Music home" starts off; Mixes for
# you off leaves it off Home
for i in $(seq 1 100); do cp "$W/music/Test Artist/Test Album/1.flac" "$W/music/Test Artist/Test Album/copy$i.flac"; done
many_tracks() { [ "$(rpc libraries.list '{}' | jsonq '[l["trackCount"] for l in d if l["kind"] == "local"][0]')" -ge 100 ]; }
wait_until "100 local tracks" 60 many_tracks
ask press Add -1 >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the Add pages step" 15 in_settings "Home shelves"
wait_until "the filled service shelf before Done" 120 filled
fact "the step says these are recommendations" "$(yes_no in_settings "Recommended changes")" yes
fact "no setup card once the library exists" "$(cards)" 0
shot shelves-behind-offer
offer_switches() { echo "$(ask toggleOn "YouTube Music home") $(ask toggleOn "Mixes for you") $(ask toggleOn "New from followed artists") $(ask toggleOn "Source page")"; }
fact "YouTube Music home starts off, the others on" "$(offer_switches)" "0 1 1 1"
fact "it says what it replaces" "$(ask shown "Replaces all individual YouTube Music shelves.")" 1
ask press "YouTube Music home" 0 >/dev/null
wait_until "YouTube Music home switched on" 5 ask_is 1 toggleOn "YouTube Music home"
fact "on, the others are off" "$(offer_switches)" "1 0 0 0"
fact "with their reasons" "$(ask shown "Included in YouTube Music home") $(ask shown "Included in Home")" "2 1"
calm settings
shot offer-feed-on
ask press "YouTube Music home" 0 >/dev/null
wait_until "YouTube Music home switched off" 5 ask_is 0 toggleOn "YouTube Music home"
fact "off again, the others are as before" "$(offer_switches)" "0 1 1 1"
ask press "Mixes for you" 0 >/dev/null
wait_until "Mixes for you switched off" 5 ask_is 0 toggleOn "Mixes for you"
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Home shelves"
fact "the library is pinned and shown" "$(ask navEntries | tr ' ' '\n' | grep -c "^library:$(library)\$")" 1
fact "the library shows in the navigation" "$([ "$(ask namedAll "YT Music" | grep -c .)" -ge 1 ] && echo yes)" yes
settle 2
fact "no service shelf on Home" "$(ask homeShelves | tr ' ' '\n' | grep -c '^serviceShelf:')" 0
fact "no Mixes for you shelf" "$(propq ShelfHeader title '"Mixes for you" in d')" False
shot home-done
ui closeSettings
settle 1
ui go search
settle 1
ui focusSearch
wtype night
wait_until "the YouTube Music search results" 30 online_found
settle 1
fact "the online groups carry the library's name" "$(ask props ShelfHeader tagText | grep -c '"YouTube Music"')" 1
shot search-group

# 8. the kind allows one library
ui settings libraries
settle 2
ask press "Add source" 0 >/dev/null
wait_until "the kind cards" 10 in_settings "Music folder"
fact "the YouTube Music card says Already added" "$(yes_no in_settings "Already added")" yes
shot already-added
wtype -k Escape
wait_until "Escape to close the dialog" 10 ask_is 0 shown "Music folder"

# 9. added without an account, the step offers what works signed out, preselected for someone with little else
rm "$W/music/Test Artist/Test Album"/copy*.flac
few_tracks() { [ "$(rpc libraries.list '{}' | jsonq '[l["trackCount"] for l in d if l["kind"] == "local"][0]')" -lt 100 ]; }
wait_until "few local tracks again" 60 few_tracks
rpc libraries.remove "{\"library\":\"$(library)\"}" >/dev/null
no_library() { ! has_library; }
wait_until "the library removed" 30 no_library

# adding it to a Home that already shows two of its shelves leaves them as they are
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}},{"type":"serviceShelf","options":{"shelf":"mixes","layout":"grid"}},{"type":"suggested","options":{"shelf":"newReleases","layout":"list"}}]}}'
own_shelves() { ask homeLooks | tr ' ' '\n' | grep -v ':feed:'; }
before=$(own_shelves)
ui addLibrary ytmusic
wait_until "Paste cookies" 15 in_settings "Paste cookies"
wl-copy "$cookie"
ask press "Paste cookies" 0 >/dev/null
wait_until "signed in again" 30 in_settings "Signed in as Headless, headless@example.com"
wait_until "Add to be enabled again" 10 add_enabled
ask press Add -1 >/dev/null
wait_until "the recommended changes again" 30 in_settings "Recommended changes"
wait_until "YouTube Music home preselected" 10 ask_is 1 toggleOn "YouTube Music home"
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Home shelves"
fact "YouTube Music home is added" "$(ask homeLooks | tr ' ' '\n' | grep -c ':feed:')" 1
fact "the shelves already there keep their style and order" "$(own_shelves)" "$before"
ui closeSettings
# its first sync and the shelves' requests end before it goes
synced() { [ "$(rpc libraries.list '{}' | jsonq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
wait_until "its first sync" 60 synced
settle 3
rpc libraries.remove "{\"library\":\"$(library)\"}" >/dev/null
wait_until "the library removed again" 30 no_library
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}}]}}'
: >"$W/ytm/anonymous"
ui addLibrary ytmusic
wait_until "the option without account" 15 in_settings "Without account"
ask press "Without account" 0 >/dev/null
wait_until "the recommended changes" 30 in_settings "Recommended changes"
anon_switches() { echo "$(ask toggleOn "YouTube Music home") $(ask toggleOn "New releases") $(ask toggleOn "Trending") $(ask toggleOn "Song mixes") $(ask toggleOn "Throwback") $(ask toggleOn "Mixes for you") $(ask toggleOn "New from followed artists")"; }
fact "signed out: the feed shelf off, the others on, nothing that needs an account" "$(anon_switches)" "0 1 1 1 1 -1 -1"
calm settings
shot offer-anonymous
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Home shelves"
fact "its shelves are on Home" "$(ask homeShelves | tr ' ' '\n' | grep -c '^serviceShelf:\(new-releases\|trending\)$') $(ask homeShelves | tr ' ' '\n' | grep -c '^recommendation$')" "2 3"
ui closeSettings
go home
settle 3
shot home-anonymous

# 10. the cookie stays out of every log
save_ui_log
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
