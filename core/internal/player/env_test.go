package player

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every playback stream opts out of the output WirePlumber remembers for the
// app, in the one PIPEWIRE_PROPS a process can have.
func TestPlayEnv(t *testing.T) {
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
}
