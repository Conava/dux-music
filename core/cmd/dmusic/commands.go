package main

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/player"
	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

var rootCmd = &cobra.Command{
	Use:           "dmusic",
	Short:         "Dux Music",
	Long:          "Dux Music plays local sources and streams from (Open)Subsonic, Jellyfin and YouTube Music.",
	Args:          cobra.NoArgs,
	SilenceErrors: true,
	PersistentPreRun: func(cmd *cobra.Command, _ []string) {
		cmd.SilenceUsage = true
	},
	RunE: func(*cobra.Command, []string) error { return showWindow() },
}

var shellDir string

var showCmd = &cobra.Command{
	Use:   "show",
	Short: "Open the window (starting the daemon if needed), or raise it",
	Args:  cobra.NoArgs,
	RunE:  func(*cobra.Command, []string) error { return showWindow() },
}

var miniCmd = &cobra.Command{
	Use:   "mini",
	Short: "Open the mini player (starting the daemon if needed), or raise it",
	Args:  cobra.NoArgs,
	RunE:  func(*cobra.Command, []string) error { return openWindow("mini") },
}

func showWindow() error { return openWindow("") }

// openWindow opens or raises the window of that name, "" the main one.
func openWindow(window string) error {
	dir := shellDir
	if dir == "" {
		dir = os.Getenv("DMUSIC_SHELL_DIR")
	}
	params := map[string]any{}
	if window != "" {
		params["window"] = window
	}
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		params["shellDir"] = abs
		// A daemon this starts takes the tree from its environment: it
		// runs a tree from IPC only in a dev build.
		if err := os.Setenv("DMUSIC_SHELL_DIR", abs); err != nil {
			return err
		}
	}
	return call(true, "ui.show", params, nil)
}

var resumeCmd = &cobra.Command{
	Use:   "resume",
	Short: "Play the last queue from where it stopped, also after a restart",
	Args:  cobra.NoArgs,
	RunE:  func(*cobra.Command, []string) error { return statusCall("player.resume", nil) },
}

var shuffleCmd = &cobra.Command{
	Use:   "shuffle <on|off|toggle|tracks|favorites|library NAME|playlist NAME>",
	Short: "Shuffle the queue or restore its order, or play all tracks, the favorites, a source or a playlist shuffled",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(_ *cobra.Command, args []string) error {
		params := map[string]any{"from": args[0]}
		switch {
		case args[0] == "on" || args[0] == "off" || args[0] == "toggle":
			if len(args) == 2 {
				return fmt.Errorf("unexpected argument %q", args[1])
			}
			return shuffleQueue(args[0])
		case (args[0] == "library" || args[0] == "playlist") && len(args) != 2:
			return fmt.Errorf("shuffle %s needs a name", args[0])
		case len(args) == 2:
			params["name"] = args[1]
		}
		return statusCall("player.shuffleFrom", params)
	},
}

func shuffleQueue(mode string) error {
	on := mode == "on"
	if mode == "toggle" {
		var st player.Status
		if err := call(true, "player.status", nil, &st); err != nil {
			return err
		}
		on = !st.Shuffle
	}
	return statusCall("player.shuffle", map[string]any{"on": on})
}

// oneOf accepts the given number of arguments, each one of valid.
func oneOf(min, max int, valid ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.RangeArgs(min, max)(cmd, args); err != nil {
			return err
		}
		for _, a := range args {
			if !slices.Contains(valid, a) {
				return fmt.Errorf("invalid argument %q for %q: use %s", a, cmd.CommandPath(), strings.Join(valid, ", "))
			}
		}
		return nil
	}
}

var repeatCmd = &cobra.Command{
	Use:       "repeat <off|all|one>",
	Short:     "Set the repeat mode",
	Args:      oneOf(1, 1, "off", "all", "one"),
	ValidArgs: []string{"off", "all", "one"},
	RunE: func(_ *cobra.Command, args []string) error {
		return statusCall("player.repeat", map[string]any{"mode": args[0]})
	},
}

var continueCmd = &cobra.Command{
	Use:       "continue <similar|random|off>",
	Short:     "Set how this queue continues when it runs out",
	Args:      oneOf(1, 1, "similar", "random", "off"),
	ValidArgs: []string{"similar", "random", "off"},
	RunE: func(_ *cobra.Command, args []string) error {
		if err := call(true, "queue.continue", map[string]any{"mode": args[0]}, nil); err != nil {
			return err
		}
		return statusCall("player.status", nil)
	},
}

var keepPlayingCmd = &cobra.Command{
	Use:       "keep-playing <on|off>",
	Short:     "Fill the queue with similar songs when it runs out, or stop",
	Args:      oneOf(1, 1, "on", "off"),
	ValidArgs: []string{"on", "off"},
	RunE: func(_ *cobra.Command, args []string) error {
		if err := call(true, "queue.keepPlaying", map[string]any{"on": args[0] == "on"}, nil); err != nil {
			return err
		}
		return statusCall("player.status", nil)
	},
}

var muteCmd = &cobra.Command{
	Use:       "mute [on|off]",
	Short:     "Mute or unmute; without an argument, toggle",
	Args:      oneOf(0, 1, "on", "off"),
	ValidArgs: []string{"on", "off"},
	RunE: func(_ *cobra.Command, args []string) error {
		params := map[string]any{}
		if len(args) == 1 {
			params["muted"] = args[0] == "on"
		}
		return statusCall("player.mute", params)
	},
}

var favoriteCmd = &cobra.Command{
	Use:       "favorite [on|off]",
	Short:     "Add the playing song to the favorites or remove it; without an argument, toggle",
	Args:      oneOf(0, 1, "on", "off"),
	ValidArgs: []string{"on", "off"},
	RunE: func(_ *cobra.Command, args []string) error {
		var st player.Status
		if err := call(true, "player.status", nil, &st); err != nil {
			return err
		}
		t := st.Track
		if t == nil {
			return errors.New("nothing is playing")
		}
		on := !t.Favorite
		if len(args) == 1 {
			on = args[0] == "on"
		}
		done := "Added %s to the favorites\n"
		if !on {
			done = "Removed %s from the favorites\n"
		}
		return report("marks.setFavorite", map[string]any{"library": t.Library, "kind": source.ItemTrack, "id": t.ID, "favorite": on}, done, t.Title)
	},
}

var speedCmd = &cobra.Command{
	Use:   "speed <0.5-2>",
	Short: "Set the playback speed; needs mpv",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		var st player.Status
		if err := call(true, "player.status", nil, &st); err != nil {
			return err
		}
		if !st.CanChangeSpeed {
			return errors.New("changing the speed needs mpv")
		}
		return report("settings.set", map[string]any{"speed": args[0]}, "Speed %s\n", args[0])
	},
}

var preservePitchCmd = &cobra.Command{
	Use:       "preserve-pitch [on|off]",
	Short:     "Keep the pitch at another speed or let it follow, needs mpv; without an argument, toggle",
	Args:      oneOf(0, 1, "on", "off"),
	ValidArgs: []string{"on", "off"},
	RunE: func(_ *cobra.Command, args []string) error {
		var st player.Status
		if err := call(true, "player.status", nil, &st); err != nil {
			return err
		}
		if !st.CanPreservePitch {
			return errors.New("preserving the pitch needs mpv")
		}
		on := len(args) == 1 && args[0] == "on"
		if len(args) == 0 {
			var r struct {
				Settings settings.Settings `json:"settings"`
			}
			if err := call(true, "settings.get", nil, &r); err != nil {
				return err
			}
			on = !r.Settings.PreservePitch
		}
		state := "off"
		if on {
			state = "on"
		}
		return report("settings.set", map[string]any{"preservePitch": on}, "Preserve pitch %s\n", state)
	},
}

var sleepCmd = &cobra.Command{
	Use:   "sleep <minutes|end|off|after <number>>",
	Short: "Stop after some minutes, at the end of the track or of a queue entry, or cancel the sleep timer",
	Long: "Stop after some minutes, at the end of the track, or after a queue entry.\n" +
		"`sleep after <number>` takes the entry's number as `dmusic queue` shows it.",
	DisableFlagParsing: true,
	ValidArgs:          []string{"end", "off", "after"},
	RunE: func(cmd *cobra.Command, args []string) error {
		args, done, err := signedArgs(cmd, args)
		if done || err != nil {
			return err
		}
		params, err := sleepParams(args)
		if err != nil {
			return err
		}
		return statusCall("player.sleep", params)
	},
}

// sleepParams turns the sleep arguments into a player.sleep request.
func sleepParams(args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, errors.New("sleep needs minutes, end, off or after <number>")
	}
	if args[0] == "after" {
		if len(args) != 2 {
			return nil, errors.New("give the queue number: dmusic sleep after <number>")
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 {
			return nil, fmt.Errorf("%q is not a queue number", args[1])
		}
		return map[string]any{"mode": "afterEntry", "index": n - 1}, nil
	}
	if len(args) != 1 {
		return nil, fmt.Errorf("unexpected argument %q", args[1])
	}
	switch args[0] {
	case "end":
		return map[string]any{"endOfTrack": true}, nil
	case "off":
		return map[string]any{"off": true}, nil
	}
	if m, err := strconv.ParseFloat(args[0], 64); err != nil || m <= 0 || math.IsInf(m, 0) {
		return nil, errors.New("minutes must be a positive number")
	}
	return map[string]any{"minutes": args[0]}, nil
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show version information",
	RunE: func(_ *cobra.Command, _ []string) error {
		if jsonOutput {
			return printJSON(map[string]string{"version": Version, "commit": Commit, "buildTime": BuildTime})
		}
		fmt.Printf("dmusic %s (commit %s, built %s)\n", Version, Commit, BuildTime)
		return nil
	},
}

func init() {
	queueCmd.AddCommand(queueSaveCmd)
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "Output JSON for programmatic usage (where supported)")
	rootCmd.AddCommand(versionCmd, daemonCmd, ipcCmd, playCmd, statusCmd, queueCmd, seekCmd, volumeCmd, quitCmd,
		showCmd, miniCmd, resumeCmd, shuffleCmd, repeatCmd, continueCmd, keepPlayingCmd, muteCmd, favoriteCmd, speedCmd, preservePitchCmd, sleepCmd)
	showCmd.Flags().StringVarP(&shellDir, "config", "c", "", "quickshell dir to run instead of the embedded UI (env: DMUSIC_SHELL_DIR)")
	rootCmd.Flags().StringVarP(&shellDir, "config", "c", "", "quickshell dir to run instead of the embedded UI (env: DMUSIC_SHELL_DIR)")
	for _, c := range []struct{ use, short, method string }{
		{"toggle", "Play or pause", "player.toggle"},
		{"pause", "Pause", "player.pause"},
		{"stop", "Stop playback", "player.stop"},
		{"next", "Skip to the next track", "player.next"},
		{"previous", "Restart the track, or go back if it just started", "player.previous"},
	} {
		rootCmd.AddCommand(&cobra.Command{
			Use:   c.use,
			Short: c.short,
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return statusCall(c.method, nil) },
		})
	}
}

// statusCall runs a player method, starting the daemon if needed, and prints
// the resulting status.
func statusCall(method string, params map[string]any) error {
	var st player.Status
	if err := call(true, method, params, &st); err != nil {
		return err
	}
	return printStatus(st)
}

func clock(sec float64) string {
	s := int(math.Max(sec, 0))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func printStatus(st player.Status) error {
	if jsonOutput {
		return printJSON(st)
	}
	if st.Track == nil {
		fmt.Printf("%s, queue empty, volume %.0f\n", st.State, st.Volume)
		return nil
	}
	t := st.Track
	modes := ""
	if st.Shuffle {
		modes += "  shuffle"
	}
	if st.Repeat != "" && st.Repeat != player.RepeatOff {
		modes += "  repeat " + st.Repeat
	}
	if st.Muted {
		modes += "  muted"
	}
	switch st.Sleep.Mode {
	case player.SleepTimer:
		modes += "  sleep at " + time.Unix(st.Sleep.At, 0).Format("15:04")
	case player.SleepEndOfTrack:
		modes += "  sleep at end of track"
	case player.SleepAfterEntry:
		modes += "  sleep after a queue entry"
	}
	fmt.Printf("%s: %s - %s (%s)  %s / %s  volume %.0f  [%d/%d]%s\n",
		st.State, t.Artist, t.Title, t.Album, clock(st.Position), clock(st.Duration), st.Volume, st.Index+1, st.Length, modes)
	if st.Error != "" {
		fmt.Printf("error: %s\n", st.Error)
	}
	return nil
}

var playCmd = &cobra.Command{
	Use:   "play [path...]",
	Short: "Play files and folders, or resume with no arguments",
	Long:  "Play files and folders, or resume with no arguments. Returns while a track that is slow to start still loads.",
	RunE: func(_ *cobra.Command, args []string) error {
		if len(args) == 0 {
			return statusCall("player.play", nil)
		}
		paths := make([]any, 0, len(args))
		for _, a := range args {
			abs, err := filepath.Abs(a)
			if err != nil {
				return err
			}
			paths = append(paths, abs)
		}
		var reply struct {
			player.Status
			Skipped int `json:"skipped"`
		}
		if err := call(true, "player.play", map[string]any{"paths": paths}, &reply); err != nil {
			return err
		}
		if reply.Skipped > 0 {
			fmt.Fprintf(os.Stderr, "skipped %s whose tags couldn't be read\n", count(reply.Skipped, "file", "files"))
		}
		if jsonOutput {
			return printJSON(reply)
		}
		return printStatus(reply.Status)
	},
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show what is playing",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		if statusFormat == "" {
			return statusCall("player.status", nil)
		}
		var st player.Status
		if err := call(false, "player.status", nil, &st); err != nil {
			return err
		}
		fmt.Println(formatStatus(statusFormat, st, libraryNames()))
		return nil
	},
}

// Flag parsing is off for seek and volume so "-10" is a value, not a flag.
func signedArgs(cmd *cobra.Command, args []string) ([]string, bool, error) {
	var out []string
	for _, a := range args {
		switch a {
		case "-h", "--help":
			return nil, true, cmd.Help()
		case "--json":
			jsonOutput = true
		default:
			out = append(out, a)
		}
	}
	return out, false, nil
}

var seekCmd = &cobra.Command{
	Use:                "seek <[+|-]seconds|m:ss>",
	Short:              "Seek to a position, or by an offset with + or -",
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		args, done, err := signedArgs(cmd, args)
		if done || err != nil {
			return err
		}
		if len(args) != 1 {
			return fmt.Errorf("seek takes one position")
		}
		pos, relative, err := parseOffset(args[0])
		if err != nil {
			return err
		}
		return statusCall("player.seek", map[string]any{"position": pos, "relative": relative})
	},
}

var volumeCmd = &cobra.Command{
	Use:                "volume [[+|-]level]",
	Short:              "Show or set the volume (0-100, up to 130 with volume above 100% allowed)",
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		args, done, err := signedArgs(cmd, args)
		if done || err != nil {
			return err
		}
		if len(args) > 1 {
			return fmt.Errorf("volume takes one level")
		}
		if len(args) == 0 {
			return statusCall("player.status", nil)
		}
		level, relative, err := parseOffset(args[0])
		if err != nil {
			return err
		}
		var before player.Status
		if relative {
			if err := call(true, "player.status", nil, &before); err != nil {
				return err
			}
		}
		var st player.Status
		if err := call(true, "player.volume", map[string]any{"level": level, "relative": relative}, &st); err != nil {
			return err
		}
		if err := printStatus(st); err != nil {
			return err
		}
		if note := volumeCapNote(level, relative, before.Volume, st.VolumeMax); note != "" && !jsonOutput {
			fmt.Println(note)
		}
		return nil
	},
}

// volumeCapNote says the volume was held at max, or "" when it was not.
func volumeCapNote(level float64, relative bool, before, max float64) string {
	target := level
	if relative {
		target += before
	}
	if max <= 0 || target <= max {
		return ""
	}
	return fmt.Sprintf("volume capped at %.0f%%", max)
}

// parseOffset reads "30", "1:30", "+10" and "-10"; a sign makes it relative.
func parseOffset(s string) (float64, bool, error) {
	relative := strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-")
	sign := 1.0
	if strings.HasPrefix(s, "-") {
		sign = -1
	}
	body := strings.TrimLeft(s, "+-")
	var total float64
	for part := range strings.SplitSeq(body, ":") {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil || v < 0 {
			return 0, false, fmt.Errorf("%q is not a number or m:ss", s)
		}
		total = total*60 + v
	}
	return sign * total, relative, nil
}

var queueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Show the queue",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		var q player.QueueSnapshot
		if err := call(true, "queue.list", nil, &q); err != nil {
			return err
		}
		if jsonOutput {
			return printJSON(q)
		}
		if len(q.Items) == 0 {
			fmt.Println("queue empty")
			return nil
		}
		names := libraryNames()
		from := originWords(q.Origin, names)
		if q.Origin.Modified {
			from += ", modified"
		}
		fmt.Printf("from %s, shuffle %s, repeat %s\n", from, map[bool]string{true: "on", false: "off"}[q.Shuffle], q.Repeat)
		for i, it := range q.Items {
			mark := " "
			if i == q.Index {
				mark = ">"
			}
			t := it.Track
			fmt.Printf("%s %3d  %s - %s  %s  [%s]\n", mark, i+1, t.Artist, t.Title, clock(t.Duration), libraryLabel(t.Library, names))
		}
		return nil
	},
}

// originWords names where a queue came from: album "X", favorites, files.
func originWords(o player.Origin, libraries map[string]string) string {
	name := o.Name
	if name == "" && o.Kind == "library" {
		name = libraryLabel(cmp.Or(o.Library, o.ID), libraries)
	}
	switch {
	case o.Kind == "adhoc" && name == "":
		return "files"
	case o.Kind == "adhoc":
		return strconv.Quote(name)
	case name == "" || o.Kind == "favorites" || o.Kind == "tracks":
		return o.Kind
	}
	return o.Kind + " " + strconv.Quote(name)
}

// libraryLabel is a library's name, or its id when the name is unknown.
func libraryLabel(id string, libraries map[string]string) string {
	if name, ok := libraries[id]; ok && name != "" {
		return name
	}
	return id
}

var queueSaveCmd = &cobra.Command{
	Use:   "save <name>",
	Short: "Save the queue as a new local playlist",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		var p playlists.Playlist
		if err := call(true, "localPlaylists.saveQueue", map[string]any{"name": args[0]}, &p); err != nil {
			return err
		}
		if jsonOutput {
			return printJSON(p)
		}
		fmt.Printf("saved %s as playlist %s (%s)\n", strconv.Quote(p.Name), p.ID, count(p.TrackCount, "track", "tracks"))
		return nil
	},
}

var quitCmd = &cobra.Command{
	Use:   "quit",
	Short: "Stop the daemon and playback",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		if err := quitDaemon(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return nil
	},
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func count(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, many))
}
