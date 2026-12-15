package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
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
