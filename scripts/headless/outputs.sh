# shellcheck shell=bash
# Where headless runs keep their output, and the cleanup of what they leave behind, sourced by run.sh and sweep.sh.
# Only folders that hold the marker file, which these functions write, are ever deleted.
#
# cache root: ~/.cache/dmusic-headless/<worktree>/<scenario>/<time>-<pid>, with a `latest` link per scenario.
# Kept per scenario: the last 3 runs and the last failed one; anything older than 14 days goes. A folder with a file
# named `keep`, or younger than an hour, stays. Per worktree the last 5 sweep logs.
MARK=.dmusic-headless
output_root() { echo "${XDG_CACHE_HOME:-$HOME/.cache}/dmusic-headless"; }

# proc_id PID: PID and its start time, which tells a live process from a later one that got the same number
proc_id() {
    local stat
    stat=$(cat "/proc/$1/stat" 2>/dev/null) || return 1
    stat=${stat##*) }
    set -- "$1" $stat
    echo "$1 ${21}"
}
# owner_alive FILE: the process the marker file names still runs
owner_alive() {
    local pid start
    read -r pid start <"$1" 2>/dev/null || return 1
    [ -n "$start" ] && [ "$(proc_id "$pid" 2>/dev/null)" = "$pid $start" ]
}

# remove_tree DIR: deletes a folder of a run. The private runtime dir may still hold the document portal's and gvfs'
# mounts, and the Qt runtime's cache is read-only.
remove_tree() {
    local m
    for m in "$1"/rt/doc "$1"/rt/gvfs; do
        mountpoint -q "$m" 2>/dev/null && fusermount3 -uz "$m" 2>/dev/null
    done
    chmod -R u+w "$1" 2>/dev/null
    rm -rf --one-file-system "$1" 2>/dev/null
}

# stop_sandbox DIR: ends whatever still runs in a run's sandbox, told by the HOME the run gave it
stop_sandbox() {
    local f pids=() pid
    for f in /proc/[0-9]*/environ; do
        grep -qzxF "HOME=$1/home" "$f" 2>/dev/null || continue
        pid=${f#/proc/}
        pids+=("${pid%/environ}")
    done
    [ ${#pids[@]} = 0 ] && return
    kill "${pids[@]}" 2>/dev/null
    sleep 1
    for pid in "${pids[@]}"; do
        grep -qzxF "HOME=$1/home" "/proc/$pid/environ" 2>/dev/null && kill -9 "$pid" 2>/dev/null
    done
}

# Live folders in /tmp and linked binaries whose run.sh is gone.
remove_dead_runs() { # binary link dir
    local d pid
    for d in /tmp/dph.??????; do
        # an empty marker is a run that is writing it just now
        [ -O "$d" ] && [ -s "$d/$MARK" ] || continue
        owner_alive "$d/$MARK" && continue
        stop_sandbox "$d"
        remove_tree "$d"
    done
    for d in "$1"/*; do
        pid=${d##*/}
        case $pid in *[!0-9]*) continue ;; esac
        [ -s "$d/$MARK" ] && ! owner_alive "$d/$MARK" && rm -rf "$d"
    done
}

# old_enough DIR: not marked to be kept, and older than an hour
removable() { [ -f "$1/$MARK" ] && [ ! -e "$1/keep" ] && [ -n "$(find "$1" -maxdepth 0 -mmin +60)" ]; }

# prune_runs SCENARIO_DIR: the retention rules above for one scenario's runs
prune_runs() {
    local d n=0 failed=
    # names start with the time, so the reverse order is newest first
    while IFS= read -r d; do
        [ -d "$d" ] && [ -f "$d/$MARK" ] || continue
        n=$((n + 1))
        if [ -z "$failed" ] && [ -e "$d/failed" ]; then
            failed=1
        elif [ "$n" -le 3 ]; then
            :
        elif removable "$d"; then
            rm -rf --one-file-system "$d"
        fi
    done < <(find "$1" -mindepth 1 -maxdepth 1 -type d | sort -r)
}
# runs of any worktree that are older than 14 days, the removed worktrees' included
prune_old() {
    local d
    while IFS= read -r d; do
        removable "${d%/*}" && rm -rf --one-file-system "${d%/*}"
    done < <(find "$(output_root)" -mindepth 4 -maxdepth 4 -name "$MARK" -mtime +14 2>/dev/null)
    find "$(output_root)" -mindepth 1 -depth -type l ! -exec test -e {} \; -delete 2>/dev/null
    find "$(output_root)" -mindepth 1 -depth -type d -empty -delete 2>/dev/null
}
