// Package request reads the items and tracks a request about transfers names.
package request

import (
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-music/core/internal/ipc"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// maxAsked bounds the tracks and the items of one question.
const maxAsked = 2000

// ParamSpecs describes what Params reads.
func ParamSpecs() []ipc.ParamSpec {
	return []ipc.ParamSpec{ipc.Opt("items", "a list of {library, kind: track|album|playlist|artist, id}"),
		ipc.Opt("tracks", "track refs: library:id strings or {library,id} objects")}
}

// Params reads the items and tracks a request asks about.
func Params(p map[string]any) ([]transfer.Ref, []source.Ref, error) {
	tracks, err := ipc.Refs(p, "tracks")
	if err != nil {
		return nil, nil, err
	}
	raw, ok := p["items"].([]any)
	if !ok && p["items"] != nil {
		return nil, nil, errors.New("items must be a list")
	}
	if len(tracks) > maxAsked || len(raw) > maxAsked {
		return nil, nil, fmt.Errorf("at most %d items or tracks at once", maxAsked)
	}
	items := make([]transfer.Ref, 0, len(raw))
	for _, v := range raw {
		m, _ := v.(map[string]any)
		ref := RefParam(m)
		if err := ref.Check(); err != nil {
			return nil, nil, err
		}
		items = append(items, ref)
	}
	return items, tracks, nil
}

// RefParam reads the item a request names by library, kind and id.
func RefParam(p map[string]any) transfer.Ref {
	return transfer.Ref{Library: ipc.Str(p, "library"), Kind: ipc.Str(p, "kind"), ID: ipc.Str(p, "id")}
}
