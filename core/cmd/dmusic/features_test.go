package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
)

// The CLI builds the catalog without a daemon; a feature that reads its
// dependencies while registering would panic here.
func TestCatalogBuildsWithoutADaemon(t *testing.T) {
	r := newRegistry(&daemon{})
	for _, name := range []string{"ping", "describe", "player.play", "queue.add", "libraries.list", "browse.search", "libraries.windowSignIn", "settings.set", "ui.show", "marks.setFavorite"} {
		_, ok := r.Find(name)
		assert.True(t, ok, name)
	}
}

// A method without a lane holds everything up, so each needs one. Quitting and
// restarting are meant to: they follow everything sent before.
func TestEveryMethodHasALane(t *testing.T) {
	r := newRegistry(&daemon{})
	for _, m := range r.Specs() {
		written, _, ok := ipc.Lanes(m.Name)
		if m.Name == "daemon.quit" || m.Name == "daemon.restart" {
			assert.False(t, ok, m.Name)
			continue
		}
		assert.True(t, ok, "%s has no row in ipc's lanes table", m.Name)
		if !m.Read {
			assert.NotEmpty(t, written, "%s changes something and writes no lane", m.Name)
		}
	}
	assert.Subset(t, r.Names(), ipc.RowNames(), "rows of methods that don't exist")
}
