package main

import (
	"fmt"

	"github.com/Conava/dux-player/core/internal/qtbaseembed"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/qtbase"
	"github.com/ebitengine/purego"
)

func dlopen(lib string) error {
	_, err := purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	return err
}

// loadQtBase loads the library into this process, which catches one built
// against another Qt before the UI has started. A build with the runtime embedded
// prefers its own copy and falls back to the installed library when the copy
// can't be extracted or loaded (full or read-only cache, noexec mount, other Qt).
func loadQtBase() (string, error) {
	var embeddedErr error
	lib, err := qtbaseembed.Extract()
	if err == nil && lib != "" {
		if err = dlopen(lib); err == nil {
			return lib, nil
		}
	}
	if err != nil {
		embeddedErr = err
	}

	lib, err = qtbase.Locate(nil)
	if err == nil {
		err = dlopen(lib)
	}
	switch {
	case err == nil && embeddedErr != nil:
		log.Warn("Embedded dux-qt-base is unusable, using the installed library", "err", embeddedErr, "library", lib)
	case err != nil && embeddedErr != nil:
		return "", fmt.Errorf("embedded copy: %w; installed library: %w", embeddedErr, err)
	case err != nil:
		return "", err
	}
	return lib, nil
}

// runUIIfAsked turns this process into the UI when started as `dplayer qs`, or
// when a crash handler relaunches it. The window launcher starts every UI this
// way. It returns for any other command.
func runUIIfAsked() {
	qtbase.MaybeRunAndExit(func() (string, error) {
		lib, err := loadQtBase()
		if err != nil {
			return "", fmt.Errorf("dplayer: dux-qt-base (libdux-qt-base.so.0) failed to load: %w; see Requirements in the README", err)
		}
		return lib, nil
	})
}
