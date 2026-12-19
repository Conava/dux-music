# headless-timeout: 300
# The pen in a page header opens the page options sheet: its column toggles keep the catalogue's order and land in this
# page's own options only, Escape closes it, and leaving the page closes it too.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
lines() { ask props PageEditor lines; }

go tracks
settle 1.5
expect "the pen is there" "$(ask namedAll 'Page options' | wc -l | tr -d ' ')" 1
clicknamed "Page options"
settle 1.5
shot options-tracks
expect "the sheet opens with the default columns" "$(lines)" '[["artist","album"]]'

clicknamed "Genre"
settle 1
clicknamed "Year"
settle 1
expect "columns stay in catalogue order" "$(lines)" '[["artist","album","year","genre"]]'
shot options-tracks-columns

clicknamed "Genre" 2
settle 1
expect "a column can be turned off" "$(lines)" '[["artist","album","year"]]'

wtype -k Escape
settle 1.5
expect "Escape closes the sheet" "$(ask props PageEditor shown)" '[false]'

go albums
settle 1.5
clicknamed "Page options"
settle 1.5
shot options-albums
wtype -k Escape
settle 1
go tracks
settle 1.5
clicknamed "Page options"
settle 1.5
expect "another page keeps its own columns" "$(lines)" '[["artist","album","year"]]'

exit $failed
