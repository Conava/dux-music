package winrules

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetect(t *testing.T) {
	for env, want := range map[string]string{
		"HYPRLAND_INSTANCE_SIGNATURE=x": "hyprland",
		"NIRI_SOCKET=/run/niri.sock":    "niri",
		"MANGO_INSTANCE_SIGNATURE=/s":   "mango",
		"XDG_CURRENT_DESKTOP=Mango":     "mango",
		"XDG_CURRENT_DESKTOP=GNOME":     "",
	} {
		k, v, _ := strings.Cut(env, "=")
		assert.Equal(t, want, Detect(func(key string) string {
			if key == k {
				return v
			}
			return ""
		}), env)
	}
}

// The rule is what the shell's own floating rule looks like, for our app id.
func TestArgv(t *testing.T) {
	add := addArgv("niri")
	assert.Equal(t, []string{"dms", "config", "windowrules", "add", "niri"}, add[:5])
	var r map[string]any
	require.NoError(t, json.Unmarshal([]byte(add[5]), &r))
	assert.Equal(t, map[string]any{
		"id": RuleID, "enabled": true, "name": "Dux Music Floating Windows",
		"matchCriteria": map[string]any{"appId": `^(dev\.duxlabs\.music)$`},
		"actions":       map[string]any{"openFloating": true},
	}, r)
	assert.Equal(t, []string{"dms", "config", "windowrules", "remove", "hyprland", RuleID}, removeArgv("hyprland", RuleID))
}

func TestActive(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want bool
	}{
		"on":                 {listed(appIDMatch, true), true},
		"on without a flag":  {strings.Replace(listed(appIDMatch, true), `"enabled":true,`, "", 1), true},
		"off":                {listed(appIDMatch, false), false},
		"no floating action": {strings.Replace(listed(appIDMatch, true), `"openFloating":true`, "", 1), false},
		"another app id":     {listed(`^(org\.example\.Old)$`, true), false},
		"another rule":       {strings.Replace(listed(appIDMatch, true), RuleID, "dms-floating-windows", 1), false},
		"no rules":           {`{"rules":null}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := active(tc.out)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// listed is a dms list with our rule matching appID.
func listed(appID string, enabled bool) string {
	m, _ := json.Marshal(appID)
	return `{"rules":[{"id":"` + RuleID + `","enabled":` + strconv.FormatBool(enabled) + `,"matchCriteria":{"appId":` + string(m) + `},"actions":{"openFloating":true}}]}`
}

// fake keeps a rules list the way dms would and records every command.
type fake struct {
	on   bool
	cmds []string
}

func (f *fake) run(_ context.Context, argv []string) (string, error) {
	f.cmds = append(f.cmds, argv[3])
	switch argv[3] {
	case "add":
		f.on = true
	case "remove":
		f.on = false
	}
	if f.on {
		return listed(appIDMatch, true), nil
	}
	return `{"rules":[]}`, nil
}

func service(t *testing.T, f *fake) *Service {
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
	s := New()
	s.shell, s.status.Mode = true, ModeShell
	s.run = f.run
	s.reload = func(context.Context, string) error { f.cmds = append(f.cmds, "reload"); return nil }
	return s
}

// The compositor's config is the user's: starting and reading never write to it.
func TestOnlySetWritesRules(t *testing.T) {
	f := &fake{}
	ctx := context.Background()
	s := service(t, f)
	for _, on := range []bool{false, true, false} {
		if on != f.on {
			_, err := s.Set(ctx, on)
			require.NoError(t, err)
		}
		f.cmds = nil
		s = service(t, f)
		st, err := s.Refresh(ctx)
		require.NoError(t, err)
		assert.Equal(t, on, st.Active)
		assert.Equal(t, []string{"list"}, f.cmds)
	}
}

// winrules.status runs in parallel with writes: a list that started before
// a Set must not overwrite what the Set did.
func TestRefreshOverlappingSetKeepsTheSet(t *testing.T) {
	ctx := context.Background()
	s := service(t, &fake{})
	listing, release := make(chan struct{}), make(chan struct{})
	s.run = func(_ context.Context, argv []string) (string, error) {
		if argv[3] == "list" {
			close(listing)
			<-release
		}
		return `{"rules":[]}`, nil
	}
	done := make(chan Status)
	go func() {
		st, _ := s.Refresh(ctx)
		done <- st
	}()
	<-listing
	_, err := s.Set(ctx, true)
	require.NoError(t, err)
	close(release)
	assert.True(t, (<-done).Active)
	assert.True(t, s.Status().Active)
}

// Where the compositor can pin a window, a second rule keeps the mini player
// above the others; it comes and goes with Open floating.
func TestMiniPlayerRule(t *testing.T) {
	for comp, pins := range map[string]bool{"hyprland": true, "niri": false, "mango": false} {
		t.Run(comp, func(t *testing.T) {
			var added, removed []string
			s := service(t, &fake{})
			s.comp = comp
			s.run = func(_ context.Context, argv []string) (string, error) {
				switch argv[3] {
				case "add":
					var r struct{ ID string }
					require.NoError(t, json.Unmarshal([]byte(argv[5]), &r))
					added = append(added, r.ID)
				case "remove":
					removed = append(removed, argv[5])
				}
				return "", nil
			}
			want := []string{RuleID}
			if pins {
				want = append(want, miniRuleID)
			}
			_, err := s.Set(context.Background(), true)
			require.NoError(t, err)
			_, err = s.Set(context.Background(), false)
			require.NoError(t, err)
			assert.Equal(t, want, added)
			assert.Equal(t, want, removed)
		})
	}
	var r map[string]any
	require.NoError(t, json.Unmarshal([]byte(miniAddArgv("hyprland")[5]), &r))
	assert.Equal(t, map[string]any{"appId": `^(dev\.duxlabs\.music)$`, "title": `^(Mini player)$`}, r["matchCriteria"])
	assert.Equal(t, map[string]any{"openFloating": true, "pin": true}, r["actions"])
}

// Without the shell the rules are added by hand.
func TestSnippets(t *testing.T) {
	for comp, want := range map[string][]string{
		"hyprland": {"float = true", "pin = true", "windowrule = pin, class:^(dev\\.duxlabs\\.music)$, title:^(Mini player)$"},
		"niri":     {"open-floating true"},
		"mango":    {"isfloating:1", "isoverlay:1,appid:^dev\\.duxlabs\\.music$,title:^Mini player$"},
	} {
		for _, part := range want {
			assert.Contains(t, Snippet(comp), part, comp)
		}
	}
}
