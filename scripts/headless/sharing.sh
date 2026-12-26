# headless-timeout: 600
# A YouTube Music playlist of the account's own, against the fake server: adding a track it holds asks first (Escape
# adds nothing, Add anyway doubles it, Enter skips it), also from the Add to playlist dialog; overlapping adds are
# neither doubled nor lost, and another playlist doesn't wait for them; its menu opens Sharing, which changes who can see it, says that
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

said() { ask notices | grep -qF "$1"; }
asks() { ask notices >/dev/null && named "Add anyway"; }
held() { echo "VL$own" >"$W/ytm/holdread"; }
released() { rm -f "$W/ytm/holdread"; }

# 1. a new track dropped twice while the playlist, not loaded yet, is still being read: one add, and the second asks
held
ui addToPlaylist "$lib:$own" "$lib" headless401
ui addToPlaylist "$lib:$own" "$lib" headless401
settle 1
fact "a playlist being read says so" "$(said "Adding to “Road Mix”" && echo yes || echo no)" yes
shot sharing-reading
# the read being held holds up this playlist's adds only
side=$(rpc localPlaylists.create '{"name":"Side list"}' | jsonq 'd["id"]')
wait_until "the local playlist" 20 ask playlistId "Side list"
ui addToPlaylist ":$side" "$lib" headless401
on_side() { [ "$(rpc localPlaylists.get "{\"id\":\"$side\"}" | jsonq 'd["trackCount"]')" = 1 ]; }
fact "another playlist doesn't wait" "$(settle 2; on_side && echo yes || echo no)" yes
released
wait_until "the question about the second drop" 30 asks
settle 2
fact "the track was added once" "$(copies headless401)" 1
shot sharing-duplicate-one
wtype -k Escape
wait_until "Escape to close the question" 10 gone "Add anyway"
fact "Escape adds nothing" "$(copies headless401)" 1

# 1b. two drops that both ask: each gets its question, and neither is lost
ui addToPlaylist "$lib:$own" "$lib" headless102,headless402
ui addToPlaylist "$lib:$own" "$lib" headless203
wait_until "the first question" 20 asks
settle 1
shot sharing-duplicate-some
wtype -k Return
wait_until "the second question" 20 asks
fact "the first drop's new track went in" "$(copies headless402)" 1
fact "Enter skipped its held track" "$(copies headless102)" 1
settle 1
clicknamed "Add anyway"
wait_until "the second drop's copy" 20 has_copies headless203 2
ask_to_add headless102
wtype -k Return
wait_until "the question to close" 10 gone "Add anyway"
settle 1
fact "Enter skips, after Add anyway was clicked" "$(copies headless102)" 1
ui addToPlaylist "$lib:$own" "$lib" headless103
wait_until "a new track goes in unasked" 20 has_copies headless103 1
fact "no question for a new track" "$(named "Add anyway" && echo yes || echo no)" no

# 1c. the Add to playlist dialog, with the question on top of it: the album's tracks, some held already
album=MPREb_headlessFirstLight
ui open album "$lib:$album"
settle 2
page_menu
fact "the album offers Add to playlist" "$(click_menu "Add to playlist…")" true
wait_until "the playlist dialog" 20 named "Road Mix"
settle 1
before=$(ytstate "len(d['playlists']['$own']['tracks'])")
clicknamed "Road Mix"
wait_until "the question over the dialog" 20 asks
settle 1
shot sharing-dialog-question
wtype -k Escape
wait_until "Escape to close the question only" 10 gone "Add anyway"
fact "the playlist dialog stays" "$(named Done && echo yes || echo no)" yes
fact "nothing was added" "$(ytstate "len(d['playlists']['$own']['tracks'])")" "$before"
settle 1
shot sharing-dialog-escaped
clicknamed "Road Mix"
wait_until "the row asks again" 20 asks
settle 1
wtype -k Return
grown() { [ "$(ytstate "len(d['playlists']['$own']['tracks'])")" -gt "$before" ]; }
wait_until "the rest of the album" 20 grown
settle 2
fact "Enter added only what was missing" "$(copies headless102)" 1
shot sharing-dialog-added
clicknamed Done
wait_until "the playlist dialog to close" 10 gone Done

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
settle 1
shot sharing-withdrawn
says() { ask props StyledText text | grep -cF "$1"; }
fact "no link, no claim that one can add" "$(says "People with the link can add tracks.")" 0
# a link dies with the playlist turning private
clicknamed "Create link"
wait_until "a link again" 30 named "Copy link"
settle 1
clicknamed Private
wait_until "private at the service" 30 privacy_is PRIVATE
settle 2
fact "Private drops the link" "$(named "Copy link" && echo yes || echo no)" no
fact "and offers a new one" "$(named "Create link" && echo yes || echo no)" yes
# the service refuses the link and the way back
touch "$W/ytm/noedit"
clicknamed "Create link"
exposed() { said "may be unlisted now"; }
wait_until "the warning that it may be unlisted" 30 exposed
rm "$W/ytm/noedit"
settle 1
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

# 2b. the dialog and its link go with the library
open_sharing
clicknamed "Create link"
wait_until "a link to drop" 30 named "Copy link"
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":false}" >/dev/null
wait_until "the dialog to close with its library" 20 gone "Copy link"
settle 1
fact "no dialog is left" "$(named Done && echo yes || echo no)" no
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":true}" >/dev/null
wait_until "the playlists again" 120 listed
ui open playlist "$lib:$own"
settle 2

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
