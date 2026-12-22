.pragma library

// The sign-in through a window of the app's own, as libraries.windowSignInState reports it.

// {phase: "waiting" | "signedIn" | "closed" | "timedOut" | "failed", open, ticket, account, code}
function waiting() {
    return {
        "phase": "waiting",
        "open": false,
        "ticket": "",
        "account": "",
        "code": ""
    };
}

function next(state, reply) {
    const to = patch => Object.assign({}, state, patch);
    const ended = (phase, code) => to({
            "phase": phase,
            "open": false,
            "code": code
        });
    if (reply.error) {
        // any other failure says nothing about the window; the next ask does
        if (reply.code !== "sessionNotFound")
            return state;
        return state.phase === "signedIn" ? to({
            "open": false
        }) : ended("failed", "signInExpired");
    }
    switch (reply.state) {
    case "waiting":
        return to({
            "open": reply.windowOpen
        });
    case "signedIn":
        {
            const ticket = reply.ticket ?? state.ticket;
            if (ticket === "")
                return ended("failed", "signInExpired");
            return to({
                "phase": "signedIn",
                "open": reply.windowOpen,
                "ticket": ticket,
                "account": reply.account
            });
        }
    case "failed":
        return ended("failed", reply.errorCode);
    }
    return ended(reply.state, "");
}

function polls(state) {
    return state.phase === "waiting" || state.phase === "signedIn" && state.open;
}

// the arguments of a shell line, each as written: quotes and backslashes keep a space inside one
function words(line) {
    const out = [];
    let word = "";
    let quoted = false;
    for (let i = 0; i < line.length; i++) {
        const c = line[i];
        if (c === " " && !quoted) {
            if (word !== "")
                out.push(word);
            word = "";
            continue;
        }
        if (c === "'")
            quoted = !quoted;
        else if (c === "\\" && !quoted)
            word += line[i++];
        word += line[i];
    }
    if (word !== "")
        out.push(word);
    return out;
}

// the command of the browser chosen as "browser\nsource", else the default browser's
function command(commands, key) {
    return commands.find(c => c.browser + "\n" + c.source === key) ?? commands.find(c => c.default) ?? commands[0] ?? null;
}
