package main

import (
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/qtruntime"
	"github.com/duxlabs-dev/dux-music/core/internal/qtruntimeembed"
	"github.com/ebitengine/purego"
)

// embeddedRuntime returns this build's own copy of the runtime, loaded once
// here to catch a copy that can't be used (full or read-only cache, noexec
// mount, other Qt). It returns "" then, as in a build without one, and
// dux-go loads the installed library.
func embeddedRuntime() (string, error) {
	lib, err := qtruntimeembed.Extract()
	if err == nil && lib != "" {
		_, err = purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	}
	if err != nil {
		log.Warn("Embedded dux-qt-runtime is unusable, trying the installed library", "err", err)
		return "", nil
	}
	return lib, nil
}

// runUIIfAsked turns this process into the UI when started as `dmusic qs`, or
// when a crash handler relaunches it. The window launcher starts every UI this
// way. It returns for any other command.
func runUIIfAsked() {
	qtruntime.MaybeRunAndExit(embeddedRuntime)
}
