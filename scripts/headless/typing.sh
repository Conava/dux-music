# Typing into a field whose text changes the list around it: every key must land, whatever the list does. Real keys
# through wtype; QtTest's would keep the focus. Fails when a character goes missing.
failed=0
expect() {
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $3" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
keys() {
    for ((i = 0; i < ${#1}; i++)); do
        wtype "${1:i:1}"
        settle 0.7 150
    done
}
search_text() { qs ipc -p "$W/tree" call headless searchText; }

# Before anything is clicked: a closed dialog holding the focus takes every key.
for page in home tracks albums history; do
    go "$page"
    expect "no closed dialog focused on $page" "$(ask closedDialogFocus | tr -d '\n')" ""
done

go tracks
ui focusSearch
settle 1
keys "Track 2xy"
sleep 1
shot typing-search
expect "page search" "$(search_text)" "Track 2xy"

[ "$failed" = 0 ]
