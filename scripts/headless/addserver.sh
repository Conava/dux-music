# Add library for a server: the dialog opens at the kind cards and the Server card leads to the address, which is
# checked before the sign-in fields show. A reachable (Open)Subsonic server leads to the sign-in step with an optional name, an address
# nothing listens on shows the error with Continue anyway and Try again, and editing the address after a passed check
# goes back to the address step. Back returns to the cards and Escape closes the dialog. A typed name names the library.
# A server behind a proxy that asks for a header, and one that asks for a client certificate, show the fields for
# them once the check says so, and are added with them. So does a library moved behind that proxy in its Server dialog. Needs SERVER=1 and openssl.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}

# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }

port=$(cat "$W/server/port")
# addressclick TEXT: clicks the address field, found by the address it holds
addressclick() {
    set -- $(ask settingsPoint "$1" 0)
    wclick "$1" "$2" "Dux Music Settings"
}
ui settings libraries
settle 2
fact "Add library found" "$([ "$(ask press "Add library" 0)" -ge 1 ] && echo 1)" 1
settle 1
shot addserver-kinds
fact "the dialog opens at the kind cards" "$(ask shown "Music folder")" 1
fact "the kinds step has no address" "$(ask shown "Server address")" 0
# the libraries list has a library named Server too: the dialog's card comes last
fact "Server card found" "$([ "$(ask press Server -1)" -ge 2 ] && echo 1)" 1
settle 1
fact "the Server card leaves the cards" "$(ask shown "Music folder")" 0
ask press "Subsonic" -1 >/dev/null
settle 1
shot addserver-step1
fact "step 1 shows the address" "$(ask shown "Server address")" 1
fact "step 1 has no user name" "$(ask shown "User name")" 0
fact "step 1 has no name" "$(ask shown "Name (optional)")" 0
fact "step 1 has Continue" "$(ask shown "Continue")" 1

wtype "http://127.0.0.1:$port"
settle 0.5 150
wtype -k Return
settle 2
shot addserver-step2
fact "step 2 shows the user name" "$(ask shown "User name")" 1
fact "step 2 shows Test connection" "$(ask shown "Test connection")" 1
fact "step 2 shows the optional name" "$(ask shown "Name (optional)")" 1

# editing the address goes back to step 1
addressclick "http://127.0.0.1:$port"
settle 0.7 150
wtype -k End
wtype 1
settle 1.5
shot addserver-back
fact "an address edit goes back to step 1" "$(ask shown "User name")" 0

# an address nothing listens on
wtype -M ctrl -k a -m ctrl
wtype "http://127.0.0.1:1"
settle 0.5 150
wtype -k Return
settle 3
shot addserver-error
fact "error shows Continue anyway" "$(ask shown "Continue anyway")" 1
fact "error shows Try again" "$(ask shown "Try again")" 1
fact "error has no user name" "$(ask shown "User name")" 0
fact "Continue anyway found" "$([ "$(ask press "Continue anyway" 0)" -ge 1 ] && echo 1)" 1
settle 1
shot addserver-anyway
fact "Continue anyway shows the user name" "$(ask shown "User name")" 1

# a bare address (no scheme) is checked on both schemes, and the field then shows the address that answered
addressclick "http://127.0.0.1:1"
settle 0.7 150
wtype -M ctrl -k a -m ctrl
wtype "127.0.0.1:$port"
settle 0.5 150
wtype -k Return
settle 3
shot addserver-bare
fact "a bare address reaches the sign-in step" "$(ask shown "User name")" 1
fact "the address field shows the scheme" "$(ask shown "http://127.0.0.1:$port")" 1

# the same server and user again is refused and the dialog stays
wtype headless
settle 0.5 150
wtype -k Return
refusal() { [ "$(ask shown "$1")" -ge 1 ] && echo 1; }
for _ in $(seq 1 30); do
    [ "$(refusal "Already added as Server")" = 1 ] && break
    sleep 0.5
done
settle 1
shot addserver-duplicate
fact "the same account is named" "$(refusal "Already added as Server")" 1
fact "the dialog stays open after the refusal" "$(ask shown "User name")" 1

# an address the daemon calls malformed offers no Continue anyway
addressclick "http://127.0.0.1:$port"
settle 0.7 150
wtype -M ctrl -k a -m ctrl
wtype "http://u:p@127.0.0.1:$port"
settle 0.5 150
wtype -k Return
settle 3
shot addserver-credentials
fact "an address with credentials offers no Continue anyway" "$(ask shown "Continue anyway")" 0
fact "its error is shown" "$(ask shown "Enter the user name and password in their own fields, not in the server address")" 1

# the header's Back arrow is the first Back, the dialog's the last
fact "dialog Back found" "$([ "$(ask press Back -1)" -ge 1 ] && echo 1)" 1
settle 1
shot addserver-back-kinds
fact "Back returns to the cards" "$(ask shown "Music folder")" 1
fact "the cards show no address" "$(ask shown "Server address")" 0
wtype -k Escape
settle 1
fact "Escape closes the dialog" "$(ask shown "Music folder")" 0

# a typed name names the new library
ask press "Add library" 0 >/dev/null
settle 1
ask press Server -1 >/dev/null
settle 1
ask press "Subsonic" -1 >/dev/null
settle 1
wtype "http://127.0.0.1:$port"
settle 0.5 150
wtype -k Return
settle 2
addressclick "Name (optional)"
settle 0.5 150
wtype Named
addressclick "User name"
settle 0.5 150
wtype other
wtype -k Return
named() { rpc libraries.list '{}' | jsonq "int('Named' in [l['name'] for l in d])"; }
is_named() { [ "$(named)" = 1 ]; }
wait_until "a typed name names the server library" 15 is_named
shot addserver-named
fact "a typed name names the server library" "$(named)" 1

# Servers that answer only with something more than a password
here_dir=$(dirname "$LIB")
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=home -addext "subjectAltName=IP:127.0.0.1" \
    -keyout "$W/server/key.pem" -out "$W/server/cert.pem" 2>"$W/out/openssl.log"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=me -addext "extendedKeyUsage=clientAuth" \
    -keyout "$W/server/clientkey.pem" -out "$W/server/client.pem" 2>>"$W/out/openssl.log"
openssl pkcs12 -export -in "$W/server/client.pem" -inkey "$W/server/clientkey.pem" -passout pass:certpw -out "$W/server/me.p12" 2>>"$W/out/openssl.log"
FAKE_HEADER="X-Access-Key: s3cret" python3 -I "$here_dir/fakesubsonic.py" "$W/server/manifest.json" "$W/server/port4" 2>"$W/out/fakesubsonic4.log" &
SERVER_PIDS="$SERVER_PIDS $!"
python3 -I "$here_dir/fakesubsonic.py" "$W/server/manifest.json" "$W/server/port5" "$W/server/cert.pem" "$W/server/key.pem" "$W/server/client.pem" \
    2>"$W/out/fakesubsonic5.log" &
SERVER_PIDS="$SERVER_PIDS $!"
wait_for "the header server's port" 30 test -s "$W/server/port4"
wait_for "the certificate server's port" 30 test -s "$W/server/port5"
# openDialog ADDRESS: the Add library dialog at a Subsonic server, with the address checked
openDialog() {
    ui settings libraries
    settle 2
    ask press "Add library" 0 >/dev/null
    settle 1
    ask press Server -1 >/dev/null
    settle 1
    ask press "Subsonic" -1 >/dev/null
    settle 1
    wtype "$1"
    wtype -k Return
    settle 3
}
# fill LABEL TEXT: types into the dialog's field of that label
fill() {
    addressclick "$1"
    settle 0.5 150
    wtype "$2"
    settle 0.5 150
}
# signIn USER: signs in and adds; the library is named after the address
signIn() {
    fill "User name" "$1"
    wtype -k Return
}
has() { rpc libraries.list '{}' | jsonq "[bool(l['config'].get('$2')) for l in d if l.get('config', {}).get('username') == '$1']"; }

openDialog "http://127.0.0.1:$(cat "$W/server/port4")"
shot addserver-header-asked
fact "a refusal is named" "$(refusal "The address refused the request")" 1
fact "a refusal shows the header fields" "$(ask shown "Header name")" 1
fill "Header name" "X-Access-Key"
fill "Header value" "s3cret"
ask press "Try again" -1 >/dev/null
settle 3
shot addserver-header-form
fact "with the header the sign-in follows" "$(ask shown "User name")" 1
signIn proxied
wait_until "the server behind the proxy is added" 20 eval '[ "$(has proxied headers)" = "[True]" ]'
fact "it keeps the header" "$(has proxied headers)" "[True]"
wtype -k Escape
settle 1

openDialog "https://127.0.0.1:$(cat "$W/server/port5")"
fact "its certificate is offered first" "$([ "$(ask press Accept -1)" -ge 1 ] && echo 1)" 1
settle 3
shot addserver-cert-asked
fact "the wanted client certificate is named" "$(refusal "The server asks for a client certificate")" 1
fill "Client certificate (.p12 or .pfx)" "$W/server/me.p12"
fill "Certificate password" "certpw"
ask press "Try again" -1 >/dev/null
settle 3
shot addserver-cert-form
fact "with the certificate the sign-in follows" "$(ask shown "User name")" 1
signIn certified
wait_until "the server that wants a certificate is added" 20 eval '[ "$(has certified clientCert)" = "[True]" ]'
fact "it keeps the certificate" "$(has certified clientCert)" "[True]"
wtype -k Escape
settle 1

# a library moved to a server behind the proxy asks for its header like a new one
named_id=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["name"] == "Named"][0]')
ui settings "libraries/$named_id"
settle 2
ask press Server 0 >/dev/null
settle 1
addressclick "http://127.0.0.1:$port"
settle 0.5 150
wtype -M ctrl -k a -m ctrl
wtype "http://127.0.0.1:$(cat "$W/server/port4")"
settle 0.5 150
fill "Password" "pw"
ask press "Test connection" -1 >/dev/null
settle 3
shot addserver-moved-asked
fact "and says why" "$(refusal "The address refused the request")" 1
fact "a move that is refused shows the header fields" "$(ask shown "Header name")" 1
# a test that fails again no longer says what the address check said
ask press "Test connection" -1 >/dev/null
settle 3
shot addserver-moved-again
fact "a later failure drops the old reason" "$(ask shown "The address refused the request")" 0
fill "Header name" "X-Access-Key"
fill "Header value" "s3cret"
ask press "Test connection" -1 >/dev/null
settle 3
shot addserver-moved-tested
fact "with the header the test passes" "$([ "$(ask shown "Connected")" -ge 1 ] && echo 1)" 1
ask press Save -1 >/dev/null
moved() { rpc libraries.list '{}' | jsonq "[(l['config']['url'].endswith(':$(cat "$W/server/port4")'), l['config'].get('headers'), l.get('available')) for l in d if l['id'] == '$named_id'][0]"; }
wait_until "the library moves with its header" 20 eval '[ "$(moved)" = "(True, ['"'"'X-Access-Key'"'"'], True)" ]'
fact "the library moves with its header" "$(moved)" "(True, ['X-Access-Key'], True)"
settle 1
shot addserver-moved

# Add library asked for from outside the settings: inline from closed, in the separate window last on another page,
# and inline again with that window hidden on Libraries
opens() { # opens WHERE
    ui addLibrary ""
    settle 2
    shot "addserver-outside-$1"
    fact "Add library opens its dialog, $1" "$(ask shown "Music folder")" 1
    wtype -k Escape
    settle 1
    ui closeSettings
    settle 1
}
ui closeSettings
ui pref settingsWindow '"inline"'
settle 1
opens inline
ui pref settingsWindow '"window"'
ui settings general
settle 1.5
ui closeSettings
opens window
ui settings libraries
settle 1.5
ui closeSettings
ui pref settingsWindow '"inline"'
settle 1
opens inline-after-window

[ "$failed" = 0 ]
