# Press and hold the play button in the bar, the docked side panel and the full view: every transport button keeps its
# layout x, y, width and height through the press, the hold and after the release, so no neighbour ever moves.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}

# press CONTEXT: hold the play button for a while and compare every transport button's box with the one at rest
press() {
    local before boxes x y w h ox oy name sample
    before=$(ask transportBoxes)
    if [ "$(tr ';' '\n' <<<"$before" | grep -c .)" -lt 2 ]; then
        fail "$1: fewer than two transport buttons ($before)"
        return
    fi
    read -r name x y w h < <(tr ';' '\n' <<<"$before" | grep '^playPause ' | head -1)
    if [ -z "$x" ]; then
        fail "$1: no play button ($before)"
        return
    fi
    read -r ox oy < <(winat)
    pointer m "$((ox + ${x%.*} + ${w%.*} / 2))" "$((oy + ${y%.*} + ${h%.*} / 2))"
    sleep 0.3
    pointer d
    for sample in 0.05 0.15 0.4 0.8; do
        sleep "$sample"
        boxes=$(ask transportBoxes)
        [ "$boxes" = "$before" ] || fail "$1: held ${sample}s, boxes moved: '$before' became '$boxes'"
    done
    shot "pressplay-$1-held"
    pointer u
    settle 0.8 150
    boxes=$(ask transportBoxes)
    [ "$boxes" = "$before" ] || fail "$1: after release, boxes moved: '$before' became '$boxes'"
    fact "ok   $1: $(tr ';' '\n' <<<"$before" | wc -l) transport buttons held still"
    pointer m 5 5
    sleep 0.3
}

pointer m 1278 720
sleep 0.2
pointer m 1280 720
sleep 0.5
dp play "$W/music" >/dev/null
sleep 2
go home
settle 1
press floating
ui playerLook card
settle 1
press bar
ui element dock bar
settle 1.5
press side
ui element dock bar
settle 1
expand true
settle 1.5
press full
expand false

[ "$failed" = 0 ]
