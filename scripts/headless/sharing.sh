# headless-timeout: 420
# A YouTube Music playlist of the account's own, against the fake server: adding a track it holds asks first (Escape
# adds nothing, Add anyway doubles it, Enter skips it), its menu opens Sharing, which changes who can see it, says that
# a link makes a private playlist unlisted, copies the link and withdraws it; someone else's playlist offers no
# sharing, and no log holds the link. Screenshots in dark and light. Needs YTM=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
source "$(dirname "$SCENARIO")/transfer.sh"
own=PLheadlessRoadMix00001
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "ytmusic"][0]')
listed() { [ "$(ask playlistId "Road Mix")" = "$lib:$own" ]; }
wait_until "the account's playlists" 120 listed
named() { [ -n "$(ask namedAll "$1")" ]; }
gone() { [ -z "$(ask namedAll "$1")" ]; }
# copies TRACK: how often the service's playlist holds it
copies() { ytstate "[v for _, v in d['playlists']['$own']['tracks']].count('$1')"; }
has_copies() { [ "$(copies "$1")" = "$2" ]; }
ask_to_add() {
    ui addToPlaylist "$lib:$own" "$lib" "$1"
    wait_until "the question about $1" 20 named "Add anyway"
    settle 1
}

# 1. the playlist holds headless102; it isn't loaded before the first add
ask_to_add headless102
shot sharing-duplicate-one
fact "nothing is sent while it asks" "$(copies headless102)" 1
wtype -k Escape
wait_until "Escape to close the question" 10 gone "Add anyway"
fact "Escape adds nothing" "$(copies headless102)" 1
ask_to_add headless102
clicknamed "Add anyway"
wait_until "the second copy" 20 has_copies headless102 2
ask_to_add headless102,headless401
shot sharing-duplicate-some
wtype -k Return
wait_until "the new track" 20 has_copies headless401 1
fact "Enter skips what is there, after Add anyway was clicked" "$(copies headless102)" 2
ui addToPlaylist "$lib:$own" "$lib" headless402
wait_until "a new track goes in unasked" 20 has_copies headless402 1
fact "no question for a new track" "$(named "Add anyway" && echo yes || echo no)" no

# 2. sharing, from the playlist's menu
privacy() { ytstate "d['playlists']['$own'].get('privacy', 'PRIVATE')"; }
privacy_is() { [ "$(privacy)" = "$1" ]; }
open_sharing() {
    page_menu
    fact "the menu offers Sharing" "$(click_menu "Sharing…")" true
    wait_until "the sharing dialog" 20 named "Create link"
    settle 1
}
ui open playlist "$lib:$own"
settle 2
open_sharing
shot sharing-private
clicknamed "Create link"
wait_until "the link" 30 named "Copy link"
settle 1
fact "the link made it unlisted" "$(privacy)" UNLISTED
shot sharing-linked
wl-copy nothing
clicknamed "Copy link"
settle 1
fact "Copy link puts it on the clipboard" "$(wl-paste --no-newline | grep -c 'jct=headlessInviteToken')" 1
clicknamed "Withdraw link"
wait_until "the link to be withdrawn" 30 named "Create link"
clicknamed Public
wait_until "public at the service" 30 privacy_is PUBLIC
settle 1
clicknamed "Create link"
wait_until "a new link" 30 named "Copy link"
fact "a public playlist stays public" "$(privacy)" PUBLIC
clicknamed Done
wait_until "the dialog to close" 10 gone "Copy link"
open_sharing
fact "the link isn't kept" "$(named "Copy link" && echo yes || echo no)" no
# the button used last must not take Enter the next time
wtype -k Return
settle 1
fact "Enter on a reopened dialog changes nothing" "$(privacy)" PUBLIC
named "Create link" || open_sharing
clicknamed Private
wait_until "private at the service" 30 privacy_is PRIVATE
wtype -k Escape
wait_until "Escape to close the dialog" 10 gone "Create link"

# 3. light
look light
open_sharing
shot sharing-private-light
wtype -k Escape
wait_until "the dialog to close" 10 gone "Create link"
ask_to_add headless102
shot sharing-duplicate-light
wtype -k Escape
settle 1
look dark

# 4. someone else's playlist
ui open playlist "$lib:PLheadlessSunday000001"
settle 2
page_menu
fact "no Sharing on someone else's playlist" "$(entries | grep -c 'Sharing…')" 0
shot sharing-others-menu
wtype -k Escape

fact "no log holds the invite link" "$(grep -rIl --exclude='*.png' headlessInviteToken "$W/out" "$XDG_STATE_HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
