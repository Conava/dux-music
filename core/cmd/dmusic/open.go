package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/playlists"
	"github.com/duxlabs-dev/dux-music/core/internal/source/local"
)

// open is what the desktop entry runs, also for "Open with": files,
// folders and playlist files, as paths or file:// URIs. With none it only
// shows the window.
var openCmd = &cobra.Command{
	Use:   "open [path or file:// URI... | web link]",
	Short: "Play audio files, folders and playlist files or open a YouTube Music link, and show the window",
	RunE: func(_ *cobra.Command, args []string) error {
		action, err := linkAction(args, openPlay, openQueue)
		if err != nil {
			return err
		}
		if action != "" {
			if err := call(true, "links.open", map[string]any{"link": args[0], "action": action}, nil); err != nil {
				return err
			}
			// Playing and queueing leave the window alone, for keybinds and scripts.
			if action != "open" {
				return nil
			}
			return showWindow()
		}
		if len(args) == 0 {
			return showWindow()
		}
		paths, skipped := openTargets(args)
		if skipped > 0 {
			fmt.Fprintf(os.Stderr, "skipped %s that %s local audio\n", count(skipped, "entry", "entries"), plural(skipped, "isn't", "aren't"))
		}
		if len(paths) == 0 {
			return errors.New("nothing to play")
		}
		list := make([]any, len(paths))
		for i, p := range paths {
			list[i] = p
		}
		if err := call(true, "player.play", map[string]any{"paths": list}, nil); err != nil {
			return err
		}
		return showWindow()
	},
}

var openPlay, openQueue bool

func init() {
	openCmd.Flags().BoolVar(&openPlay, "play", false, "play a web link without showing the window")
	openCmd.Flags().BoolVar(&openQueue, "queue", false, "add a web link to the queue")
	rootCmd.AddCommand(openCmd)
}

func isWebLink(arg string) bool {
	lower := strings.ToLower(arg)
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}

// linkAction is what `open` does with a web link; "" when the arguments are files.
func linkAction(args []string, play, queue bool) (string, error) {
	links := slices.ContainsFunc(args, isWebLink)
	switch {
	case play && queue:
		return "", errors.New("give --play or --queue, not both")
	case !links && (play || queue):
		return "", errors.New("--play and --queue need a link")
	case !links:
		return "", nil
	case len(args) != 1:
		return "", errors.New("give one link and nothing else")
	case play:
		return "play", nil
	case queue:
		return "queue", nil
	}
	return "open", nil
}

// maxPlaylistFile matches what playlist import reads.
const maxPlaylistFile = 8 << 20

// openTargets turns arguments into absolute paths to play: a playlist file
// becomes its local entries; streams, missing files and other files are
// skipped and counted.
func openTargets(args []string) (paths []string, skipped int) {
	keep := func(p string) {
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() && !local.IsAudio(p) {
			skipped++
			return
		}
		paths = append(paths, p)
	}
	for _, a := range args {
		p, ok := localPath(a)
		if !ok {
			skipped++
			continue
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".m3u", ".m3u8", ".pls":
			entries, err := readPlaylist(p)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
				skipped++
				continue
			}
			for _, e := range entries {
				if e.Path == "" {
					skipped++
					continue
				}
				keep(e.Path)
			}
		default:
			keep(p)
		}
	}
	return paths, skipped
}

func readPlaylist(path string) ([]playlists.Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPlaylistFile+1))
	if err != nil {
		return nil, err
	}
	return playlists.Parse(data, filepath.Dir(path))
}

// localPath reads a path or a file:// URI as an absolute path.
func localPath(arg string) (string, bool) {
	if strings.Contains(arg, "://") {
		u, err := url.Parse(arg)
		if err != nil || u.Scheme != "file" || u.Path == "" || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		return filepath.Clean(u.Path), true
	}
	abs, err := filepath.Abs(arg)
	return abs, err == nil
}
