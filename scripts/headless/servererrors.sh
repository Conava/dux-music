# A server library that sends errors where songs belong. A song without its file and a library whose music folder is
# unmounted are each named in one snackbar, a second snackbar waits for the first, a cached copy that holds an error
# goes away and the song plays from the server, and once the music is back the playlists and the source's page are
# right again without reopening the window. Shots: servererrors-missing, servererrors-empty, servererrors-kept,
# servererrors-playlists, servererrors-source, servererrors-back, servererrors-page-empty, servererrors-page-back. A
# playlist page left open through an outage reads its songs once the music is back. Needs SERVER=1; run it with both backends (DMUSIC_BACKEND=builtin).
# headless-timeout: 500
failed=0
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
if [ -z "${SERVER:-}" ]; then
    fail "needs SERVER=1"
    exit 1
fi
rjq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
lib=$(rpc libraries.list '{}' | rjq '[l["id"] for l in d if l["kind"] == "subsonic"][0]')
status() { rpc player.status '{}' | rjq "$1"; }
play() { rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"$1\"}]}" >/dev/null; }
noticed() { ask notices | grep -Fxq "$1"; }
playing() { [ "$(status 'd["state"] == "playing" and not d["loading"] and d["track"]["id"] == "'"$1"'"')" = True ]; }
empty_notice() { [ "$(rpc libraries.list '{}' | rjq "any(n['code'] == 'libraryEmpty' for l in d if l['id'] == '$lib' for n in l['noticeCodes'])")" = "$1" ]; }
playlist_songs() { rpc playlists.list "{\"library\":\"$lib\"}" | rjq '"unread" if d is None else sum(p["trackCount"] for p in d)'; }
missing="The file is missing on Server"
empty="Server has no music right now. Its music folder may be unavailable."

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
rpc settings.set '{"autoContinue":"off"}' >/dev/null
songs=$(playlist_songs)
[ "$songs" -gt 0 ] || fail "the server playlist has no songs to begin with"

# Two snackbars in a row: the first stays.
ui toast "First message"
ui toast "Second message"
wait_until "the first message" 5 noticed "First message"
noticed "Second message" && fail "the second message took the first one's place at once"
wait_until "the second message" 10 noticed "Second message"

# A cached copy that holds the server's error goes away, and the song plays.
rpc cache.keep "{\"tracks\":[\"$lib:tr-1-1-1\"],\"keep\":true}" >/dev/null
kept() { [ "$(rpc cache.list "{\"library\":\"$lib\"}" | rjq 'len(d)')" = 1 ]; }
wait_until "the cached copy" 30 kept
copy=$(find "$XDG_CACHE_HOME/dmusic/tracks" -mindepth 2 -type f ! -name '*.part' -print -quit)
if [ -n "$copy" ]; then
    printf '%s' '{"subsonic-response":{"status":"failed","error":{"code":0,"message":"open /music/x.mp3: no such file or directory"}}}' >"$copy"
    play tr-1-1-1
    wait_until "the song from the server in place of its broken copy" 20 playing tr-1-1-1
    [ -f "$copy" ] && [ "$(head -c1 "$copy")" = "{" ] && fail "the broken copy is still there"
    rpc player.stop '{}' >/dev/null
else
    fail "no cached file found"
fi
rpc cache.keep "{\"tracks\":[\"$lib:tr-1-1-1\"],\"keep\":false}" >/dev/null

# A song without its file.
: >"$W/server/gone"
play tr-1-1-2
wait_until "the missing file's snackbar" 30 noticed "$missing"
settle 1
shot servererrors-missing
rm "$W/server/gone"

# The music folder is unmounted. The daemon asked a moment ago whether there is music and keeps that answer for ten
# seconds.
sleep 11
: >"$W/server/unmounted"
play tr-1-1-3
wait_until "the empty library's snackbar" 30 noticed "$empty"
settle 1
shot servererrors-empty
# A playlist change makes the window list the playlists again: it keeps the counts it has.
pl=$(rpc playlists.list "{\"library\":\"$lib\"}" | rjq 'd')
[ "$pl" = None ] || fail "the server without music still lists its playlists: $pl"
rpc playlists.update "{\"library\":\"$lib\",\"id\":\"pl-1\",\"name\":\"Server Mix\"}" >/dev/null
ui go playlists
settle 3
shot servererrors-kept
# Turning the source off and on has the window read it all while it is empty, as a window opened then does.
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":false}" >/dev/null
settle 2
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":true}" >/dev/null
wait_until "the source says it has no music" 30 empty_notice True
settle 3
shot servererrors-playlists
ui settings "libraries/$lib"
settle 2
shot servererrors-source
ui closeSettings
ui go playlists
settle 1

rm "$W/server/unmounted"
wait_until "the daemon noticing that the music is back" 100 empty_notice False
settle 4
# the playlists page as the window has it, not asked for again
shot servererrors-back
[ "$(playlist_songs)" = "$songs" ] || fail "the playlists aren't back"
play tr-1-1-3
wait_until "the song after the recovery" 20 playing tr-1-1-3
rpc player.stop '{}' >/dev/null
[ "$(ask notices | grep -Fxc "$empty")" = 1 ] || fail "the empty library was named more than once"
[ "$(ask notices | grep -Fxc "$missing")" = 1 ] || fail "the missing file was named more than once"

# A playlist page open through an outage, not asked for again by hand. Off and on so that its songs aren't held.
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":false}" >/dev/null
settle 2
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":true}" >/dev/null
ui go playlists
settle 5
title=$(rpc playlists.get "{\"library\":\"$lib\",\"id\":\"pl-1\"}" | rjq 'd["tracks"][0]["title"]')
: >"$W/server/unmounted"
ui open playlist "$lib:pl-1"
page_says() { [ "$(ask mainShown "$1")" -ge 1 ]; }
wait_until "the open page without its songs" 30 page_says "$empty"
settle 2
shot servererrors-page-empty
rm "$W/server/unmounted"
wait_until "the daemon noticing again that the music is back" 100 empty_notice False
wait_until "the open page reading its songs" 30 page_says "$title"
settle 2
shot servererrors-page-back
ask notices >>"$W/out/facts.txt"
exit $failed
