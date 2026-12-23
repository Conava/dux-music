# shellcheck shell=bash
# Machine-wide slots for headless sessions, sourced by run.sh. Every session holds one of JOBS_MAX (default: a third of the CPU threads, at least 4)
# flock'ed slot files in $XDG_RUNTIME_DIR for as long as run.sh lives, whichever worktree or sweep it comes from, so
# two sweeps queue instead of overloading the machine and failing their frame-gap checks. A scenario with a
# "# headless-timing" line takes every slot. usage: take_slots SCENARIO_FILE
#
# A gate lock serializes takers: a session waits for a slot while holding the gate, so an "alone" run collecting all
# slots can't deadlock against another one holding some. After SLOT_HOLD seconds without getting them it gives back
# the gate and its slots, so others run meanwhile, and tries again; after SLOT_WAIT seconds it gives up and names the
# holders. Only run.sh may hold the descriptors (drop_slots), or a process it leaves behind keeps the slot.
default_slots() {
    local n=$(($(nproc) / 3))
    echo $((n < 4 ? 4 : n))
}
# slot_holders DIR: "PID command" of every process with a slot file open
slot_holders() {
    local fd pid
    for fd in /proc/[0-9]*/fd/*; do
        case $(readlink "$fd" 2>/dev/null) in "$1"/slot.*)
            pid=${fd#/proc/}
            pid=${pid%%/*}
            echo "$pid $(tr '\0' ' ' 2>/dev/null <"/proc/$pid/cmdline" | cut -c1-200)"
            ;;
        esac
    done | sort -u -n
}
# drop_slots: closes the slot descriptors, for a child that must not hold them
drop_slots() {
    local fd
    for fd in "${SLOT_FDS[@]}"; do exec {fd}>&-; done
}
take_slots() {
    local dir="${XDG_RUNTIME_DIR:-/tmp}/dmusic-headless" max=${JOBS_MAX:-$(default_slots)} want=1 i gate slot waited=
    local hold=${SLOT_HOLD:-60} limit=$((SECONDS + ${SLOT_WAIT:-3600})) until
    case $max in '' | *[!0-9]* | 0) max=$(default_slots) ;; esac
    mkdir -p "$dir" || return 0
    grep -q '^# headless-timing' "$1" && want=$max
    SLOT_FDS=()
    while :; do
        exec {gate}>"$dir/gate"
        if flock -w "$hold" "$gate"; then
            until=$((SECONDS + hold))
            while :; do
                for ((i = 0; i < max && ${#SLOT_FDS[@]} < want; i++)); do
                    exec {slot}>"$dir/slot.$i"
                    if flock -n "$slot"; then
                        SLOT_FDS+=("$slot")
                    else
                        exec {slot}>&-
                    fi
                done
                [ "${#SLOT_FDS[@]}" -ge "$want" ] && break
                [ "$SECONDS" -lt "$until" ] && [ "$SECONDS" -lt "$limit" ] || break
                if [ -z "$waited" ]; then
                    echo "headless: waiting for $((want - ${#SLOT_FDS[@]})) of $max slots; other sessions are running (JOBS_MAX=$max)" >&2
                    waited=1
                fi
                sleep 0.5
            done
        fi
        exec {gate}>&-
        [ "${#SLOT_FDS[@]}" -ge "$want" ] && break
        drop_slots
        SLOT_FDS=()
        if [ "$SECONDS" -ge "$limit" ]; then
            echo "headless: gave up waiting for $want of $max slots; held by:" >&2
            slot_holders "$dir" >&2
            return 1
        fi
        waited=1
        sleep $((RANDOM % 10 + 10))
    done
    [ -n "$waited" ] && echo "headless: got the slots after waiting" >&2
    return 0
}
