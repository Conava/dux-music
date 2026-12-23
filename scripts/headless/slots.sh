# shellcheck shell=bash
# Machine-wide slots for headless sessions, sourced by run.sh. Every session holds one of JOBS_MAX (default: a third of the CPU threads, at least 4)
# flock'ed slot files in $XDG_RUNTIME_DIR for as long as run.sh lives, whichever worktree or sweep it comes from, so
# two sweeps queue instead of overloading the machine and failing their frame-gap checks. A scenario with a
# "# headless-timing" line takes every slot. usage: take_slots SCENARIO_FILE
#
# A gate lock serializes takers: a session waits for a slot while holding the gate, so an "alone" run collecting all
# slots can't deadlock against another one holding some.
default_slots() {
    local n=$(($(nproc) / 3))
    echo $((n < 4 ? 4 : n))
}
take_slots() {
    local dir="${XDG_RUNTIME_DIR:-/tmp}/dmusic-headless" max=${JOBS_MAX:-$(default_slots)} want=1 got=0 i fd slot waited=
    case $max in '' | *[!0-9]* | 0) max=$(default_slots) ;; esac
    mkdir -p "$dir" || return 0
    grep -q '^# headless-timing' "$1" && want=$max
    exec {fd}>"$dir/gate"
    flock "$fd"
    SLOT_FDS=()
    while [ "$got" -lt "$want" ]; do
        for ((i = 0; i < max && got < want; i++)); do
            exec {slot}>"$dir/slot.$i"
            if flock -n "$slot"; then
                SLOT_FDS+=("$slot")
                got=$((got + 1))
            else
                exec {slot}>&-
            fi
        done
        [ "$got" -ge "$want" ] && break
        if [ -z "$waited" ]; then
            echo "headless: waiting for $((want - got)) of $max slots; other sessions are running (JOBS_MAX=$max)" >&2
            waited=1
        fi
        sleep 0.5
    done
    flock -u "$fd"
    exec {fd}>&-
    [ -n "$waited" ] && echo "headless: got the slots after waiting" >&2
    return 0
}
