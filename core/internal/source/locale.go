package source

import (
	"os"
	"strings"
)

// SystemLanguage is the two-letter language of the locale ("de_DE.UTF-8"),
// empty for the C and POSIX locales, "C.UTF-8" included.
func SystemLanguage() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		l, _, _ := strings.Cut(os.Getenv(v), "_")
		l, _, _ = strings.Cut(l, ".")
		if l != "" && l != "C" && l != "POSIX" {
			return strings.ToLower(l)
		}
	}
	return ""
}
