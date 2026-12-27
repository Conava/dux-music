# Library > Albums and > Artists are ordered by their Sort by button: the menu picks the key, the button's other half
# flips the direction, and each page keeps its own choice.
failed=0
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
# artist, album, year, tracks: every key puts these three in an order of its own
album() {
    local dir="$W/music/$1/$2" n
    mkdir -p "$dir"
    for n in $(seq "$4"); do
        ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((300 + n * 20)):duration=2" -metadata title="$2 $n" -metadata artist="$1" \
            -metadata album="$2" -metadata date="$3" -metadata track="$n" "$dir/$n.flac" </dev/null || exit 1
    done
}
album Zed Alpha 2001 1
album Amy Mango 2020 2
album Mid Zulu 1990 3
library=$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"][0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
# the three made here, top left first
order() { # KEY
    ask props BrowseList items | python3 -I -c '
import json, sys
made = {"Alpha", "Mango", "Zulu", "Zed", "Amy", "Mid"}
lists = [v for v in json.load(sys.stdin) if v]
print(" ".join(i[sys.argv[1]] for i in (lists[0] if lists else []) if i[sys.argv[1]] in made))' "$1"
}
ordered() { [ "$(order "$1")" = "$2" ]; }
# the menu opens on the current key: walk down from it
pick() { # STEPS
    clicknamed "Sort by"
    settle 1
    for _ in $(seq "$1"); do
        wtype -k Down
        settle 0.6
    done
    wtype -k Return
    settle 1
}

go albums
wait_until "the albums by title" 20 ordered title "Alpha Mango Zulu"
shot albums-title
pick 1
expect "albums by artist" "$(order title)" "Mango Zulu Alpha"
pick 1
expect "albums by year" "$(order title)" "Zulu Alpha Mango"
clicknamed "Sort by: Year"
settle 1
expect "the button flips the direction" "$(order title)" "Mango Alpha Zulu"
shot albums-year

go artists
wait_until "the artists by name" 20 ordered name "Amy Mid Zed"
pick 2
expect "artists by track count" "$(order name)" "Zed Amy Mid"
shot artists-tracks

go home
go albums
settle 1
expect "the albums page keeps its order" "$(order title)" "Mango Alpha Zulu"

[ "$failed" = 0 ]
