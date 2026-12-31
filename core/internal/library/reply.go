package library

import (
	"context"
	"net/http"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// askTimeout bounds asking a server why it sent no stream: the queue waits.
const askTimeout = 5 * time.Second

// Asks implements player.StreamAsker.
func (m *Manager) Asks(ref source.Ref) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.sources[ref.Library].(source.StreamReplies)
	return ok
}

// WhyNoStream implements player.StreamAsker: it asks for the stream once more
// and reads what comes in its place.
func (m *Manager) WhyNoStream(ctx context.Context, ref source.Ref) error {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	src, err := m.get(ref.Library)
	if err != nil {
		return nil
	}
	if _, ok := src.(source.StreamReplies); !ok {
		return nil
	}
	url, err := src.StreamURL(ctx, ref.ID)
	if err != nil {
		return nil
	}
	client := &http.Client{CheckRedirect: source.SameOrigin}
	defer client.CloseIdleConnections()
	body, err := transfer.Open(ctx, client, url, askTimeout)
	if err == nil {
		body.Close()
		return nil
	}
	why := transfer.Explain(ctx, src, ref.ID, err)
	if why == err {
		return nil // nothing the server said; the URL carries the sign-in, so it isn't logged
	}
	m.PublishChanges(ctx) // the source's page says a library is gone
	return why
}
