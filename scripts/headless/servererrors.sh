# A server library that sends errors where songs belong. A song without its file and a library whose music folder is
# unmounted are each named in a snackbar, a cached copy that holds an error goes away and the song plays from the server,
# and once the music is back it plays again. Needs SERVER=1; run it with both backends (DMUSIC_BACKEND=builtin).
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
missing="The file is missing on Server"
empty="Server has no music right now. Its music folder may be unavailable."

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
rpc settings.set '{"autoContinue":"off"}' >/dev/null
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
rm "$W/server/unmounted"
# the daemon keeps its answer about the empty library for ten seconds
sleep 11
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
play tr-1-1-3
wait_until "the song after the recovery" 30 playing tr-1-1-3
ask notices >>"$W/out/facts.txt"
exit $failed
