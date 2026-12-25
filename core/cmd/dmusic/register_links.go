package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/searches"
)

// Web links of a library's items, and the search field's suggestions and recent searches.
func init() {
	addFeature(feature{register: func(r *ipc.Registry, d *daemon) {
		ipc.RegisterLinks(r, &d.Deps, d.Player)
		ipc.RegisterSearch(r, &d.Deps, ipc.SearchDeps{
			Recent: searches.Open(filepath.Join(d.DataDir, "searches.json")),
			// Neither has a setting yet: connect onlineSearch and recordHistory here.
			Online: func() bool { return true },
			Record: func() bool { return true },
		})
	}})
	rootCmd.AddCommand(linkCmd, searchesCmd)
	searchesCmd.AddCommand(searchesRemoveCmd, searchesClearCmd)
}

var linkCmd = &cobra.Command{
	Use:   "link <track|album|artist|playlist> <library id> <item id>",
	Short: "Print the web link of a YouTube Music item",
	Args:  cobra.ExactArgs(3),
	RunE: func(_ *cobra.Command, args []string) error {
		var out struct{ Link string }
		if err := call(true, "links.share", map[string]any{"kind": args[0], "library": args[1], "id": args[2]}, &out); err != nil {
			return err
		}
		fmt.Println(out.Link)
		return nil
	},
}

var searchesCmd = &cobra.Command{
	Use:   "searches",
	Short: "List the last searches",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		var out []string
		if err := call(true, "search.recent", nil, &out); err != nil {
			return err
		}
		for _, q := range out {
			fmt.Println(q)
		}
		return nil
	},
}

var searchesRemoveCmd = &cobra.Command{
	Use:   "remove <search>",
	Short: "Remove one of the last searches",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return call(true, "search.forget", map[string]any{"query": args[0]}, nil)
	},
}

var searchesClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Remove all the last searches",
	Args:  cobra.NoArgs,
	RunE:  func(*cobra.Command, []string) error { return call(true, "search.clear", nil, nil) },
}
