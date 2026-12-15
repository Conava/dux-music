# Base color, preset themes and opacity end to end: a click on a Base color swatch sets the seed color; the Color mode
# cards write the mode and turn the window; the settings search for "Color mode" finds the card row; a click on a theme
# card (Catppuccin in dark and light, Dracula in light) paints the window in that theme's mapped surface and primary, the
# arrows and Enter move between the cards, the search finds a theme by name, and a saved retired preset ("blue") becomes
# Dux on the next start with the file's other keys kept; Opacity off keeps the window
# opaque, a click on Opacity shows Background and Foreground, which set the window's and the cards' alpha; the settings
# search for "pause" finds the fixed shortcut on General. Shots of the pages go to out/.
failed=0
not_ask() { ! ask "$@" >/dev/null 2>&1; }
file_has() { [ "$(python3 -I -c 'import json, sys; print(eval(sys.argv[2], {"d": json.load(open(sys.argv[1]))}))' "$1" "$2" 2>/dev/null)" = "$3" ]; }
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
is_color() { [ "$(ask themeColor "$1" | tr -d '\n')" = "$2" ]; }
# a color whose red channel stands out from its green, as the red cover's does
red_over_green() { local c=$1; [ $((16#${c:1:2})) -gt $((16#${c:3:2} + 40)) ]; }
reddish() { red_over_green "$(ask themeColor "$1" | tr -d '\n')"; }
reddish_art() { red_over_green "$(ask artColor "$1" | tr -d '\n')"; }
not_reddish_art() { ! reddish_art "$1"; }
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

# Preset themes: a card picks the theme and the window follows its mapping, the color mode picks the variant
hyprctl dispatch "hl.dsp.window.resize({x=1600, y=1000, $sw})" >/dev/null
settle 1.5
ui pref colorScheme '"stock"'
ui pref presetTheme '"dux"'
look dark m3e
# a page opens at its top: leave the one the search scrolled
ui settings general
settle 1
ui settings appearance
settle 2
settings_shot themes-dark
card() { # NAME: click the theme card
    local x y
    read -r x y < <(ask settingsPoint "$1" 0)
    [ -n "$x" ] || { fail "no $1 card in Settings"; return 1; }
    wclick "$x" "$y" "$S"
    settle 1
}
card Catppuccin
expect "the Catppuccin card writes the theme" "$(ask prefValue presetTheme)" '"catppuccin"'
expect "Catppuccin dark: surface is Mantle" "$(ask themeColor surface)" "#181825"
expect "Catppuccin dark: primary is Mauve" "$(ask themeColor primary)" "#cba6f7"
settings_shot themes-catppuccin-dark
ui pref themeMode '"light"'
settle 1.5
expect "Catppuccin light: surface is Latte base" "$(ask themeColor surface)" "#eff1f5"
expect "Catppuccin light: primary is Latte Mauve" "$(ask themeColor primary)" "#8839ef"
settings_shot themes-catppuccin-light
card Dracula
expect "Dracula light: surface is Alucard's #FFFBEB" "$(ask themeColor surface)" "#fffbeb"
settings_shot themes-dracula-light
# arrows move between the cards and pick; Enter on the focused card keeps it
wtype -k Right
settle 0.6
expect "Right from Dracula picks Rosé Pine" "$(ask prefValue presetTheme)" '"rosepine"'
wtype -k Left
settle 0.6
expect "Left from Rosé Pine picks Dracula" "$(ask prefValue presetTheme)" '"dracula"'
wtype -k Return
settle 0.6
expect "Enter keeps the picked theme" "$(ask prefValue presetTheme)" '"dracula"'
ui pref themeMode '"dark"'
card Dux
expect "Dux dark: surface is the stock purple's" "$(ask themeColor surface)" "#141218"
# Home and End, a row down and no wrap: Up on the first row is left to the page
wtype -k End
settle 0.6
expect "End picks the last card" "$(ask prefValue presetTheme)" '"kanagawa"'
wtype -k Right
settle 0.4
expect "Right on the last card stays" "$(ask prefValue presetTheme)" '"kanagawa"'
wtype -k Home
settle 0.6
expect "Home picks the first card" "$(ask prefValue presetTheme)" '"dux"'
wtype -k Up
settle 0.4
expect "Up on the first row doesn't wrap" "$(ask prefValue presetTheme)" '"dux"'
wtype -k Down
settle 0.6
differs "Down moves a row" '"dux"' "$(ask prefValue presetTheme)"
wtype -k Home
settle 0.6
# RTL: Left is the screen side, so it moves on to the next card
ui pref language '"ar"'
settle 2
settings_shot themes-rtl
card Dux
wtype -k Left
settle 0.6
expect "RTL: Left picks the next card" "$(ask prefValue presetTheme)" '"catppuccin"'
ui pref language '""'
settle 1.5
# the settings search finds a theme by its name
ui settings appearance
settle 2
ui settingsFocusSearch
settle 0.5 150
wtype kanagawa
settle 2
results=$(ask settingsResults)
fact "search for kanagawa: $(echo "$results" | tr '\n' ';')"
echo "$results" | grep -q "^appearance Preset$" && fact "ok   the search finds Preset for a theme name" || fail "search for kanagawa misses the Preset row: $(echo "$results" | tr '\n' ';')"
ui settingsFocusSearch
settle 0.5 150
wtype -k Escape
settle 1

# A retired color preset saved by an older version becomes Dux on the next start; the file's other keys stay
UI_FILE="$XDG_CONFIG_HOME/dplayer/ui-settings.json"
qs kill -p "$W/tree" >/dev/null
wait_until "the window to quit" 20 not_ask route
python3 -I - "$UI_FILE" <<'P'
import json, sys
f = sys.argv[1]
d = json.load(open(f))
d.update({"colorScheme": "stock", "presetTheme": "blue", "themeMode": "dark", "someFutureKey": {"kept": True}})
json.dump(d, open(f, "w"), indent=4)
P
dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_until "the window" 30 ask route
settle 2
expect "a saved blue preset becomes Dux" "$(ask prefValue presetTheme)" '"dux"'
expect "the migrated window uses Dux colors" "$(ask themeColor surface)" "#141218"
wait_until "the migrated file to be written" 10 file_has "$UI_FILE" 'd.get("presetTheme")' dux
expect "the file keeps keys it doesn't know" "$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1])).get("someFutureKey"))' "$UI_FILE")" "{'kept': True}"
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2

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

# Color from the cover while Dux Shell's colors are in use: the row shows and works, Whole app paints the window with
# the cover's color instead of the shell's, Now playing leaves the window and tints the player's accent
mkdir -p "$XDG_CONFIG_HOME/dms" "$XDG_CACHE_HOME/dms"
echo '{}' >"$XDG_CONFIG_HOME/dms/settings.json"
cat >"$XDG_CACHE_HOME/dms/dms-colors.json" <<'J'
{"colors": {"dark": {"primary": "#00aa00", "on_primary": "#002200", "surface": "#101810", "on_surface": "#e0f0e0"}, "light": {"primary": "#006600", "on_primary": "#ffffff", "surface": "#f0fff0", "on_surface": "#102010"}}}
J
cover_album="$W/music/Cover Artist/Cover Album"
mkdir -p "$cover_album"
magick -size 300x300 xc:'#d01020' "$cover_album/cover.png"
ffmpeg -loglevel error -f lavfi -i "sine=frequency=440:duration=30" -i "$cover_album/cover.png" -map 0 -map 1 -c:v copy \
    -disposition:v attached_pic -metadata title="Cover Track" -metadata artist="Cover Artist" -metadata album="Cover Album" \
    -metadata track=1 "$cover_album/1.flac" || fail "no cover track"
rpc libraries.scan "{\"library\":\"$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"][0]["id"])')\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Cover Album" | tr -d '\n')" ] && break
    sleep 0.2
done
ui pref colorScheme '""'
ui pref artColorMode '"off"'
ui pref followShell true
look dark m3e
# the shell's files are read when the window starts
qs kill -p "$W/tree" >/dev/null
wait_until "the window to quit" 20 not_ask route
dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_until "the window" 30 ask route
settle 2
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2
dp play "$cover_album/1.flac" >/dev/null
settle 2
wait_until "the shell's colors" 10 is_color primary '#00aa00'
ui settings appearance
settle 2
settings_shot appearance-shell-cover
expect "Dux Shell's settings are followed" "$([ "$(ask shown "All style settings come from Dux Shell.")" -ge 1 ] && echo yes)" yes
expect "the cover colors row shows while following the shell" "$(ask shown "Color from the cover")" 1
read -r cx cy < <(ask settingsPoint "Whole app" 0)
[ -n "$cx" ] || fail "no Whole app option while following the shell"
wclick "$cx" "$cy" "$S"
settle 1
expect "Whole app is written while following the shell" "$(ask prefValue artColorMode)" '"app"'
wait_until "the cover's red in the whole app" 15 reddish primary
expect "Whole app paints the window with the cover, not the shell" "$(reddish primary && echo yes)" yes
settings_shot appearance-shell-cover-app
ui pref artColorMode '"nowPlaying"'
wait_until "the shell's primary back" 15 is_color primary '#00aa00'
wait_until "the cover's accent in the now-playing views" 15 reddish_art accent
expect "Now playing keeps the shell's colors for the window and tints the accent" "$(ask themeColor primary) $(reddish_art accent && echo yes)" "#00aa00 yes"
ui pref artColorMode '"off"'
wait_until "the shell's accent" 15 not_reddish_art accent
rm -f "$XDG_CONFIG_HOME/dms/settings.json" "$XDG_CACHE_HOME/dms/dms-colors.json"
dp pause >/dev/null
settle 1

ui pref colorScheme '""'
look dark m3e
exit $failed
