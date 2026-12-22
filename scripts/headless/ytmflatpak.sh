# YouTube Music's Log in step as in a Flatpak (FLATPAK_ID set for the daemon and the window) against the fake server:
# Share a browser's login opens the one-time access guide while no browser profile can be read. Sign in to YouTube
# Music opens nothing and shows the default browser's command, with the note on extensions; the copied command is run
# here, with the fake browser (fakebrowser.py) as "firefox". A window closed without a sign-in leaves the step waiting.
# Chromium is then chosen instead, and its command signs in although Firefox left cookies in the same profile folder;
# the step asks to close the window, and Add makes the library. No log holds the cookie.
# Needs YTM=1 FLATPAK_ID=io.github.conava.DuxMusic.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
if [ -z "${YTM:-}" ] || [ -z "${FLATPAK_ID:-}" ]; then
    echo "FAIL needs YTM=1 FLATPAK_ID=io.github.conava.DuxMusic" | tee -a "$W/out/facts.txt"
    exit 1
fi
sid="sidcanary$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
cookie="SAPISID=headless; SID=$sid"
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
yes_no() { "$@" && echo yes || echo no; }
add_enabled() { [ "$(ask rect addLibraryAdd | cut -d' ' -f5)" = true ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
ui settings libraries
settle 2
ask press "Add library" 0 >/dev/null
settle 1
ask press "YouTube Music" -1 >/dev/null
wait_until "the Log in step" 10 in_settings "Sign in to YouTube Music"
calm settings
shot flatpak-login-step

# 1. sharing needs the access guide
ask press "Share a browser's login" 0 >/dev/null
wait_until "the access guide" 10 in_settings "Restart Dux Music"
calm settings
shot flatpak-access-guide
ask press Close -1 >/dev/null
wait_until "the guide to close" 5 ask_is 0 shown "Restart Dux Music"

# 2. the sign-in window is the user's to start
ask press "Sign in to YouTube Music" 0 >/dev/null
wait_until "the command step" 10 in_settings "Run this in a terminal"
wait_until "the step to wait" 10 in_settings "Waiting for sign-in"
fact "the step says extensions are missing there" "$(yes_no in_settings "Browser extensions aren't available in the sign-in window.")" yes
# copy_command BROWSER: waits for that browser's command on the clipboard, into $command
copy_command() {
    wl-copy --clear
    # Copy is disabled until the daemon answered with the commands
    copied() { ask press Copy 0 >/dev/null && wl-paste 2>/dev/null | grep -q "^$1 .*profile\|^$1 .*user-data-dir"; }
    wait_until "the $1 command on the clipboard" 15 copied "$1"
    command=$(wl-paste)
}
run_command() {
    # never an installed browser, which would reach the real service
    local browser=${command%% *}
    [ "$(command -v "$browser")" = "$W/bin/$browser" ] || { echo "FAIL the fake $browser is not first on PATH" | tee -a "$W/out/facts.txt"; exit 1; }
    bash -c "exec $command" >>"$W/out/browser.log" 2>&1 &
    SERVER_PIDS="$SERVER_PIDS $!"
    wait_until "the window the command opens" 15 signin_window
}
no_window() { ! signin_window >/dev/null; }
copy_command firefox
fact "the default browser's command is offered" "${command%% --profile*}" "firefox --no-remote"
fact "nothing was started by the app" "$(yes_no no_window)" yes
calm settings
shot flatpak-command
run_command
window_signin "SID=$sid"
window_close
wait_until "the window to close" 15 no_window
# the daemon counts a window closed after two looks a second apart
sleep 3
fact "closed without a sign-in, the step still waits" "$(yes_no in_settings "Waiting for sign-in")" yes

# 3. another browser, on the same profile folder
read -r x y w h _ < <(ask rect signInBrowser)
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
settle 1
wtype chromium
wtype -k Return
copy_command chromium
calm settings
shot flatpak-command-chromium
run_command
window_signin "$cookie"
wait_until "Signed in as Headless" 30 in_settings "Signed in as Headless, headless@example.com"
fact "the window still open is to be closed" "$(yes_no in_settings "Close the sign-in window")" yes
wait_until "Add to be enabled" 10 add_enabled
calm settings
shot flatpak-signed
window_close
wait_until "the hint to leave with the window" 15 ask_is 0 shown "Close the sign-in window"
no_profile() { [ "$(signin_profiles)" = 0 ]; }
wait_until "the profile to go" 15 no_profile
ask press Add -1 >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the Add pages step" 15 in_settings "Home shelves"
ask press Done -1 >/dev/null

# 4. the cookie stays out of every log
save_ui_log
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
