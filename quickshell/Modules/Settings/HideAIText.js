.pragma library

const listUrl = "https://github.com/Override92/AiSList";

// The sentence with its %1 as the AiSList link, as rich text.
function html(sentence) {
    return sentence.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace("%1", "<a href=\"" + listUrl + "\">AiSList</a>");
}

function plain(sentence) {
    return sentence.replace("%1", "AiSList");
}
