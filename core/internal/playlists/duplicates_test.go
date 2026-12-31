package playlists

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

func TestAddingWhatALocalPlaylistHas(t *testing.T) {
	refs := func(all ...string) (out []source.Ref) {
		for _, id := range all {
			out = append(out, source.Ref{Library: "a", ID: id})
		}
		return out
	}
	for name, tc := range map[string]struct {
		add    []source.Ref
		choice string
		reason string
		want   []string
		refuse string
	}{
		"refused, nothing added": {add: refs("x", "z"), want: []string{"a:x", "a:y"}, refuse: "1 of 2 tracks are already in the playlist"},
		"add anyway":             {add: refs("x", "z"), choice: "add", want: []string{"a:x", "a:y", "a:x", "a:z"}},
		"skip them":              {add: refs("x", "z", "y"), choice: "skip", want: []string{"a:x", "a:y", "a:z"}},
		"nothing doubled":        {add: refs("z"), want: []string{"a:x", "a:y", "a:z"}},
		"a removal taken back":   {add: refs("x"), reason: "undo", want: []string{"a:x", "a:y", "a:x"}},
	} {
		t.Run(name, func(t *testing.T) {
			svc, ctx := knownRig(t)
			p, err := svc.Create(ctx, "p", refs("x", "y"), "")
			require.NoError(t, err)
			err = svc.Add(ctx, p.ID, tc.add, -1, tc.reason, tc.choice)
			if tc.refuse == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.refuse)
			}
			got, err := svc.Store.Get(ctx, p.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, ids(got.Tracks))
		})
	}
}
