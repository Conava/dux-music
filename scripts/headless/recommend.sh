# headless-online-notice
# headless-timeout: 540
# Recommendations and the switches for what is recorded and sent (YTM=1): an installation from before the switches is
# asked once and nothing is confirmed until the notice closes; the page Online services and data dark, light and narrow,
# its one switch turning off everything online and bringing back only what was on, each switch reaching the daemon.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))' "$1"; }
query() {
    python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=10)
print("\n".join(" ".join(str(c) for c in r) for r in db.execute(sys.argv[2])))' "$XDG_DATA_HOME/dmusic/history.db" "$1"
}
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 1.5
}
setting() { rpc settings.get '{}' | jsonq "d['settings'].get('$1')"; }
setting_is() { [ "$(setting "$1")" = "$2" ]; }
seen() { rpc services.seen '{}' | jsonq 'd["seen"]'; }
shown() { [ -n "$(ask rect "$1")" ]; }
gone() { ! shown "$1"; }
checked() { ask objectProp "$1" checked | tr -d '\n'; }
providers_on() { rpc lyrics.providers '{}' | jsonq 'sum(p["enabled"] for p in d if p["id"] != "server")'; }
[ -n "${YTM:-}" ] || { echo "run with YTM=1"; exit 1; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1300 900
ui pref settingsWindow '"inline"'

# 1. the one-time notice
wait_until "the notice" 15 shown choiceSimilarArtists
expect "nothing is confirmed while the notice shows" "$(seen)" False
expect "no YouTube Music row without its library" "$(ask rect choiceReportPlays)" ""
shot notice
clicknamed Done
wait_until "the notice to go" 10 gone choiceSimilarArtists
expect "closing the notice confirms it" "$(seen)" True

ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null

# 2. the settings page
ui settings online
wait_until "the page" 10 shown allOnlineRow
wait_until "the rows of the YouTube Music library" 20 shown onlineSearchRow
settle 1
shot settings-dark
expect "plays to YouTube Music start off" "$(checked reportPlaysRow)" false
providers=$(providers_on)
clickrect allOnlineRow
wait_until "everything online to go off" 10 setting_is similarArtistsOnline False
settle 1
shot settings-off
for key in artistInfoOnline similarArtistsOnline onlineSearch discordPresence reportPlays; do
    expect "$key with online services off" "$(setting "$key")" False
done
expect "lyrics providers with online services off" "$(providers_on)" 0
expect "lyrics files still show" "$(setting lyrics)" True
expect "the history is still recorded" "$(setting recordHistory)" True
expect "a row says it can't be used" "$(ask rect similarArtistsRow | awk '{print $5}')" false
clickrect allOnlineRow
wait_until "what was on to come back" 10 setting_is similarArtistsOnline True
settle 1
expect "the lyrics providers are back" "$(providers_on)" "$providers"
expect "what was off stays off" "$(setting reportPlays) $(setting discordPresence)" "False False"

clickrect recordHistoryRow
wait_until "the history to stop" 10 setting_is recordHistory False
expect "suggestion activity needs the history" "$(ask rect recordSuggestionsRow | awk '{print $5}')" false
clickrect recordHistoryRow
wait_until "the history to go on" 10 setting_is recordHistory True

look light
settle 1
shot settings-light
resize 480 900
shot settings-narrow
resize 1300 900
look dark

[ "$failed" = 0 ]
