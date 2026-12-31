// Package winrules implements "Open floating", compositor window rules for
// the player's windows: through `dms config windowrules` with Dux Shell, else
// as a snippet the user adds by hand. Only Set, the user's own toggle, may
// write to the compositor's config.
package winrules

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/capture"
)

const (
	Topic   = "winrules"
	RuleID  = "dplayer-floating-windows" // legacy id: an existing rule is found and rewritten
	timeout = 5 * time.Second
	maxOut  = 1 << 20

	ModeShell       = "shell"
	ModeManual      = "manual"
	ModeUnsupported = "unsupported"

	miniRuleID = "dmusic-mini-player"
	// miniTitle is the mini player's window title, which the rule matches
	// (quickshell/Modules/MiniWindow.qml).
	miniTitle = `^(Mini player)$`
)

// appIDMatch is the rule's pattern. The settings window is a child of the
// main one with the same app id, so one rule covers both.
const appIDMatch = `^(dev\.duxlabs\.music)$`

var rule = `{"id":"` + RuleID + `","enabled":true,"name":"Dux Music Floating Windows","matchCriteria":{"appId":` + strconv.Quote(appIDMatch) + `},"actions":{"openFloating":true}}`

// Wayland gives a window no way to stay on top, so where a compositor rule can
// pin one, a second rule does that for the mini player.
var miniRule = `{"id":"` + miniRuleID + `","enabled":true,"name":"Dux Music Mini Player","matchCriteria":{"appId":` + strconv.Quote(appIDMatch) + `,"title":` + strconv.Quote(miniTitle) + `},"actions":{"openFloating":true,"pin":true}}`

// pins reports whether dms can write a pin rule for comp.
func pins(comp string) bool { return comp == "hyprland" }

type Status struct {
	// Compositor is hyprland, niri, mango or "".
	Compositor string `json:"compositor"`
	// Mode is shell (a toggle), manual (Snippet to add by hand) or unsupported.
	Mode    string `json:"mode"`
	Active  bool   `json:"active"`
	Snippet string `json:"snippet,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Detect names the running compositor from its environment.
func Detect(getenv func(string) string) string {
	switch {
	case getenv("HYPRLAND_INSTANCE_SIGNATURE") != "":
		return "hyprland"
	case getenv("NIRI_SOCKET") != "":
		return "niri"
	case getenv("MANGO_INSTANCE_SIGNATURE") != "" || strings.Contains(strings.ToLower(getenv("XDG_CURRENT_DESKTOP")), "mango"):
		return "mango"
	}
	return ""
}

func listArgv(comp string) []string { return []string{"dms", "config", "windowrules", "list", comp} }
func addArgv(comp string) []string {
	return []string{"dms", "config", "windowrules", "add", comp, rule}
}
func miniAddArgv(comp string) []string {
	return []string{"dms", "config", "windowrules", "add", comp, miniRule}
}
func removeArgv(comp, id string) []string {
	return []string{"dms", "config", "windowrules", "remove", comp, id}
}

// Snippet is the rule to add by hand when the shell isn't there.
func Snippet(comp string) string {
	switch comp {
	case "hyprland":
		return "-- hyprland.lua\nhl.window_rule({ match = { class = \"^(dev\\\\.duxlabs\\\\.music)$\" }, float = true })\n\n" +
			"# hyprland.conf\nwindowrule = float, class:^(dev\\.duxlabs\\.music)$\n\n" +
			"-- Mini player on top, hyprland.lua\nhl.window_rule({ match = { class = \"^(dev\\\\.duxlabs\\\\.music)$\", title = \"^(Mini player)$\" }, float = true, pin = true })\n\n" +
			"# hyprland.conf\nwindowrule = pin, class:^(dev\\.duxlabs\\.music)$, title:^(Mini player)$"
	case "niri":
		return "window-rule {\n    match app-id=r#\"^dev\\.duxlabs\\.music$\"#\n    open-floating true\n}"
	case "mango":
		return "windowrule=isfloating:1,appid:^dev\\.duxlabs\\.music$\n" +
			"# Mini player on top\nwindowrule=isfloating:1,isoverlay:1,appid:^dev\\.duxlabs\\.music$,title:^Mini player$"
	}
	return ""
}

// active reads `dms config windowrules list` output. A rule for another app id
// (one from before a rename) counts as off.
func active(out string) (bool, error) {
	var list struct {
		Rules []struct {
			ID            string `json:"id"`
			Enabled       *bool  `json:"enabled"`
			MatchCriteria struct {
				AppID string `json:"appId"`
			} `json:"matchCriteria"`
			Actions struct {
				OpenFloating *bool `json:"openFloating"`
			} `json:"actions"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return false, fmt.Errorf("read window rules: %w", err)
	}
	for _, r := range list.Rules {
		if r.ID == RuleID && r.MatchCriteria.AppID == appIDMatch && (r.Enabled == nil || *r.Enabled) && r.Actions.OpenFloating != nil && *r.Actions.OpenFloating {
			return true, nil
		}
	}
	return false, nil
}

type Service struct {
	comp  string
	shell bool
	// run and reload are replaced in tests.
	run    func(ctx context.Context, argv []string) (string, error)
	reload func(ctx context.Context, comp string) error

	mu     sync.Mutex
	status Status
	// sets counts Set calls, so a Refresh that overlapped one keeps its result.
	sets int
}

func New() *Service {
	_, err := exec.LookPath("dms")
	// DMUSIC_WINRULES=off keeps test and sandbox runs from writing rules or reloading the live compositor.
	shell := err == nil && os.Getenv("DMUSIC_WINRULES") != "off"
	s := &Service{comp: Detect(os.Getenv), shell: shell, run: runCmd, reload: reload}
	s.status = Status{Compositor: s.comp, Mode: ModeUnsupported}
	switch {
	case s.comp != "" && s.shell:
		s.status.Mode = ModeShell
	case s.comp != "":
		s.status.Mode, s.status.Snippet = ModeManual, Snippet(s.comp)
	}
	return s
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Refresh reads whether the rule is in place.
func (s *Service) Refresh(ctx context.Context) (Status, error) {
	if s.Status().Mode != ModeShell {
		return s.Status(), nil
	}
	s.mu.Lock()
	sets := s.sets
	s.mu.Unlock()
	out, err := s.run(ctx, listArgv(s.comp))
	var on bool
	if err == nil {
		on, err = active(out)
	}
	s.mu.Lock()
	overlapped := s.sets != sets
	s.mu.Unlock()
	if overlapped {
		return s.Status(), nil
	}
	return s.finish(on, err)
}

// Set adds or removes the rules and has the compositor reload it.
func (s *Service) Set(ctx context.Context, enabled bool) (Status, error) {
	if s.Status().Mode != ModeShell {
		return s.Status(), errors.New("open floating needs Dux Shell; add the rule by hand")
	}
	s.mu.Lock()
	s.sets++
	s.mu.Unlock()
	argv := removeArgv(s.comp, RuleID)
	if enabled {
		argv = addArgv(s.comp)
	}
	if _, err := s.run(ctx, argv); err != nil {
		return s.finish(!enabled, err)
	}
	if pins(s.comp) {
		s.setPin(ctx, enabled)
	}
	if err := s.reload(ctx, s.comp); err != nil {
		log.Warnf("winrules: reload %s: %v", s.comp, err)
	}
	return s.finish(enabled, nil)
}

// setPin adds or removes the mini player's rule. A failure leaves Open floating
// as it was set and is only logged.
func (s *Service) setPin(ctx context.Context, enabled bool) {
	argv := removeArgv(s.comp, miniRuleID)
	if enabled {
		argv = miniAddArgv(s.comp)
	}
	if _, err := s.run(ctx, argv); err != nil {
		log.Warnf("winrules: mini player rule: %v", err)
	}
}

func (s *Service) finish(on bool, err error) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Active, s.status.Error = on, ""
	if err != nil {
		s.status.Error = err.Error()
	}
	return s.status, err
}

func runCmd(ctx context.Context, argv []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, errOut := capture.Head{Max: maxOut}, capture.Head{Max: maxOut}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %v: %s", strings.Join(argv[:min(len(argv), 4)], " "), err, strings.TrimSpace(out.String()+errOut.String()))
	}
	return out.String(), nil
}

// reload makes the compositor pick up the rule file, as the shell does
// after a rule write. niri watches its config by itself.
func reload(ctx context.Context, comp string) error {
	switch comp {
	case "hyprland":
		_, err := runCmd(ctx, []string{"hyprctl", "reload"})
		return err
	case "mango":
		return mangoReload(os.Getenv("MANGO_INSTANCE_SIGNATURE"))
	}
	return nil
}

// mangoReload sends one dispatch over mango's IPC socket, which answers
// with one JSON line and closes.
func mangoReload(socket string) error {
	if socket == "" {
		return errors.New("MANGO_INSTANCE_SIGNATURE is not set")
	}
	c, err := net.DialTimeout("unix", socket, timeout)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := c.Write([]byte("dispatch reload_config\n")); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(c, maxOut)).ReadString('\n')
	if err != nil && line == "" {
		return fmt.Errorf("no reply from mango: %w", err)
	}
	var reply struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal([]byte(line), &reply) != nil || !reply.Success {
		return fmt.Errorf("mango refused reload_config: %s", strings.TrimSpace(line))
	}
	return nil
}
