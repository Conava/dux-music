package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/source"
)

// Diagnostics that exist only in a dev build (no version set at build time).
func isDevBuild() bool { return Version == "dev" }

func init() {
	if !isDevBuild() {
		return
	}
	var d *daemon
	addFeature(feature{
		register: func(r *ipc.Registry, dm *daemon) {
			d = dm
			r.Group("dev", func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
				id, err := libraryID(ctx, d, ipc.Str(req.Params, "library"))
				if err != nil {
					w.RespondError(req.ID, err.Error())
					return
				}
				shaper, err := ipc.Capability[source.AccountShaper](d.Libraries, id, "an account shape")
				if err != nil {
					w.RespondError(req.ID, err.Error())
					return
				}
				w.Respond(req.ID, map[string]string{"shape": shaper.AccountShape(ctx)})
			},
				ipc.MethodSpec{Name: "dev.accountShape", Desc: "Dev build: the structure of a library's account list with every string reduced to its kind and length", Params: []ipc.ParamSpec{ipc.Req("library", "id or name")}, Read: true},
			)
		},
	})
	devCmd := &cobra.Command{Use: "dev", Short: "Diagnostics of a dev build"}
	devCmd.AddCommand(&cobra.Command{
		Use:   "accountshape <library>",
		Short: "Print the structure of a library's account list, without any name, email or id",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var out struct {
				Shape string `json:"shape"`
			}
			if err := call(true, "dev.accountShape", map[string]any{"library": args[0]}, &out); err != nil {
				return err
			}
			fmt.Print(out.Shape)
			return nil
		},
	})
	rootCmd.AddCommand(devCmd)
}

// libraryID resolves a library given by id or by name.
func libraryID(ctx context.Context, d *daemon, key string) (string, error) {
	infos, err := d.Libraries.List(ctx)
	if err != nil {
		return "", err
	}
	for _, in := range infos {
		if in.ID == key || strings.EqualFold(in.Name, key) {
			return in.ID, nil
		}
	}
	return "", fmt.Errorf("no library %q", key)
}
