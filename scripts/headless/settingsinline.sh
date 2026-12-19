# Inline settings cover the main window. The back button sits in the header row above the search and closes them,
# as does Escape; without title bars the sidebar's title row has it. "Open settings in" moves open settings to the
# other place on the same page. Shots go to out/; fails when they open in the wrong place, or the back button is
# missing or doesn't close them.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() {
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
own_window() { hyprctl -j clients | grep -c '"title": "Dux Music Settings"'; }
page() { ask settingsPage | tr -d '\n'; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1400,y=900})' >/dev/null
settle 1

# the default: a window of their own
expect "default place" "$(ask prefValue settingsWindow | tr -d '\n')" '"window"'
ui settings general
calm settings
expect "separate: the settings window opens" "$(own_window)" 1
shot window-general

# switching while they show moves them into the main window, on the same page
ui pref settingsWindow '"inline"'
settle 2
expect "moved inline: the settings window is gone" "$(own_window)" 0
expect "moved inline: the same page" "$(page)" general
expect "inline: the pages are hidden" "$(ask rect windowHeader)" ""
read -r bx by bw bh _ <<<"$(ask rect settingsBack)"
if [ -n "$bx" ] && [ "$by" -lt 30 ]; then
    fact "ok   inline: the back button is in the header row ($bx $by $bw $bh)"
else
    fail "inline: no back button in the header row: '$bx $by'"
fi
expect "inline: no sidebar close button with title bars" "$(ask rect settingsClose)" ""
shot inline-general

clickrect settingsBack
settle 1.5
expect "inline: the back button closes the settings" "$(page)" ""
if [ -n "$(ask rect windowHeader)" ]; then fact "ok   inline: the pages show again"; else fail "inline: the pages stay hidden after closing"; fi
shot inline-closed

ui settings appearance
settle 1.5
expect "inline: opens at a page" "$(page)" appearance
wtype -k Escape
settle 1.5
expect "inline: Escape closes the settings" "$(page)" ""

# a narrow window shows the section list or the page under the same header row
hyprctl dispatch 'hl.dsp.window.resize({x=700,y=900})' >/dev/null
settle 1
ui settings general
settle 1.5
if [ -n "$(ask rect settingsBack)" ]; then fact "ok   narrow: the back button stays"; else fail "narrow: no back button"; fi
shot inline-narrow
ui closeSettings
settle 1
hyprctl dispatch 'hl.dsp.window.resize({x=1400,y=900})' >/dev/null
settle 1

# without title bars the sidebar's title row has it, below the main window's handle
ui titleBars false
settle 1
ui settings general
settle 1.5
expect "title bars off: no header back button" "$(ask rect settingsBack)" ""
read -r cx cy _ <<<"$(ask rect settingsClose)"
if [ -n "$cx" ]; then fact "ok   title bars off: the sidebar has the back button ($cx $cy)"; else fail "title bars off: no back button in the sidebar"; fi
if [ -n "$(ask rect windowHandle)" ]; then fact "ok   title bars off: the main window keeps its handle"; else fail "title bars off: no handle over inline settings"; fi
shot inline-titlebars-off
clickrect settingsClose
settle 1.5
expect "title bars off: the back button closes the settings" "$(page)" ""
ui titleBars true
settle 1

# and back to a window of their own while they show
ui settings general
settle 1.5
ui pref settingsWindow '"window"'
calm settings
expect "moved out: the settings window opens" "$(own_window)" 1
expect "moved out: the same page" "$(page)" general
if [ -n "$(ask rect windowHeader)" ]; then fact "ok   moved out: the pages show again"; else fail "moved out: the pages stay hidden"; fi
shot window-again
[ "$failed" = 0 ]
