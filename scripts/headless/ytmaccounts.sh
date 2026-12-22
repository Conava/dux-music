# headless-timeout: 540
# YouTube Music with several accounts in the session, against the fake server (fakeytmusic.py with its account
# switcher, where each account has its own likes, saved albums, followed artists, playlists, mixes and Home picks):
# after the sign-in the Log in step lists the three accounts (name, then email or handle, none checked, Add off with its
# reason) and choosing one enables Add and changes who "Signed in as" names; the library added from it acts as that account (its first sync reads
# the second account's library, and the daemon and the UI hold only its favorites, followed artists, playlists, mixes
# and picks); the library's page lists the accounts too; a like made while the service is unreachable waits in the
# queue, and choosing the brand account then sends its page id, never sends that like as the brand account, and
# replaces everything of the second account with the brand account's; choosing the first account again brings its
# own back; signing the library in again, through the sign-in window (fakebrowser.py) or a pasted cookie, keeps the
# account it acts as, or takes another one chosen there, which its page then names, and no log holds the cookie. Needs
# YTM=1.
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
sid="sidcanary$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
cookie="SAPISID=headless; SID=$sid"
brand=104000000000000000001
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
yes_no() { "$@" && echo yes || echo no; }
track_ids() { rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | jsonq '"headless401" in [t["id"] for t in d["tracks"]]'; }
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
has_brand_song() { [ "$(track_ids)" = True ]; }
no_brand_song() { [ "$(track_ids)" = False ]; }
config_is() { [ "$(libfield "[l['config'].get('accountIndex'), l['config'].get('accountPage')]")" = "$1" ]; }
# what the daemon holds of the library's account: favorite tracks, followed artists, playlists, the mixes shelf and
# the first recommended shelf
favorites() { rpc marks.favorites '{}' | jsonq "sorted(t['id'] for t in d.get('tracks') or [] if t['library'] == '$lib')"; }
followed() { rpc marks.favorites '{}' | jsonq "sorted(a['id'] for a in d.get('artists') or [] if a['library'] == '$lib')"; }
playlists() { rpc playlists.list "{\"library\":\"$lib\"}" | jsonq 'sorted(p["name"] for p in d or [])'; }
mixes() { rpc catalog.homeShelf "{\"library\":\"$lib\",\"id\":\"mixes\"}" | jsonq '[i["playlist"]["name"] for i in d["items"]]'; }
picks() { rpc catalog.recommendations "{\"library\":\"$lib\"}" | jsonq '[i["track"]["id"] for i in d[0]["items"]]'; }
daemon_view() { echo "$(favorites) $(followed) $(playlists) $(mixes) $(picks)"; }
# the albums and songs the library's page counts, as the daemon lists them
counts() { rpc browse.albums "{\"library\":\"$lib\"}" | jsonq '[len(d or []), sum(a.get("trackCount", 0) for a in d or [])]'; }
# what the UI holds: favorite tracks, playlists, the last mixes shelf, then the page's counts; ui_wanted is the same
# read from the daemon
ui_view() { ask accountView "$lib" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(d["favorites"], d["playlists"], d["mixes"], [d["albums"], d["songs"]])'; }
ui_wanted() { echo "$(favorites) $(playlists) $(mixes) $(counts)"; }
ui_follows() { [ "$(ui_view)" = "$(ui_wanted)" ]; }
daemon_is() { [ "$(daemon_view)" = "$1" ]; }
# shows Home, whose service shelves ask for the account's shelves, and then the library's page
look_around() {
    go home
    settle 2
    ui open library "$lib"
    settle 2
}
# try_until SECONDS CMD...: polls CMD until it succeeds or the time is up, and leaves the verdict to a fact
try_until() {
    local end=$((SECONDS + $1))
    shift
    until "$@" >/dev/null 2>&1 || [ "$SECONDS" -ge "$end" ]; do
        command sleep 0.5
    done
}
# account NAME WANTED: the daemon and the UI hold only that account's things once a switch settled
account() {
    try_until 90 daemon_is "$2"
    fact "the daemon holds the $1 account's likes, followed artists, playlists, mixes and picks" "$(daemon_view)" "$2"
    look_around
    try_until 30 ui_follows
    fact "the UI holds the $1 account's likes, playlists, mixes and counts" "$(ui_view)" "$(ui_wanted)"
    shot "account-$1"
}
want_second="['headless202'] ['UCheadlessViolet0003'] ['Second Picks'] ['Second Mix'] ['headless203', 'headless201']"
want_brand="['headless401'] ['UCheadlessCopper0002'] ['Brand Picks'] ['Brand Mix'] ['headless402', 'headless403']"
want_first="['headless201', 'headless301'] ['UCheadlessAurora0001'] ['Road Mix', 'Sunday Sessions'] ['Replay Mix', 'Discover Mix', 'My Mix 1', 'New Release Mix'] ['headless401', 'headless302', 'headless103', 'headless203']"
pending_file="$XDG_STATE_HOME/dmusic/pending-marks.json"
queued() { grep -q headless203 "$pending_file" 2>/dev/null; }
unavailable() { [ "$(libfield 'l.get("available")')" = False ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
touch "$W/ytm/switcher"

# 1. the Log in step lists the accounts of the session
ui settings libraries
settle 2
ask press "Add library" 0 >/dev/null
settle 1
ask press "YouTube Music" -1 >/dev/null
wait_until "the Log in step" 10 in_settings "Paste cookies"
wl-copy "$cookie"
ask press "Paste cookies" 0 >/dev/null
wait_until "the accounts of the session" 30 in_settings "Second Account"
fact "the first account shows its email" "$(yes_no in_settings "headless@example.com")" yes
fact "the brand account shows its handle" "$(yes_no in_settings "@headlessbrand")" yes
fact "the second account shows its email" "$(yes_no in_settings "second@example.com")" yes
settle 1
shot picker-signin
add_enabled() { [ "$(ask rect addLibraryAdd | cut -d' ' -f5)" = "$1" ]; }
fact "Add waits for a choice among several accounts" "$(ask rect addLibraryAdd | cut -d' ' -f5)" false
fact "it says why" "$(yes_no in_settings "Choose an account to continue.")" yes
fact "the top row counts the accounts instead of naming one" "$(yes_no in_settings "3 accounts found")" yes
fact "and names none as signed in" "$(yes_no in_settings "Signed in as Headless")" no
ask press "Second Account" 0 >/dev/null
wait_until "the second account chosen" 15 in_settings "Signed in as Second Account, second@example.com"
shot picker-signin-chosen
wait_until "Add to be enabled" 15 add_enabled true
fact "a choice enables Add" "$(ask rect addLibraryAdd | cut -d' ' -f5)" true
fact "and the reason goes" "$(yes_no in_settings "Choose an account to continue.")" no
settle 1
shot picker-signin-second

# 2. the library acts as the chosen account
ask press Add -1 >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
wait_until "the Add pages step" 15 in_settings "Home shelves"
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Home shelves"
fact "the library stores the account" "$(libfield "[l['config'].get('accountIndex'), l['config'].get('accountPage'), l['config'].get('username')]")" "[1, None, '@second']"
wait_until "the first sync" 120 synced
fact "its library was read as the second account" "$(ytstate 'sorted(d["session"]["songReads"])')" "['1']"
fact "no brand song" "$(track_ids)" False
shape=$(dp dev accountshape "$lib")
fact "the diagnostic asks AuthUser 0 and 1 and stops at 2" "$(grep -o 'accountItem=[0-9]' <<<"$shape" | tr '\n' ' ')$(grep -c '^AuthUser 2' <<<"$shape")" "accountItem=2 accountItem=1 1"
fact "the diagnostic leaks no name or email" "$(grep -c -e 'Second Account' -e 'example.com' -e "$brand" <<<"$shape")" 0
account second "$want_second"

# 3. the library's page lists them; a like waits for the service; the brand account replaces everything
ui settings "libraries/$lib"
wait_until "the accounts on the library page" 20 in_settings "Headless Brand"
fact "the page names the account the library acts as, with its email" "$(yes_no in_settings "Signed in as Second Account, second@example.com")" yes
settle 2
shot picker-library-page
touch "$W/ytm/down"
fact "a like while the service is down is taken" "$(rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless203\",\"favorite\":true}" | grep -c '"error"')" 0
fact "it waits in the queue" "$(yes_no queued)" yes
rm "$W/ytm/down"
# the brand account's songs wait, so what shows meanwhile can only be what the switch left
echo FEmusic_liked_videos >"$W/ytm/hold"
ask press "Headless Brand" 0 >/dev/null
wait_until "the brand account stored" 30 config_is "[0, '$brand']"
# nothing of the second account in the UI: its likes, albums and mixes
second_left() { ask accountView "$lib" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(sorted(set(d["favorites"]) & {"headless202"}) + sorted(set(d["albumIds"]) & {"MPREb_headlessSecondWind"}) + sorted(set(d["mixes"]) & {"Second Mix"}))'; }
nothing_left() { [ "$(second_left)" = "[]" ]; }
try_until 15 nothing_left
fact "the UI drops the second account's likes, albums and mixes at the switch" "$(second_left)" "[]"
rm "$W/ytm/hold"
wait_until "the brand account's song" 60 has_brand_song
fact "the brand account is stored with its page id" "$(libfield "[l['config'].get('accountIndex'), l['config'].get('accountPage')]")" "[0, '$brand']"
fact "requests carried the page id" "$(ytstate "'0:$brand' in d['session']['identities']")" True
wait_until "the page to follow" 20 in_settings "Signed in as Headless Brand"
settle 1
shot picker-library-brand
account brand "$want_brand"
fact "the waiting like left the queue" "$(yes_no queued)" no
fact "the brand account never got the second account's like" "$(ytstate "d['accounts']['0:$brand']['liked']")" "['headless401']"

# 4. back to the first account: the brand account's song is gone, the first account's things are back
ui settings "libraries/$lib"
wait_until "the accounts on the library page" 20 in_settings "Signed in as Headless Brand"
settle 1
ask press Headless 0 >/dev/null
wait_until "the brand account's song to go" 60 no_brand_song
fact "the first account is stored" "$(libfield "[l['config'].get('accountIndex'), l['config'].get('accountPage')]")" "[0, None]"
fact "its songs came back" "$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | jsonq '"headless202" in [t["id"] for t in d["tracks"]]')" True
account first "$want_first"

# 5. signing the library in again keeps the account it acts as: the sign-in names and applies the second account
ui settings "libraries/$lib"
wait_until "the accounts on the library page" 20 in_settings "Second Account"
settle 1
ask press "Second Account" 0 >/dev/null
wait_until "the second account stored" 60 config_is "[1, None]"
fact "the page names the chosen account while the switch still runs" "$(yes_no in_settings "Signed in as Second Account, second@example.com")" yes
try_until 90 daemon_is "$want_second"
# before the first sync ends lastScan is empty, and its end would look like a cleared library below
wait_until "the second account's sync" 120 synced
synced_before=$(libfield 'l.get("lastScan", 0)')
ask press Account 0 >/dev/null
wait_until "the library's sign-in" 15 in_settings "Sign in to YouTube Music"
ask press "Sign in to YouTube Music" 0 >/dev/null
wait_until "the sign-in window" 15 signin_window
window_signin "$cookie"
wait_until "the signed-in step" 30 in_settings Change
fact "the window still open is to be closed" "$(yes_no in_settings "Close the sign-in window")" yes
settle 1
fact "signing in again names the library's account, not the session's first" "$(ask shown "Signed in as Headless, headless@example.com")" 0
shot resignin-second
ask press Save -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown Change
# saving leaves the window to the user; its profile goes once it is closed
fact "saving leaves the sign-in window open" "$(yes_no signin_window | tail -1)" yes
window_close
no_profile() { [ "$(signin_profiles)" = 0 ]; }
wait_until "the closed window's profile to go" 15 no_profile
fact "the library still acts as the second account" "$(libfield "[l['config'].get('accountIndex'), l['config'].get('accountPage'), l['config'].get('username')]")" "[1, None, '@second']"
fact "nothing of it was cleared" "$(libfield 'l.get("lastScan", 0)')" "$synced_before"
fact "the daemon still holds the second account's things" "$(daemon_view)" "$want_second"

# another account chosen in the sign-in reaches the library's page behind it
ask press Account 0 >/dev/null
wait_until "the library's sign-in" 15 in_settings "Paste cookies"
wl-copy "$cookie"
ask press "Paste cookies" 0 >/dev/null
wait_until "the signed-in step" 30 in_settings Change
settle 1
ask press "Headless Brand" -1 >/dev/null
wait_until "the brand account chosen" 15 in_settings "Signed in as Headless Brand"
save_enabled() { [ "$(ask rect librarySignInSave | cut -d' ' -f5)" = true ]; }
wait_until "Save to be enabled" 15 save_enabled
ask press Save -1 >/dev/null
wait_until "the dialog to close" 30 ask_is 0 shown Change
wait_until "the brand account stored" 30 config_is "[0, '$brand']"
try_until 20 in_settings "Signed in as Headless Brand"
fact "the page follows an account chosen in the sign-in" "$(yes_no in_settings "Signed in as Headless Brand")" yes
settle 1
shot resignin-brand

# 6. the cookie stays out of every log
save_ui_log
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
