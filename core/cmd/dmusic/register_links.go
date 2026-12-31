package main

import (
	"fmt"
	"path/filepath"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/history"
	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/searches"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
)

// Web links of a library's items, and the search field's suggestions and recent searches.
func init() {
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) {
			ipc.RegisterLinks(r, &d.Deps, d.Player)
			ipc.RegisterSearch(r, &d.Deps, searchDeps(d))
		},
		start: func(d *daemon) error {
			d.Searches = searches.Open(filepath.Join(d.DataDir, "searches.json"))
			return nil
		},
	})
	rootCmd.AddCommand(linkCmd, searchesCmd)
	searchesCmd.AddCommand(searchesRemoveCmd, searchesClearCmd)
}

func searchDeps(d *daemon) ipc.SearchDeps {
	return ipc.SearchDeps{
		Recent: func() *searches.Recent { return d.Searches },
		Online: func() bool { return d.Settings.Get().Allows(settings.Search) },
		Record: func() bool {
			listening, _ := d.Settings.Get().Recording()
			return listening
		},
	}
}

// publishHistory is what the history's methods publish with. Clearing the
// history takes the recent searches along.
func publishHistory(d *daemon) func(string, any) {
	return func(topic string, v any) {
		if ev, _ := v.(map[string]any); topic == history.Topic && ev["type"] == "cleared" && d.Searches != nil {
			if err := d.Searches.Clear(); err != nil {
				log.Warnf("recent searches: %v", err)
			}
		}
		d.Bus.Publish(topic, v)
	}
}

var linkCmd = &cobra.Command{
	Use:   "link <track|album|artist|playlist> <source id> <item id>",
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
