# headless-timing: frame gaps while the setup's lists scroll, which a loaded machine fails; runs alone
# headless-nolib
# The first-run setup's Interface step: the wheel scrolls the lists under the end fade, down and back, with no frame gap
# over GAP_MAX (default 80 ms). The wheel turns come from one process, since separate ui calls pause in between.
failed=0
GAP_MAX=${GAP_MAX:-80}
read -r w h < <(ask defaultSize)
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=$w,y=$h})" >/dev/null
shown() { [ -n "$(ask rect "$1")" ]; }
next_enabled() { [ "$(ask rect setupNext | awk '{print $5}')" = true ]; }
on_interface() { ask_is 1 objectProp setupView shown; }
wait_until "the setup" 30 shown setupView
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Test\",\"folders\":[\"$W/music\"]}" >/dev/null
wait_until "Next enabled" 30 next_enabled
clickrect setupNext
wait_until "the Interface step" 10 on_interface
settle 2 500
read -r x y w h _ < <(ask rect interfaceLists)
read -r wx wy < <(winat)
pointer m $((wx + x + w / 2)) $((wy + y + h / 2))
settle 0.5 150
ui timedFrom main
pointer "$(for turn in 1 -1; do for _ in $(seq 24); do printf 'w %s\ns 30\n' "$turn"; done; done)"
# the turns themselves take 1.44 s
sleep 2
frames=$(ask timedStop)
worst=$(tr ' ' '\n' <<<"$frames" | sort -n | tail -1)
echo "$frames" >"$W/out/scroll.frames"
[ "$(wc -w <<<"$frames")" -gt 10 ] || { echo "FAIL the lists did not scroll: $(wc -w <<<"$frames") frames" | tee -a "$W/out/facts.txt"; failed=1; }
within "the setup's lists scrolling" "$worst" "$GAP_MAX"
shot scrolled
[ "$failed" = 0 ]
