package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/keyring"
	"github.com/duxlabs-dev/dux-music/core/internal/settings"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/stream"
)

var devCmd = &cobra.Command{
	Use:   "dev",
	Short: "Diagnostics for developers",
	Args:  cobra.NoArgs,
}

var pageShapeCmd = &cobra.Command{
	Use:   "pageshape <source> <page>",
	Short: "Print the structure of a YouTube Music page as the source's session receives it",
	Long: `Reads one page with the request the app makes and prints its structure: renderer and endpoint names, counts, six-character id prefixes and what the app's parser takes from it.
No title, name, URL, full id or other text of the reply is printed, so the output can be shared.

Pages: songs, liked, albums, artists, subscriptions, mixes, home, explore, moods.
The library is an id from 'dmusic ipc libraries.list'.`,
	Args: cobra.ExactArgs(2),
	RunE: func(_ *cobra.Command, args []string) error {
		var out struct {
			Report string `json:"report"`
		}
		if err := call(true, "dev.pageShape", map[string]any{"library": args[0], "page": args[1]}, &out); err != nil {
			return err
		}
		if jsonOutput {
			return printJSON(out)
		}
		fmt.Print(out.Report)
		return nil
	},
}

var accountShapeCmd = &cobra.Command{
	Use:   "accountshape <source>",
	Short: "Print the structure of a source's account list, without any name, email or id",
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
}

var streamsCmd = &cobra.Command{
	Use:   "streams <video id>",
	Short: "Try each way to a YouTube stream once and print which worked",
	Long: `Asks YouTube for one video with each built-in client and with yt-dlp when it is installed, anonymously.
It needs no running player, and no media address is printed.`,
	Args:   cobra.ExactArgs(1),
	Hidden: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		// This runs outside the daemon, which is what applies the proxy setting.
		if err := useProxySetting(); err != nil {
			return err
		}
		ytdlp, _ := exec.LookPath("yt-dlp")
		r := stream.New(stream.Options{YtDlp: ytdlp})
		defer r.Close()
		tried := r.Check(cmd.Context(), args[0])
		fmt.Print(streamReport(tried))
		for _, t := range tried {
			if t.Err == nil {
				return nil
			}
		}
		return errors.New("no way worked")
	},
}

// useProxySetting makes the app's proxy the proxy of this process.
func useProxySetting() error {
	configDir, err := appPaths.ConfigDir()
	if err != nil {
		return err
	}
	prefs, err := settings.Open(configDir)
	if err != nil {
		return err
	}
	p := startProxy(prefs.Get())
	p.secrets = keyring.Open()
	p.apply(prefs.Get())
	return nil
}

func streamReport(tried []stream.Tried) string {
	var b strings.Builder
	for _, t := range tried {
		if t.Err != nil {
			fmt.Fprintf(&b, "%-13s failed: %v\n", t.Way, t.Err)
			continue
		}
		fmt.Fprintf(&b, "%-13s works: %s, %d kbit/s\n", t.Way, t.Format.Codec, t.Format.Bitrate/1000)
	}
	return b.String()
}

// Diagnostics that exist only in a dev build (no version set at build time).
func isDevBuild() bool { return Version == "dev" }

// Developer diagnostics that read a service's pages through the daemon's own
// signed-in session; the account shape only in a dev build.
func init() {
	devCmd.AddCommand(pageShapeCmd, streamsCmd)
	rootCmd.AddCommand(devCmd)
	addFeature(feature{
		register: func(r *ipc.Registry, d *daemon) { ipc.RegisterDev(r, &d.Deps) },
	})
	if !isDevBuild() {
		return
	}
	devCmd.AddCommand(accountShapeCmd)
	addFeatureFunc(func() feature {
		var d *daemon
		return feature{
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
					ipc.MethodSpec{Name: "dev.accountShape", Desc: "Dev build: the structure of a source's account list with every string reduced to its kind and length", Params: []ipc.ParamSpec{ipc.Req("library", "id or name")}, Read: true},
				)
			},
		}
	})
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
	return "", fmt.Errorf("no source %q", key)
}
