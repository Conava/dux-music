package winrules

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRulesWithTheToolsOnThePath(t *testing.T) {
	s := testenv.NewSteps(t)
	ctx := context.Background()
	bin, dir := t.TempDir(), t.TempDir()
	calls := filepath.Join(bin, "calls")
	tool := func(name, body string) {
		require.NoError(s, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho "+name+` "$3" >> `+calls+"\n"+body), 0o700))
	}
	t.Setenv("PATH", bin)
	for _, env := range []string{"NIRI_SOCKET", "MANGO_INSTANCE_SIGNATURE", "XDG_CURRENT_DESKTOP", "DMUSIC_WINRULES"} {
		t.Setenv(env, "")
	}
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "x")

	s.Step("without dms the rule is shown to add by hand")
	st := New(dir).Status()
	assert.Equal(s, ModeManual, st.Mode)
	assert.NotEmpty(s, st.Snippet)

	s.Step("with dms it is added and Hyprland reloads")
	tool("dms", "echo '"+listed(appIDMatch, true)+"'\n")
	tool("hyprctl", "exit 0\n")
	service := New(dir)
	assert.Equal(s, ModeShell, service.Status().Mode)
	st, err := service.Seed(ctx)
	require.NoError(s, err)
	assert.True(s, st.Active)
	got, err := os.ReadFile(calls)
	require.NoError(s, err)
	assert.Contains(s, string(got), "hyprctl")

	s.Step("a failing tool says why")
	tool("dms", "echo 'no rules here' >&2; exit 1\n")
	_, err = service.Refresh(ctx)
	assert.ErrorContains(s, err, "no rules here")

	s.Step("a damaged record of seeded compositors counts as none")
	require.NoError(s, os.WriteFile(filepath.Join(dir, fileName), []byte("{"), 0o600))
	assert.Empty(s, New(dir).seeded)

	s.Step("mango is told over its socket and may refuse")
	socket := filepath.Join(testenv.SocketDir(t), "mango")
	l, err := net.Listen("unix", socket)
	require.NoError(s, err)
	defer l.Close()
	replies := make(chan string, 2)
	replies <- `{"success":true}`
	replies <- `{"success":false}`
	go func() {
		for reply := range replies {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			if strings.TrimSpace(line) == "dispatch reload_config" {
				_, _ = c.Write([]byte(reply + "\n"))
			}
			_ = c.Close()
		}
	}()
	t.Setenv("MANGO_INSTANCE_SIGNATURE", socket)
	require.NoError(s, reload(ctx, "mango"))
	assert.ErrorContains(s, reload(ctx, "mango"), "mango refused")
	close(replies)
	require.NoError(s, reload(ctx, "niri"))
	t.Setenv("MANGO_INSTANCE_SIGNATURE", "")
	assert.ErrorContains(s, reload(ctx, "mango"), "not set")
}
