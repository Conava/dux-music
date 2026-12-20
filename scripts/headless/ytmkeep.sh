# YouTube Music keeps its sign-in, against the fake server (fakeytmusic.py) with a library signed in from a Firefox
# profile in the sandbox HOME. A: a session cookie the service rotates is stored at once, a second rotation the
# once-a-minute limit holds back is stored when the daemon quits, and the daemon started again is signed in with it
# while the service refuses every older value. B: once the service refuses the stored session, a check takes the
# browser's newer session of the same account and the library stays signed in; a session of another account in the
# browser is left alone and the library asks to sign in again. No log, IPC event or reply holds a cookie value.
# Needs YTM=1.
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
# every cookie value is a canary the logs are searched for; facts print none of them
canary() { echo "$1$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"; }
sid_a=$(canary sidcanary)
sid_b=$(canary sidcanary)
sid_c=$(canary sidcanary)
ts_1=$(canary tscanary)
ts_2=$(canary tscanary)
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
# the sign-in as the daemon last found it: signed, its error code, or "" before its first check
signin() { libfield 'l.get("errorCode") or ("signed" if l.get("server") else "")'; }
checked() { [ -n "$(signin)" ]; }
# check: the daemon checks the library now and answers its sign-in
check() { rpc libraries.retry "{\"library\":\"$lib\"}" | jsonq 'd.get("errorCode") or ("signed" if d.get("server") else "")'; }
yes_no() { "$@" && echo yes || echo no; }
# stored VALUE: the library's session in the keyring holds VALUE
stored() { case "$(secret-tool lookup application io.github.conava.DuxMusic library "$lib" key cookies 2>/dev/null)" in *"$1"*) return 0 ;; esac; return 1; }
# seen VALUE: how many signed-in requests carried VALUE as __Secure-3PSIDTS
seen() { ytstate "d['session']['seen'].get('$1', 0)"; }
# asked SID: a signed-in request carried SID
asked() { [ "$(ytstate "d['session']['sids'].get('$1', 0) > 0")" = True ]; }
# soon CMD...: CMD succeeds within 10 s
soon() { for _ in $(seq 200); do "$@" && return 0; sleep 0.05; done; return 1; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
window_gone() { ! ask route; }
gone() { [ ! -e "/proc/$1" ]; }
ff="$HOME/.mozilla/firefox"
mkdir -p "$ff/abc.default"
printf '[Profile0]\nName=default\nIsRelative=1\nPath=abc.default\nDefault=1\n' >"$ff/profiles.ini"
# browser SID: the Firefox profile's cookie database holds the session SID
browser() {
    python3 -I -c '
import sqlite3, sys, time
db = sqlite3.connect(sys.argv[1])
db.execute("CREATE TABLE IF NOT EXISTS moz_cookies (id INTEGER PRIMARY KEY, originAttributes TEXT NOT NULL DEFAULT \"\", name TEXT, value TEXT, host TEXT, path TEXT, expiry INTEGER, lastAccessed INTEGER, creationTime INTEGER, isSecure INTEGER, isHttpOnly INTEGER)")
db.execute("DELETE FROM moz_cookies")
exp = int(time.time()) + 86400
for n, v in (("SAPISID", "headless"), ("SID", sys.argv[2])):
    db.execute("INSERT INTO moz_cookies (originAttributes, name, value, host, path, expiry, isSecure, isHttpOnly) VALUES (\"\", ?, ?, \".youtube.com\", \"/\", ?, 1, 0)", (n, v, exp))
db.commit()
' "$ff/abc.default/cookies.sqlite" "$1"
}
# follow_events: every event of the running daemon into out/events.jsonl, until it quits
follow_events() {
    python3 -I -c '
import glob, os, socket, sys
s = socket.socket(socket.AF_UNIX)
s.connect(sorted(glob.glob(os.environ["XDG_RUNTIME_DIR"] + "/dmusic*.sock"))[-1])
f = s.makefile("rwb")
f.write(b"{\"id\": 1, \"method\": \"subscribe\", \"params\": {}}\n")
f.flush()
for line in f:
    sys.stdout.buffer.write(line)
    sys.stdout.flush()
' >>"$W/out/events.jsonl" 2>/dev/null &
}
# restart: quits the window and the daemon, waits for the daemon's process to end, and starts the daemon hidden
restart() {
    local sock pid
    sock=$(ls "$XDG_RUNTIME_DIR"/dmusic-*.sock 2>/dev/null | head -1)
    pid=${sock##*dmusic-}
    pid=${pid%.sock}
    dp quit >/dev/null 2>&1
    wait_until "the window to quit" 20 window_gone
    wait_until "the daemon's process to end" 30 gone "$pid"
    DMUSIC_SHELL_DIR="$W/tree" dp status >/dev/null 2>&1
    wait_for_daemon
    follow_events
}
show_window() {
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 2
}
# library_page SHOT: the library's page, and whether it shows its sign-in as signed or expired
library_page() {
    ui settings "libraries/$lib"
    wait_until "the library's page" 30 in_settings "Remove library"
    if soon in_settings "Signed in as Headless, headless@example.com"; then echo signed; elif soon in_settings "Sign in again"; then echo expired; fi
    calm settings
    shot "$1"
}

follow_events
# 1. sign in from the Firefox profile
browser "$sid_a"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","browser":"firefox:abc.default"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
fact "the library keeps its browser profile" "$(libfield 'l["config"].get("browserProfile")')" firefox:abc.default
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
wait_until "the first sync" 120 synced
fact "signed in from the browser" "$(check)" signed

# 2. A: the service rotates __Secure-3PSIDTS twice within a minute and refuses every older value
echo "$ts_1" >"$W/ytm/rotate"
fact "the first rotation is taken" "$(check)" signed
wait_until "the first rotation in the keyring" 10 stored "$ts_1"
echo "$ts_2" >"$W/ytm/rotate"
fact "the second rotation is taken" "$(check)" signed
fact "the next request carries the second rotation" "$(check)/$([ "$(seen "$ts_2")" -ge 1 ] && echo yes)" signed/yes
fact "the second rotation waits for its minute" "$(yes_no stored "$ts_2")" no
carried=$(seen "$ts_2")
restart
fact "the rotation held back is stored at quit" "$(yes_no stored "$ts_2")" yes
wait_until "the first check after the restart" 60 checked
fact "after a restart the library is still signed in" "$(signin)" signed
fact "after a restart the service sees the last rotation" "$([ "$(seen "$ts_2")" -gt "$carried" ] && echo yes || echo no)" yes
show_window
fact "after a restart the page shows the sign-in" "$(library_page kept-after-restart)" signed

# 3. B: the service refuses the stored session; the browser holds a newer one of the same account
rm "$W/ytm/rotate"
browser "$sid_b"
printf '%s @headless Headless\n' "$sid_b" >"$W/ytm/accounts"
fact "the browser's newer session signs in again" "$(check)" signed
fact "the service saw the browser's newer session" "$(yes_no asked "$sid_b")" yes
fact "the browser's newer session is stored" "$(yes_no stored "$sid_b")" yes
fact "the page shows the renewed sign-in" "$(library_page renewed-from-browser)" signed

# 4. the browser now holds another account's session: it is never stored, the library asks to sign in again
browser "$sid_c"
printf '%s @other Other\n' "$sid_c" >"$W/ytm/accounts"
fact "another account in the browser leaves the sign-in expired" "$(check)" signInExpired
fact "the browser's session was asked about" "$(yes_no asked "$sid_c")" yes
fact "another account's session is not stored" "$(yes_no stored "$sid_c")/$(yes_no stored "$sid_b")" no/yes
fact "the page asks to sign in again" "$(library_page other-account-expired)" expired
printf '%s @headless Headless\n' "$sid_b" >"$W/ytm/accounts"
fact "the kept session signs in once the service takes it again" "$(check)" signed

# 5. no cookie value in any log, event or reply
save_ui_log
fact "events were followed" "$([ -s "$W/out/events.jsonl" ] && echo yes || echo no)" yes
fact "the library list holds no session" "$(rpc libraries.list '{}' | grep -c -e SAPISID -e sidcanary -e tscanary)" 0
fact "no log or event holds a cookie value" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid_a" -e "$sid_b" -e "$sid_c" -e "$ts_1" -e "$ts_2" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
