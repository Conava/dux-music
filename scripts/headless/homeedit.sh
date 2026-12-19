# headless-timeout: 300
# Home's edit mode: every shelf stands in a frame with its own bar, Hide dims a shelf and Show brings it back, a drag
# moves a shelf to where its middle ends up, and Done leaves the frames.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
titles() { ask props ShelfEditFrame title; }
hiddens() { ask props ShelfEditFrame hidden; }

go home
settle 2
clicknamed "Page options"
settle 2
shot homeedit
first=$(titles)
fact "frames: $first"
[ "$first" != "[]" ] || fail "no frames in edit mode"

clicknamed "Hide"
settle 1.5
shot homeedit-hidden
case "$(hiddens)" in *true*) fact "ok   Hide marks a shelf hidden" ;; *) fail "Hide marks a shelf hidden" ;; esac
clicknamed "Show"
settle 1.5
case "$(hiddens)" in *true*) fail "Show brings it back" ;; *) fact "ok   Show brings it back" ;; esac

# drag the first shelf's handle well below the second one
read -r x y w h < <(ask namedAll "Move $(echo "$first" | python3 -c 'import json,sys; print(json.load(sys.stdin)[0])')" | head -1)
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
sleep 0.3
pointer d
sleep 0.2
for step in 1 2 3 4 5 6; do
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2 + step * 120))"
    sleep 0.1
done
pointer u
settle 1.5
shot homeedit-dragged
if [ "$(titles)" != "$first" ]; then fact "ok   a drag reorders: $(titles)"; else fail "a drag reorders"; fi

# the shelf picker (a shelf's Type button): rounded scrim corners, short of the header, no per-genre or random entries
clicknamed Type
settle 1.5
shot homeedit-add
offered=$(ask namedAll "Random albums"; ask namedAll "Recently played albums"; ask namedAll Genres | sed -n 2p)
[ -z "$offered" ] && fact "ok   no Random albums, Recently played albums or per-genre shelves to add" || fail "removed shelves still offered"
wclick 300 700
settle 1.5
clicknamed Done
settle 1.5
expect "Done leaves the frames" "$(ask props ShelfEditFrame editing | tr -d '[]' | tr ',' '\n' | grep -c true)" 0
exit $failed
