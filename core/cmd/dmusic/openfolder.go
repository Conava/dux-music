package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/duxlabs-dev/dux-music/core/internal/sandbox"
)

// openWait is how long xdg-open gets to fail. On a desktop it doesn't know it
// becomes the file manager and runs until that is closed, so it isn't ended.
const openWait = 5 * time.Second

// openFolder shows dir, an absolute path, in the user's file manager.
func openFolder(ctx context.Context, dir string) error {
	cmd := exec.Command("xdg-open", dir)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Warnf("open a folder: %v", err)
		return errors.New("xdg-open is needed to open folders")
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t := time.NewTimer(openWait)
	defer t.Stop()
	select {
	case err := <-ended:
		if err != nil {
			return fmt.Errorf("couldn't open the folder: %w", err)
		}
	case <-t.C:
	case <-ctx.Done():
	}
	return nil
}

// revealFile selects the file in the file manager through
// org.freedesktop.FileManager1, and opens its folder when no file manager
// answers that call.
func revealFile(ctx context.Context, path string) error {
	showCtx, cancel := context.WithTimeout(ctx, openWait)
	defer cancel()
	if err := showItems(showCtx, path); err != nil {
		log.Infof("show a file: %v", err)
		return openFolder(ctx, filepath.Dir(path))
	}
	return nil
}

func showItems(ctx context.Context, path string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	// The host's file manager knows the host path of a document portal file;
	// an unresolved one is still worth a try.
	if sandbox.IsDocumentPath(path) {
		hosts, err := sandbox.HostPaths(ctx, conn, []string{path})
		if err != nil {
			log.Infof("show a file: %v", err)
		}
		path = hosts[path]
	}
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	return conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").
		CallWithContext(ctx, "org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, "").Err
}
