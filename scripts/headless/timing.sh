# shellcheck shell=bash
# Sourced by run.sh for a scenario marked "# headless-timing". A frame gap or a late reaction can come from the machine
# instead of the app, so a run whose only failures are timing limits is run again. A limit counts as missed when the
# same check misses it in both runs, and both numbers are printed. lib.sh's `within` writes the lines read here.
# measure_twice SCENARIO
measure_twice() {
    local log first second rc name before after failed=0
    log=$(mktemp -d /tmp/dphr.XXXXXX) || return 1
    HEADLESS_ONCE=1 "$here/run.sh" "$1" 2>&1 | tee "$log/1"
    rc=${PIPESTATUS[0]}
    first=$(sed -n 's/^output: //p' "$log/1" | tail -1)
    if [ "$rc" = 0 ] || ! only_timing "$log/1" "$first"; then
        rm -rf "$log"
        return "$rc"
    fi
    echo "timing: a limit was missed, measuring again"
    HEADLESS_ONCE=1 "$here/run.sh" "$1" 2>&1 | tee "$log/2"
    rc=${PIPESTATUS[0]}
    second=$(sed -n 's/^output: //p' "$log/2" | tail -1)
    if [ "$rc" != 0 ] && ! only_timing "$log/2" "$second"; then
        rm -rf "$log"
        return "$rc"
    fi
    while IFS= read -r name; do
        before=$(grep -F "timing $name: " "$first/facts.txt" | head -1)
        after=$(grep -F "timing $name: " "$second/facts.txt" | head -1)
        echo "timing $name"
        echo "  first:  ${before#*: }"
        echo "  second: ${after#*: }"
        case $after in "ok "*) ;; *) failed=1 ;; esac
    done < <(sed -n 's/^FAIL timing \(.*\): .*/\1/p' "$first/facts.txt")
    rm -rf "$log"
    [ "$failed" = 0 ] && echo "timing: no limit was missed twice" || echo "timing: missed twice"
    return "$failed"
}
# only_timing LOG OUT: the run failed on timing limits and nothing else
only_timing() {
    ! grep -q '^QML errors:' "$1" && grep -q '^FAIL timing ' "$2/facts.txt" 2>/dev/null &&
        ! grep '^FAIL' "$2/facts.txt" | grep -qv '^FAIL timing '
}
