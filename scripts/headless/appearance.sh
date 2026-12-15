# Base color and opacity end to end: a click on a Base color swatch sets the seed color; the Color mode cards write the
# mode and turn the window; the settings search for "Color mode" finds the card row; Opacity off keeps the window
# opaque, a click on Opacity shows Background and Foreground, which set the window's and the cards' alpha; the settings
# search for "pause" finds the fixed shortcut on General. Shots of the pages go to out/.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
differs() { # NAME A B
    if [ "$2" != "$3" ]; then fact "ok   $1: $2 -> $3"; else fail "$1: still $2"; fi
}
S="Dux Player Settings"
settings_shot() { # NAME
    local x y w h
    read -r x y w h < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == sys.argv[1])
print(*c["at"], *c["size"])' "$S")
    grim -g "$x,$y ${w}x$h" "$W/out/$1.png"
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1
look dark m3e
ui pref colorScheme '"seed"'
ui pref seedColor '"#6750a4"'
settle 1

# Base color: a click on a swatch that isn't the picked one
ui settings appearance
settle 2
settings_shot appearance-dark
mapfile -t sw < <(ask swatches)
fact "swatches: ${#sw[@]}"
[ "${#sw[@]}" -gt 1 ] || fail "fewer than two Base color swatches show"
pick=
for line in "${sw[@]}"; do
    read -r sx sy sww shh chosen <<<"$line"
    [ "$chosen" = false ] && { pick="$sx $sy $sww $shh"; break; }
done
before=$(ask prefValue seedColor)
if [ -n "$pick" ]; then
    read -r sx sy sww shh <<<"$pick"
    wclick "$((sx + sww / 2))" "$((sy + shh / 2))" "$S"
    settle 1
    differs "a swatch click sets the seed color" "$before" "$(ask prefValue seedColor)"
    settings_shot appearance-swatch
else
    fail "no unpicked swatch"
fi
look light m3e
ui settings appearance
settle 2
settings_shot appearance-light

look dark m3e
ui settings appearance
settle 2
# a swatch reached by Shift+Tab shows its focus ring: the still differs from the same page with the keyboard elsewhere
settings_shot swatch-nofocus
# the Hex color field follows the swatches: Shift+Tab from it lands on the last swatch
wclick 464 378 "$S"
sleep 0.3
wtype -M shift -k Tab -m shift
settle 0.4 150
settings_shot swatch-tab

# Color mode: the cards write the mode, the window follows, the arrows and Enter pick, a narrow window wraps them
look dark m3e
ui settings appearance
settle 2
sw='window="title:^(Dux Player Settings)$"'
surface() { ask themeColor floatingWindowSurface; }
dark=$(surface)
read -r lx ly < <(ask settingsPoint Light 0)
[ -n "$lx" ] || fail "no Light card in Settings"
wclick "$lx" "$ly" "$S"
settle 1
expect "the Light card writes the mode" "$(ask prefValue themeMode)" '"light"'
differs "the Light card turns the window" "$dark" "$(surface)"
settings_shot mode-light
read -r dx dy < <(ask settingsPoint Dark 0)
wclick "$dx" "$dy" "$S"
settle 1
expect "the Dark card writes the mode" "$(ask prefValue themeMode)" '"dark"'
expect "the Dark card turns the window back" "$(surface)" "$dark"
# keyboard: Shift+Tab from the Base color hex field and Tab leave the picked card as the only stop; arrows pick
read -r dx dy < <(ask settingsPoint Dark 0)
wclick "$dx" "$dy" "$S"
settle 0.4
wtype -k Left
settle 0.6
expect "Left from Dark picks Light" "$(ask prefValue themeMode)" '"light"'
wtype -k Left
settle 0.6
expect "Left from Light picks System" "$(ask prefValue themeMode)" '"auto"'
wtype -k Right
settle 0.6
expect "Right from System picks Light" "$(ask prefValue themeMode)" '"light"'
ui pref themeMode '"dark"'
settle 1
# a narrow Settings window: the cards wrap and stay inside the window
hyprctl dispatch "hl.dsp.window.resize({x=520, y=900, $sw})" >/dev/null
settle 1.5
read -r nx ny < <(ask settingsPoint Light 0)
[ -n "$nx" ] || fail "no Light card in a narrow Settings window"
settings_shot mode-narrow
read -r cw ch < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == sys.argv[1])
print(*c["size"])' "$S")
fact "narrow settings window: ${cw}x$ch, Light card centre at $nx"
read -r mx my < <(ask settingsPoint Dark 0)
fact "narrow: Dark card centre at $mx, $my"
[ "${mx:-9999}" -lt "${cw:-0}" ] && [ "${nx:-9999}" -lt "${cw:-0}" ] && fact "ok   the cards sit inside the narrow window" || fail "a card lies outside a ${cw}px window"
hyprctl dispatch "hl.dsp.window.resize({x=960, y=760, $sw})" >/dev/null
settle 1.5
# the settings search finds the card row under its label and points it out
ui settings appearance
settle 2
ui settingsFocusSearch
settle 0.5 150
wtype "color mode"
settle 2
results=$(ask settingsResults)
fact "search for color mode: $(echo "$results" | tr '\n' ';')"
idx=$(echo "$results" | grep -n "^appearance Color mode$" | head -1 | cut -d: -f1)
[ -n "$idx" ] || fail "search for color mode misses the Color mode row: $(echo "$results" | tr '\n' ';')"
for _ in $(seq 2 "${idx:-1}"); do wtype -k Down; done
wtype -k Return
settle 2.5
expect "a Color mode result points out the card row" "$(ask settingsHighlight)" "Color mode"
settings_shot mode-search
ui settingsFocusSearch
settle 0.5 150
wtype -k Escape
settle 1

# Opacity comes last on Appearance because its search scrolls the page. alpha: a Theme color's alpha byte
alpha() { local c; c=$(ask themeColor "$1"); [ ${#c} -eq 9 ] && echo "${c:1:2}" || echo ff; }
ui pref windowTransparency 0.8
ui pref foregroundOpacity 0.6
ui pref opacityOn false
settle 1
expect "opacity off keeps the window opaque" "$(alpha floatingWindowSurface)" ff
expect "opacity off keeps the cards opaque" "$(alpha floatingWindowNestedSurface)" ff
# a click on the Opacity row, found by the settings search, turns it on and shows the sliders
ui settings appearance
settle 2
ui settingsFocusSearch
settle 0.5 150
wtype opacity
settle 2
results=$(ask settingsResults)
idx=$(echo "$results" | grep -n "^appearance Opacity$" | head -1 | cut -d: -f1)
[ -n "$idx" ] || fail "search for opacity misses the Opacity row: $(echo "$results" | tr '\n' ';')"
for _ in $(seq 2 "${idx:-1}"); do wtype -k Down; done
wtype -k Return
settle 2.5
# Escape in the field clears the search and leaves the page where it scrolled to
ui settingsFocusSearch
settle 0.5 150
wtype -k Escape
settle 1
[ -z "$(ask settingsPoint Background 0)" ] || fail "Background shows while Opacity is off"
read -r ox oy < <(ask settingsPoint Opacity 0)
wclick "$ox" "$oy" "$S"
settle 1
expect "a click on Opacity turns it on" "$(ask prefValue opacityOn)" true
[ -n "$(ask settingsPoint Background 0)" ] && [ -n "$(ask settingsPoint Foreground 0)" ] && fact "ok   Background and Foreground show with Opacity on" || fail "Background or Foreground missing with Opacity on"
expect "background 80% draws the window at 80%" "$(alpha floatingWindowSurface)" cc
expect "foreground 60% draws the cards at 60%" "$(alpha floatingWindowNestedSurface)" 99
settings_shot appearance-opacity
ui pref opacityOn false
ui pref windowTransparency 1
ui pref foregroundOpacity 1

# General: the fixed keys, found by the settings search
ui settings general
settle 2
settings_shot general
ui settingsFocusSearch
settle 0.5 150
wtype pause
settle 2
results=$(ask settingsResults)
fact "search for pause: $(echo "$results" | tr '\n' ';')"
expect "search for pause finds one row on General" "$(echo "$results" | grep -c '^general ')" 1
# the general row is not the first result: step to it by its place in the list
idx=$(echo "$results" | grep -n "^general " | head -1 | cut -d: -f1)
for _ in $(seq 2 "${idx:-1}"); do wtype -k Down; done
wtype -k Return
settle 2.5
settings_shot general-search

ui pref colorScheme '""'
look dark m3e
exit $failed
