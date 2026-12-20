# headless-timeout: 120
# With the volume on "system", a change made outside the app (here wpctl on the private sound server, like the shell's
# volume keys) reaches the player's volume and mute, and a new default output with another volume is picked up too.
# The private pulse server is stopped first: the watcher must work with PipeWire's own tools only.
# Run as DMUSIC_BACKEND=builtin make headless SCENARIO=scripts/headless/sysvol.sh
failed=0
kill "$PULSE_PID"
wait "$PULSE_PID" 2>/dev/null
pactl info >/dev/null 2>&1 && { echo "FAIL pactl still answers"; exit 1; }
fail() {
    echo "FAIL $1"
    failed=1
}
vol() { dp status --json 2>/dev/null | python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(round(d["volume"]), d["muted"])'; }
is_vol() { [ "$(vol)" = "$1" ]; }
sink() { pw-cli ls Node | awk -v n="$1" '/^\s*id /{gsub(",","",$2); id=$2} $0 ~ "node.name = \"" n "\"" {print id; exit}'; }

rpc settings.set '{"volumeTarget":"system"}' >/dev/null
wait_until "the volume to follow the sound server" 10 is_vol "100 False"

wpctl set-volume @DEFAULT_AUDIO_SINK@ 0.40
wait_until "the volume 40 from outside" 10 is_vol "40 False"
wpctl set-mute @DEFAULT_AUDIO_SINK@ 1
wait_until "the mute from outside" 10 is_vol "40 True"
wpctl set-mute @DEFAULT_AUDIO_SINK@ 0

wpctl set-volume "$(sink headless_b)" 0.70
wpctl set-default "$(sink headless_b)"
wait_until "the volume of the new default output" 10 is_vol "70 False"

[ "$failed" = 0 ] || exit 1
echo "ok: sysvol"
