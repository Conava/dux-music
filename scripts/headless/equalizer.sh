# headless-timeout: 300
# The equalizer on a private PipeWire: an imported headphone correction, a preset per output and an own preset, checked
# in the running filter chain, the level that reaches the output, and the settings card.
# Run as DMUSIC_BACKEND=builtin make headless SCENARIO=scripts/headless/equalizer.sh
facts="$W/out/facts.txt"
failed=0
note() { printf '%s\n' "$*" | tee -a "$facts"; }
fail() {
    note "FAIL $*"
    failed=1
}
node_id() { pw-cli ls Node | awk -v n="\"$1\"" '/^\s*id /{gsub(",","",$2); id=$2} $1 == "node.name" && $3 == n {print id; exit}'; }
linked() { pw-link -l | awk -v n="$1:" 'index($0, n) == 1 {getline; print $2; exit}' | cut -d: -f1; }
is_linked() { [ "$(linked "$1")" = "$2" ]; }
# control NAME: its value in the running chain
control() { pw-cli enum-params "$(node_id dmusic_eq)" Props 2>/dev/null | awk -v n="\"$1\"" '$1 == "String" && $2 == n {getline; print $2; exit}'; }
# is NAME VALUE: the control is within 0.01 of VALUE
is() { awk -v a="$(control "$1")" -v b="$2" 'BEGIN { exit !(a != "" && a - b < 0.01 && b - a < 0.01) }'; }
both() { is "a$1" "$2" && is "b$1" "$2"; }
# heard NAME VALUE: either copy has it, the one a change went to
heard() { is "a$1" "$2" || is "b$1" "$2"; }
saved() { python3 -I -c 'import json,sys; e=json.load(open(sys.argv[1]))["equalizer"]; print(eval(sys.argv[2], {"e": e}))' "$XDG_CONFIG_HOME/dmusic/settings.json" "$1"; }
eqset() { rpc settings.set "{\"equalizer\":$1}" >>"$facts" 2>&1; }
# level: RMS in dB of what reaches headless_a
level() {
    timeout 1.5 pw-record --target headless_a -P '{ stream.capture.sink = true }' --rate 48000 --channels 2 --format s16 "$W/level.wav" 2>/dev/null
    python3 -I - "$W/level.wav" <<'P'
import array, math, sys
data = open(sys.argv[1], "rb").read()
start = data.find(b"data") + 8
samples = array.array("h", data[start:start + (len(data) - start) // 2 * 2])
tail = samples[len(samples) // 2:]
rms = math.sqrt(sum(s * s for s in tail) / len(tail)) if tail else 0
print(round(20 * math.log10(rms / 32768), 2) if rms else -999)
P
}
daemon_gone() { ! ls "$socket_dir"/dmusic*.sock >/dev/null 2>&1; }

ffmpeg -loglevel error -f lavfi -i "sine=frequency=1000:sample_rate=48000:duration=240" -ac 2 "$W/tone.flac" || exit 1
printf 'Preamp: -1.0 dB\r\nFilter 1: ON PK Fc 1000 Hz Gain 12.0 dB Q 2.00\r\nFilter 2: ON LSC Fc 105 Hz Gain 4.0 dB Q 0.70\r\nFilter 3: ON HSC Fc 10000 Hz Gain -3.0 dB Q 0.70\r\n' >"$W/Arden HD 60 ParametricEQ.txt"

# mpv on the private sound server instead of the run's silent output: the built-in player has no equalizer
printf '#!/bin/sh\nexec /usr/bin/mpv --ao=pipewire "$@"\n' >"$W/bin/mpv"
wpctl set-default "$(node_id headless_a)"
dp quit >/dev/null
wait_until "the daemon to quit" 20 daemon_gone
DMUSIC_BACKEND=mpv DMUSIC_SHELL_DIR="$W/tree" dmusic-dev status >/dev/null 2>&1
wait_for_daemon || { echo "FAIL the daemon did not come back"; exit 1; }
dp play "$W/tone.flac" >/dev/null
wait_until "the tone to play" 20 is_linked dmusic headless_a
sleep 1
reference=$(level)
note "level without the equalizer: $reference dB"

note "import a correction with the equalizer on"
eqset '{"enabled":true}'
wait_until "the equalizer in the path" 20 is_linked dmusic_eq.play headless_a
dp equalizer import "$W/Arden HD 60 ParametricEQ.txt" >>"$facts" 2>&1 || fail "the import was refused"
wait_until "both copies to carry the correction" 20 both c0:Gain 12
both c1:Gain 4 || fail "the low shelf is missing from a copy"
both c2:Gain -3 || fail "the high shelf is missing from a copy"
both c0:Freq 1000 || fail "the frequency is wrong"
sleep 1
corrected=$(level)
note "level with +12 dB at the tone's frequency: $corrected dB, preamp $(control apre:Mult)"
awk -v a="$reference" -v b="$corrected" 'BEGIN { exit !(b <= a + 0.3 && b >= a - 1.5) }' || fail "the level moved from $reference to $corrected dB"

note "a band on top of the correction: still no louder"
eqset '{"bands":[0,0,0,0,0,9,0,0,0,0]}'
wait_until "the band to be set" 20 heard 5:Gain 9
sleep 1
banded=$(level)
note "level with +9 dB more at 1 kHz: $banded dB"
awk -v a="$reference" -v b="$banded" 'BEGIN { exit !(b <= a + 0.3 && b >= a - 1.5) }' || fail "the level moved from $reference to $banded dB"

note "a refused file changes nothing"
printf 'GraphicEQ: 20 -1.0; 21 -1.1\n' >"$W/graphic.txt"
dp equalizer import "$W/graphic.txt" >>"$facts" 2>&1 && fail "a GraphicEQ file was taken"
[ "$(saved 'e["correction"]["name"]')" = "Arden HD 60" ] || fail "the correction is not the imported one"

note "own preset"
# as long as a name gets
own="Late evening on the sofa with headphones"
eqset "{\"save\":\"$own\"}"
[ "$(saved 'e["own"]')" = "$own" ] || fail "the preset wasn't saved"

note "preset per output"
eqset '{"perOutput":true}'
rpc devices.select '{"outputs":["headless_b"]}' >>"$facts" 2>&1
wait_until "the equalizer on headless_b" 20 is_linked dmusic_eq.play headless_b
wait_until "headless_b to start with the shared sound" 20 both 5:Gain 9
dp equalizer import "$W/Arden HD 60 ParametricEQ.txt" >/dev/null 2>&1
eqset '{"correction":null,"preset":"bass"}'
wait_until "headless_b to drop the correction and take Bass boost" 20 heard 0:Gain 6
[ -z "$(control ac0:Gain)" ] || fail "headless_b still has the correction"
rpc devices.select '{"outputs":["headless_a"]}' >>"$facts" 2>&1
wait_until "headless_a to have its own sound" 20 both 5:Gain 9
wait_until "the correction back on headless_a" 20 both c0:Gain 12

note "the system default takes the sound of the sink it stands for"
rpc devices.select '{"outputs":["default"]}' >>"$facts" 2>&1
wait_until "the default's sound" 20 both c0:Gain 12
wpctl set-default "$(node_id headless_b)"
wait_until "headless_b's sound after the default moved" 20 heard 0:Gain 6
wait_until "playback to follow" 20 is_linked dmusic_eq.play headless_b
rpc devices.list '{}' | grep -o '"eqOutput":"[^"]*","eqOutputName":"[^"]*"' >>"$facts"
wpctl set-default "$(node_id headless_a)"
wait_until "headless_a's sound again" 20 both c0:Gain 12

note "the card"
# the window went with the first daemon
dmusic-dev show -c "$W/tree" >"$W/out/show.log" 2>&1 &
SHOW=$!
wait_for "the window" 30 ask route
ui pref settingsWindow '"inline"'
# card NAME: the Playback page scrolled to the equalizer
card() {
    ui settings playback
    settle 2
    set -- "$1" $(ask rect eqCorrectionRow)
    pointer "$(printf 'm %s %s\nw 8' "$(($(winat | cut -d' ' -f1) + 1200))" "$(($(winat | cut -d' ' -f2) + 700))")"
    settle 2
    shot "$1"
}
card 01-card
clicknamed "Preset actions" || fail "no preset menu button"
settle 2
shot 02-preset-menu
# the menu is a popup of its own: the second entry is Rename, by keyboard
wtype -k Down -k Down -k Return
settle 2
shot 03-rename
wtype -k Escape
settle 2
clicknamed "Preset actions" || fail "no preset menu button"
settle 2
wtype -k Down -k Down -k Down -k Return
settle 2
shot 04-delete
wtype -k Escape
settle 2
eqset "{\"delete\":\"$own\"}"
[ "$(saved 'e["presets"]')" = "{}" ] || fail "the deleted preset came back"
settle 2
shot 05-after-delete
grep -hE 'equalizer|eq\.conf' "$XDG_STATE_HOME"/dmusic/*.log 2>/dev/null | grep -iE 'warn|error' >>"$facts"

[ "$failed" = 0 ] || exit 1
echo "ok: equalizer"
