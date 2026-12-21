# YouTube Music set up from Home against the fake server (fakeytmusic.py): the default Home shows one setup card for
# the three service shelves, its X removes them all with Undo, its Log in opens Add library at Log in, a cookie on the
# clipboard signs in at once, Change and an empty clipboard open the paste step with its cookie guide collapsed,
# expanding and collapsing on a click, Open sign-in with Firefox as the browser that opens links waits for a sign-in
# there (with Cancel) and offers the session Firefox already holds (Use this session, or Sign in again, which waits for
# other cookies), a signed-in Firefox profile in the sandbox HOME signs in at once through Copy login, the Flatpak guide
# to browser access stays hidden while the daemon names its folders, the shelves fill behind the Add pages step,
# Discover switched off there stays off Home while the library is pinned and Search shows the YouTube Music group, the
# kind card then says Already added, the one account of the session shows as a row of its own, and no log holds the
# cookie. Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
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
filled() { [ "$(ask shelves | grep -c '^serviceShelf shown [1-9]')" = 3 ]; }
online_found() { ask props .searchGroup online | grep -q '"[^"]'; }
# titles of the shelves that carry the service's tag, in Home's order
tagged_titles() { python3 -I -c 'import json, sys
t, g = (json.loads(a) for a in sys.argv[1:])
print([x for x, y in zip(t, g) if y])' "$(ask props ShelfHeader title)" "$(ask props ShelfHeader tagText)"; }
# where the first service shelf sits in Home's layout, 1-based
layout_first_service() { ask homeShelves | tr ' ' '\n' | grep -n -m1 '^serviceShelf:' | cut -d: -f1; }
# a Python expression over the JSON list of `ask props TYPE PROP` as `d`
propq() { ask props "$1" "$2" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$3"; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
go home

# 1. one card for the three service shelves; its X removes all three, Undo brings them back
fact "Home holds the three service shelves" "$(services)" 3
fact "one of them draws, as the setup card" "$(services shown)" 1
fact "the setup card stands where the service shelves are" "$(ask shelves | sed -n "$(layout_first_service)p" | cut -d' ' -f1-3)" "serviceShelf shown 0"
fact "the service shelves follow continue and favorites" "$(ask homeShelves | tr ' ' '\n' | head -n "$(layout_first_service)" | grep -c '^\(continue\|favoriteTracks\)$')" 2
fact "one setup card" "$(cards)" 1
fact "no service shelf header shows" "$(propq ShelfHeader tagText '[t for t in d if t]')" "[]"
shot setup-card
clickrect serviceSetupRemove
wait_until "the Undo toast" 5 undo_shown
fact "the X removes the three service shelves" "$(services)" 0
fact "no card after the X" "$(cards)" 0
clicknamed Undo
services_are() { [ "$(services)" = "$1" ]; }
wait_until "Undo to bring the shelves back" 5 services_are 3
fact "Undo brings one card back" "$(cards)" 1

# 2. Log in opens Add library at its Log in step
clickrect serviceSetupLogIn
wait_until "the Log in step" 15 in_settings "Paste cookies"
fact "Log in skips the kind cards" "$(yes_no in_settings "Music folder")" no
fact "the Log in step offers a browser profile" "$(yes_no in_settings "Copy login from a browser")" yes
fact "the Flatpak guide to browser access stays hidden outside Flatpak" "$(yes_no in_settings "One-time setup to read a browser profile.")" no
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
wait_until "the options after Change" 10 in_settings "Copy login from a browser"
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
wait_until "the options after Back" 10 in_settings "Copy login from a browser"

# 5. Open sign-in with Firefox as the browser that opens links: signed out, it opens the page and waits, Cancel stops
#    that, a sign-in there finishes on its own; signed in, it signs in at once without opening the page
ff="$HOME/.mozilla/firefox"
mkdir -p "$ff/abc.default" "$XDG_CONFIG_HOME"
printf '[Profile0]\nName=default\nIsRelative=1\nPath=abc.default\nDefault=1\n' >"$ff/profiles.ini"
printf '[Default Applications]\nx-scheme-handler/https=firefox.desktop\n' >"$XDG_CONFIG_HOME/mimeapps.list"
# the window opens links through the first xdg-open on its PATH; this one only notes the address
printf '#!/bin/sh\necho "$1" >>"%s"\n' "$W/out/opened.txt" >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
# sign_in [SID]: the profile's cookie database, signed out without SID
sign_in() {
    python3 -I -c '
import sqlite3, sys, time
db = sqlite3.connect(sys.argv[1])
db.execute("CREATE TABLE IF NOT EXISTS moz_cookies (id INTEGER PRIMARY KEY, originAttributes TEXT NOT NULL DEFAULT \"\", name TEXT, value TEXT, host TEXT, path TEXT, expiry INTEGER, lastAccessed INTEGER, creationTime INTEGER, isSecure INTEGER, isHttpOnly INTEGER)")
db.execute("DELETE FROM moz_cookies")
exp = int(time.time()) + 86400
for n, v in (("SAPISID", "headless"), ("SID", sys.argv[2])) if sys.argv[2] else ():
    db.execute("INSERT INTO moz_cookies (originAttributes, name, value, host, path, expiry, isSecure, isHttpOnly) VALUES (\"\", ?, ?, \".youtube.com\", \"/\", ?, 1, 0)", (n, v, exp))
db.commit()
' "$ff/abc.default/cookies.sqlite" "${1:-}"
}
opened() { cat "$W/out/opened.txt" 2>/dev/null | wc -l; }
cancels=$(ask shown Cancel)
sign_in
ask press "Open sign-in in the browser" 0 >/dev/null
wait_until "the wait for Firefox" 10 in_settings "Waiting for sign-in in Firefox"
fact "signed out, the sign-in page opens" "$(opened)" 1
fact "the wait offers Cancel" "$(ask shown Cancel)" "$((cancels + 1))"
calm settings
shot open-waiting
ask press Cancel 0 >/dev/null
wait_until "Cancel to end the wait" 5 ask_is 0 shown "Waiting for sign-in in Firefox"
fact "Cancel keeps the dialog open" "$(yes_no in_settings "Paste cookies")" yes
ask press "Open sign-in in the browser" 0 >/dev/null
wait_until "the wait for Firefox again" 10 in_settings "Waiting for sign-in in Firefox"
sign_in "$sid"
wait_until "Signed in as Headless once Firefox signs in" 15 in_settings "Signed in as Headless, headless@example.com"
fact "the page opened once per wait" "$(opened)" 2
ask press Change 0 >/dev/null
wait_until "the options after Change" 10 in_settings "Copy login from a browser"
# signed in already: the session is offered, not taken; Sign in again opens the page and waits for other cookies
add_visible() { [ -n "$(ask rect addLibraryAdd)" ]; }
ask press "Open sign-in in the browser" 0 >/dev/null
wait_until "the found session offered" 15 in_settings "Use this session"
fact "a found session isn't taken at once" "$(yes_no add_visible)" no
fact "it offers the sign-in page too" "$(yes_no in_settings "Sign in again")" yes
fact "no page opens meanwhile" "$(opened)" 2
shot found-session
ask press "Sign in again" 0 >/dev/null
wait_until "the wait for a new sign-in" 10 in_settings "Waiting for sign-in in the browser"
fact "Sign in again opens the page" "$(opened)" 3
sleep 5
fact "the same session isn't taken while waiting" "$(yes_no add_visible)" no
# the page added an account to the session
touch "$W/ytm/switcher"
sign_in "${sid}2"
wait_until "the new sign-in" 20 add_visible
fact "a session with another account is taken, and lists it" "$(yes_no in_settings "3 accounts found")" yes
rm "$W/ytm/switcher"
shot open-signed
ask press Change 0 >/dev/null
wait_until "the options after Change" 10 in_settings "Copy login from a browser"
ask press "Open sign-in in the browser" 0 >/dev/null
wait_until "the found session offered again" 15 in_settings "Use this session"
ask press "Use this session" 0 >/dev/null
wait_until "Use this session to sign in" 15 add_visible
fact "Use this session signs in without the page" "$(opened)" 3
ask press Change 0 >/dev/null
wait_until "the options after Change" 10 in_settings "Copy login from a browser"

# 6. the signed-in Firefox profile signs in at once through Copy login
ask press "Copy login from a browser" 0 >/dev/null
wait_until "Signed in as Headless from the profile" 30 in_settings "Signed in as Headless, headless@example.com"
fact "the profile path shows no field" "$(yes_no in_settings "Cookie header from a signed-in browser request.")" no
shot signed-profile

# 7. Add: the shelves fill behind the Add pages step; Discover off leaves it off Home
ask press Add -1 >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the Add pages step" 15 in_settings "Home shelves"
wait_until "three filled service shelves before Done" 120 filled
fact "no setup card once the library exists" "$(cards)" 0
shot shelves-behind-offer
ask press Discover 0 >/dev/null
wait_until "Discover switched off" 5 ask_is 0 toggleOn Discover
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Home shelves"
fact "the library is pinned and shown" "$(ask navEntries | tr ' ' '\n' | grep -c "^library:$(library)\$")" 1
fact "the library shows in the navigation" "$([ "$(ask namedAll "YT Music" | grep -c .)" -ge 1 ] && echo yes)" yes
settle 2
fact "Home's service shelves" "$(services)" 2
fact "Home's service shelves by title" "$(tagged_titles)" "['New from followed artists', 'Mixes for you']"
fact "no Discover shelf" "$(propq ShelfHeader title '"Discover" in d')" False
fact "the service shelves carry the service's tag" "$(propq ShelfHeader tagText '[t for t in d if t]')" "['YouTube Music', 'YouTube Music']"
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
ask press "Add library" 0 >/dev/null
wait_until "the kind cards" 10 in_settings "Music folder"
fact "the YouTube Music card says Already added" "$(yes_no in_settings "Already added")" yes
shot already-added
wtype -k Escape
wait_until "Escape to close the dialog" 10 ask_is 0 shown "Music folder"

# 9. the cookie stays out of every log
save_ui_log
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
