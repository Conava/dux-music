# headless-timeout: 420
# YouTube Music refuses the connection while songs put in with Play next wait, against the fake server (its "block"
# file): the queue goes on with the next song of this device, which moves up so the three stay right behind it, the
# window says so once, as that song starts, and they play in order once the service answers again. Once when a song ends, once with the Next
# button. No song is lost or doubled. Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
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

# an installed yt-dlp has to be refused like the app's own requests
printf '#!/bin/sh\necho "ERROR: [youtube] Sign in to confirm you are not a bot" >&2\nexit 1\n' >"$W/bin/yt-dlp"
chmod +x "$W/bin/yt-dlp"

mkdir -p "$W/kept"
ffmpeg -loglevel error -f lavfi -i "sine=frequency=330:duration=95" -metadata title="Kitchen Light" -metadata artist="Home Tapes" \
    -metadata album="Kept" "$W/kept/1.flac" </dev/null
kept=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Kept\",\"folders\":[\"$W/kept\"]}" | jsonq 'd["id"]')
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
lib_of() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_lib() { [ -n "$(lib_of)" ]; }
wait_until "the YouTube Music library" 30 has_lib
lib=$(lib_of)
kept_song() { rpc browse.tracks "{\"library\":\"$kept\"}" | jsonq '(d if isinstance(d, list) else d["tracks"])[0]["id"]' 2>/dev/null; }
kept_read() { [ -n "$(kept_song)" ]; }
wait_until "the song of this device" 30 kept_read
own=$(kept_song)
# Keep playing would add songs behind the last one
rpc settings.set '{"autoContinue":"off"}' >/dev/null

refs() { # refs ID...: "kept" is the song of this device
    local out="" id
    for id in "$@"; do
        if [ "$id" = kept ]; then
            out+="{\"library\":\"$kept\",\"id\":\"$own\"},"
        else
            out+="{\"library\":\"$lib\",\"id\":\"$id\"},"
        fi
    done
    echo "[${out%,}]"
}
status() { rpc player.status '{}' | jsonq "$1"; }
playing() { status "'kept' if d['track']['library'] == '$kept' else d['track']['id']"; }
now_playing() { [ "$(status 'd["state"]')" = playing ] && [ "$(playing)" = "$1" ]; }
position_over() { [ "$(status "d['position'] > $1")" = True ]; }
queue() { rpc queue.list '{}' | jsonq "' '.join('kept' if i['track']['library'] == '$kept' else i['track']['id'] for i in d['items'])"; }
queue_is() { [ "$(queue)" = "$1" ]; }
player_calls() { ytstate 'd["calls"].get("player", 0)'; }
asked_since() { [ "$(player_calls)" -gt "$1" ]; }
said() { ask notices | grep -c "YouTube is blocking this connection. Playing other available songs for now."; }
said_times() { [ "$(said)" -ge "$1" ]; }
near_end() { rpc player.seek "{\"position\":$(status 'd["duration"] - 3')}" >/dev/null; }

# round NAME FIRST LATER LAST THREE... : how the first song gives way (end or next), the queue FIRST LATER kept LAST,
# and three songs put in with Play next
round() {
    local how=$1 first=$2 later=$3 last=$4 one=$5 two=$6 three=$7 calls notices
    local before="$first $one $two $three $later kept $last"
    local after="$first kept $one $two $three $later $last"
    rpc player.play "{\"tracks\":$(refs "$first" "$later" kept "$last"),\"index\":0}" >/dev/null
    wait_until "$how: the first song" 30 now_playing "$first"
    wait_until "$how: the first song to advance" 20 position_over 1
    notices=$(said)
    [ "$(ask panel)" = queue ] || element queue bar
    settle 1.5
    calls=$(player_calls)
    touch "$W/ytm/block"
    rpc queue.add "{\"tracks\":$(refs "$one" "$two" "$three"),\"next\":true}" >/dev/null
    fact "$how: Play next puts the three after the playing song" "$(queue)" "$before"
    # the lookup ahead of the next song is refused while the first one still plays
    wait_until "$how: the service to be asked and refuse" 20 asked_since "$calls"
    settle 5
    fact "$how: the first song still plays" "$(playing)" "$first"
    fact "$how: no message while it does" "$(($(said) - notices))" 0
    if [ "$how" = next ]; then
        clicknamed Next
    else
        near_end
    fi
    wait_until "$how: the song of this device" 20 now_playing kept
    wait_until "$how: the message" 15 said_times "$((notices + 1))"
    wait_until "$how: the queue with the message" 5 queue_is "$after"
    sleep 0.3
    shot "$how-refused"
    fact "$how: the song of this device moved up, the three behind it" "$(queue)" "$after"
    sleep 3
    fact "$how: said once" "$(($(said) - notices))" 1

    # the service answers again; it is asked at most every 10 s, and for the held song in the last minute
    rm "$W/ytm/block"
    sleep 11
    calls=$(player_calls)
    rpc player.seek '{"position":40}' >/dev/null
    wait_until "$how: the first of the three to be asked for" 20 asked_since "$calls"
    settle 2
    fact "$how: the song of this device still plays" "$(playing)" kept
    local song
    for song in "$one" "$two"; do
        if [ "$how" = next ]; then
            clicknamed Next
        else
            near_end
        fi
        wait_until "$how: $song to play" 30 now_playing "$song"
        wait_until "$how: $song to advance" 20 position_over 1
    done
    fact "$how: every song once, in this order" "$(queue)" "$after"
    fact "$how: said no more" "$(($(said) - notices))" 1
    shot "$how-after"
}

# each round needs songs nothing has looked up yet: a known address plays also while the service refuses
round end headless101 headless102 headless103 headless301 headless302 headless303
round next headless401 headless403 headless501 headless201 headless202 headless203
exit "$failed"
