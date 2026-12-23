package source

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSystemLanguage(t *testing.T) {
	for _, tc := range []struct{ all, messages, lang, want string }{
		{"", "", "de_DE.UTF-8", "de"},
		{"", "fr_FR", "de_DE.UTF-8", "fr"},
		{"C.UTF-8", "", "de_DE.UTF-8", "de"},
		{"C", "", "POSIX", ""},
		{"", "", "", ""},
	} {
		t.Setenv("LC_ALL", tc.all)
		t.Setenv("LC_MESSAGES", tc.messages)
		t.Setenv("LANG", tc.lang)
		assert.Equal(t, tc.want, SystemLanguage(), "%+v", tc)
	}
}
