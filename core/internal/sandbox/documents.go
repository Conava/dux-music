package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	documentsBus       = "org.freedesktop.portal.Documents"
	documentsPath      = "/org/freedesktop/portal/documents"
	documentsInterface = "org.freedesktop.portal.Documents"
	// callTimeout bounds a portal call that shows no dialog.
	callTimeout = 5 * time.Second
)

// Documents turns document portal paths into the host paths the user knows,
// remembering each id's host path for its lifetime. A document id always
// names the same host file, so the cache never goes stale; an id the portal
// doesn't know is remembered as "".
type Documents struct {
	query func(ctx context.Context, ids []string) (map[string]string, error)
	mu    sync.Mutex
	hosts map[string]string
}

func NewDocuments(conn *dbus.Conn) *Documents {
	return &Documents{query: func(ctx context.Context, ids []string) (map[string]string, error) {
		return lookup(ctx, conn, ids)
	}, hosts: map[string]string{}}
}

// HostPaths maps each path to its host path; paths outside the document
// portal, and those the portal can't resolve, map to themselves. The error
// says why ids were left unresolved; the map is complete either way.
func HostPaths(ctx context.Context, conn *dbus.Conn, paths []string) (map[string]string, error) {
	return NewDocuments(conn).HostPaths(ctx, paths)
}

// HostPaths is the package function with the cache.
func (d *Documents) HostPaths(ctx context.Context, paths []string) (map[string]string, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	var missing []string
	asked := map[string]bool{}
	d.mu.Lock()
	for _, p := range paths {
		id, _, ok := documentID(runtimeDir, p)
		if !ok || asked[id] {
			continue
		}
		asked[id] = true
		if _, known := d.hosts[id]; !known {
			missing = append(missing, id)
		}
	}
	d.mu.Unlock()

	var err error
	if len(missing) > 0 {
		var found map[string]string
		found, err = d.query(ctx, missing)
		if err == nil {
			d.mu.Lock()
			for _, id := range missing {
				d.hosts[id] = found[id]
			}
			d.mu.Unlock()
		}
	}

	out := make(map[string]string, len(paths))
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range paths {
		out[p] = label(runtimeDir, p, d.hosts)
	}
	return out, err
}

// lookup calls GetHostPaths (document portal version 5), whose reply holds
// NUL-terminated byte strings and leaves out the ids it doesn't know.
func lookup(ctx context.Context, conn *dbus.Conn, ids []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var reply map[string][]byte
	err := conn.Object(documentsBus, documentsPath).CallWithContext(ctx, documentsInterface+".GetHostPaths", 0, ids).Store(&reply)
	if err != nil {
		return nil, fmt.Errorf("document portal host paths: %w", err)
	}
	out := make(map[string]string, len(reply))
	for id, raw := range reply {
		out[id] = string(bytes.TrimRight(raw, "\x00"))
	}
	return out, nil
}
