# headless-timeout: 120
# The navigation style cards in Settings > Pages: the three cards are as high as the tallest one on a wide and a narrow
# window and after a resize between them, and the picked card shows a focus ring when the keyboard is on it.
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt" >&2
    failed=1
}
sw='window="title:^(Dux Music Settings)$"'
size_settings() { hyprctl dispatch "hl.dsp.window.resize({x=$1, y=$2, $sw})" >/dev/null; settle 1.5; }
shotc() { grim "$W/out/$1.png"; }
height_of() { local x y w h; read -r x y w h _ < <(ask rect "$1"); echo "${h:-0}"; }
# all three cards are equally high, and at least $2 px
same_height() {
    local a r b
    a=$(height_of navStyle-auto) r=$(height_of navStyle-rail) b=$(height_of navStyle-bar)
    fact "$1: auto $a rail $r bar $b"
    if [ "$a" -lt "$2" ] || [ "$a" != "$r" ] || [ "$a" != "$b" ]; then fail "$1: cards differ in height"; fi
    echo "$a"
}
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
settle 1
ui settings pages
settle 2.5
size_settings 960 900
wide=$(same_height wide 40)
shotc wide
size_settings 520 900
narrow=$(same_height narrow 40)
shotc narrow
size_settings 960 900
again=$(same_height wide-again 40)
[ "$again" = "$wide" ] || fail "back to wide: height $again, wanted $wide"
size_settings 520 900
again=$(same_height narrow-again 40)
[ "$again" = "$narrow" ] || fail "back to narrow: height $again, wanted $narrow"
read -r x y w h _ < <(ask rect navStyle-auto)
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
settle 0.8
wtype -k Right
settle 0.8
fact "Right: navStyle=$(ask prefValue navStyle | tr -d '\n')"
wtype -k Left
settle 0.8
fact "Left: navStyle=$(ask prefValue navStyle | tr -d '\n')"
# the arrows and the click focus the card without a ring; Tab in from outside shows it
wtype -M shift -k Tab -m shift
settle 0.6
wtype -k Tab
settle 1
fact "Tab: focused=$(ask settingsFocus)"
shotc focus
[ "$failed" = 0 ]
