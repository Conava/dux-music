package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/ipc"
)

// Web links of a library's items.
func init() {
	addFeature(feature{register: func(r *ipc.Registry, d *daemon) {
		ipc.RegisterLinks(r, &d.Deps, d.Player)
	}})
	rootCmd.AddCommand(linkCmd)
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
