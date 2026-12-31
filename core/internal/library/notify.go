package library

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// SetPublish connects the manager to the event bus: library status changes
// and index changes from the folder watcher are published from then on.
func (m *Manager) SetPublish(publish func(topic string, data any)) {
	m.publish.Store(&publish)
	m.store.OnChange(func(libID string, d *Delta) {
		m.changes.Add(1)
		ev := map[string]any{"type": "indexChanged", "library": libID}
		if d != nil && len(d.Added)+len(d.Changed)+len(d.Removed) <= maxNamed {
			ev["added"], ev["changed"], ev["removed"] = d.Added, d.Changed, d.Removed
		}
		if items := nameable(m.touched(m.ctx, libID)); items != nil {
			ev["items"] = items
		}
		m.emit(TopicLibraries, ev)
		m.PublishChanges(context.Background())
	})
}

// SetPlayable says which containers (file extensions) the player plays;
// nil plays everything. Local files in other formats can't play then, and
// servers are asked for these formats.
func (m *Manager) SetPlayable(containers []string) {
	m.playable.Store(&containers)
	m.store.SetPlayable(containers)
	m.changes.Add(1)
	m.mu.Lock()
	var ids []string
	for id, src := range m.sources {
		if _, ok := src.(Availability); ok {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.emit(TopicLibraries, map[string]any{"type": "indexChanged", "library": id})
	}
}

func (m *Manager) playableList() []string {
	if p := m.playable.Load(); p != nil {
		return *p
	}
	return nil
}

const TopicLibraries = "libraries"

func (m *Manager) emit(topic string, data any) {
	if p := m.publish.Load(); p != nil {
		(*p)(topic, data)
	}
}

// PublishChanges sends libraries {type: changed} when any library's status,
// capabilities or notices differ from what was last published.
func (m *Manager) PublishChanges(ctx context.Context) {
	infos, err := m.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warnf("libraries: can't list them to publish changes: %v", err)
		}
		return
	}
	now := make(map[string]string, len(infos))
	for _, info := range infos {
		fav := ""
		if info.SyncFavorites != nil {
			fav = fmt.Sprint(*info.SyncFavorites)
		}
		hide := ""
		if info.HideAI != nil {
			hide = fmt.Sprint(*info.HideAI)
		}
		queue := ""
		if info.SyncQueue != nil {
			queue = fmt.Sprint(*info.SyncQueue)
		}
		songs := ""
		if info.PreferSongs != nil {
			songs = fmt.Sprint(*info.PreferSongs)
		}
		var cert source.Certificate
		if info.Certificate != nil {
			cert = *info.Certificate
		}
		connection := fmt.Sprint(cert, info.Config[source.ConfigSecondURL], info.Config[source.ConfigClientCert],
			info.Config[source.ConfigHeaders], info.Config[source.ConfigTrust], info.OtherNetwork)
		now[info.ID] = fmt.Sprint(info.Enabled, info.Available, info.Error, info.Capabilities, info.Notices, info.Synced, fav, hide, queue, songs, connection)
	}
	for _, info := range infos {
		if slices.ContainsFunc(info.NoticeCodes, func(n source.Notice) bool { return n.Code == source.NoticeLibraryEmpty }) {
			m.watchEmpty(info.ID)
		}
	}
	m.mu.Lock()
	changed := len(now) != len(m.reported)
	for id, st := range now {
		if m.reported[id] != st {
			changed = true
			delete(m.noticed, id)
		}
	}
	m.reported = now
	m.mu.Unlock()
	if changed {
		m.changes.Add(1)
	}
	if changed {
		m.emit(TopicLibraries, map[string]any{"type": "changed"})
	}
}

// watchCaps publishes capability changes a little after requests, since a
// server reveals what it supports while answering them.
func (m *Manager) watchCaps() {
	if m.publish.Load() == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.capsTimer == nil {
		m.capsTimer = time.AfterFunc(capsDelay, func() { m.work.Go(func() { m.PublishChanges(m.ctx) }) })
		return
	}
	m.capsTimer.Reset(capsDelay)
}
