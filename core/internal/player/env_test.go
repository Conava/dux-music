package player

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWhatMPVIsStartedWith(t *testing.T) {
	args := baseArgs("s")
	assert.Contains(t, args, "--tls-verify=yes")
	assert.Contains(t, args, "--access-references=no")

	// Every playback stream opts out of the output WirePlumber remembers for
	// the app, in the one PIPEWIRE_PROPS a process can have.
	const off = "PIPEWIRE_PROPS={ state.restore-target = false"
	for name, tc := range map[string]struct {
		inherited string
		env, want []string
	}{
		"no env":              {want: []string{off + " }"}},
		"joins the env's":     {env: []string{"PIPEWIRE_PROPS={ node.linger = true }"}, want: []string{off + " node.linger = true }"}},
		"keeps other entries": {env: []string{"A=b"}, want: []string{"A=b", off + " }"}},
		"keeps the user's":    {inherited: "{ node.latency = 1024/48000 }", want: []string{off + " node.latency = 1024/48000 }"}},
		"user's bare list":    {inherited: "node.latency = 1024/48000", want: []string{off + " node.latency = 1024/48000 }"}},
		"env over the user's": {inherited: "{ node.linger = false }", env: []string{"PIPEWIRE_PROPS={ node.linger = true }"}, want: []string{off + " node.linger = true }"}},
	} {
		env := append([]string(nil), tc.env...)
		assert.Equal(t, tc.want, playEnv(tc.inherited, env), name)
		assert.Equal(t, tc.env, env, "%s: the caller's env is compared later, so it stays", name)
	}

	// mpv would hand the relay's address, which carries the sign-in, to a proxy.
	const local = "127.0.0.1,localhost,::1"
	for name, tc := range map[string]struct{ set, added []string }{
		"none set":     {[]string{"http_proxy=http://p:8080"}, []string{"no_proxy=" + local, "NO_PROXY=" + local}},
		"one is kept":  {[]string{"NO_PROXY=.lan"}, []string{"no_proxy=.lan," + local, "NO_PROXY=.lan," + local}},
		"both differ":  {[]string{"no_proxy=a", "NO_PROXY=b"}, []string{"no_proxy=a," + local, "NO_PROXY=b," + local}},
		"everything":   {[]string{"no_proxy=*"}, []string{"no_proxy=*", "NO_PROXY=*"}},
		"one of them":  {[]string{"no_proxy=a", "NO_PROXY=*"}, []string{"no_proxy=a," + local, "NO_PROXY=*"}},
		"the last one": {[]string{"no_proxy=a", "no_proxy=c"}, []string{"no_proxy=c," + local, "NO_PROXY=c," + local}},
	} {
		want := append(append([]string(nil), tc.set...), tc.added...)
		assert.Equal(t, want, loopbackDirect(tc.set), name)
	}
}
