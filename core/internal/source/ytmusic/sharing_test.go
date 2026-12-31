package ytmusic

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/innertube"
)

const (
	testInvite  = "https://music.youtube.com/playlist?list=" + ownID + "&jct=headlessSecretToken"
	inviteReply = `"status":"STATUS_SUCCEEDED","collaborationInviteLink":"` + testInvite + `"`
)

// sharedPlaylist serves an own playlist that says who can see it.
func sharedPlaylist(privacy string) *fakeYT {
	head := `{"header":{"musicEditablePlaylistDetailHeaderRenderer":{"editHeader":{"musicPlaylistEditHeaderRenderer":{"privacy":"` + privacy + `"}}}}}`
	return &fakeYT{page: map[string]string{"VL" + ownID: head}, reply: map[string]string{"browse/edit_playlist": inviteReply}}
}

func othersPlaylist() *fakeYT {
	return &fakeYT{page: map[string]string{"VL" + ownID: `{"header":{"musicResponsiveHeaderRenderer":{}}}`}}
}

// sent is the actions of every edit, one slice per request.
func sent(t *testing.T, f *fakeYT) (out [][]map[string]any) {
	for _, c := range f.writes() {
		out = append(out, actionsOf(t, c))
	}
	return out
}

func privacy(to string) map[string]any {
	return map[string]any{"action": "ACTION_SET_PLAYLIST_PRIVACY", "playlistPrivacy": to}
}

var newInvite = map[string]any{"action": "ACTION_CREATE_COLLABORATION_INVITE_LINK"}

func TestReadingWhoCanSeeAPlaylist(t *testing.T) {
	for name, tc := range map[string]struct {
		f         *fakeYT
		want, say string
	}{
		"private":       {f: sharedPlaylist("PRIVATE"), want: "private"},
		"unlisted":      {f: sharedPlaylist("UNLISTED"), want: "unlisted"},
		"public":        {f: sharedPlaylist("PUBLIC"), want: "public"},
		"unknown value": {f: sharedPlaylist("FRIENDS"), say: "couldn't read who can see the playlist"},
		"not the own":   {f: othersPlaylist(), say: "couldn't read who can see the playlist"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := newTestWriter(t, tc.f).PlaylistVisibility(context.Background(), ownID)
			if tc.say != "" {
				require.ErrorContains(t, err, tc.say)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestChangingWhoCanSeeAPlaylist(t *testing.T) {
	for name, tc := range map[string]struct {
		f       *fakeYT
		to, say string
		sent    [][]map[string]any
	}{
		"to public":      {f: sharedPlaylist("PRIVATE"), to: "public", sent: [][]map[string]any{{privacy("PUBLIC")}}},
		"to private":     {f: sharedPlaylist("PUBLIC"), to: "private", sent: [][]map[string]any{{privacy("PRIVATE")}}},
		"as it is":       {f: sharedPlaylist("UNLISTED"), to: "unlisted"},
		"unknown choice": {f: sharedPlaylist("PRIVATE"), to: "friends", say: "private, unlisted or public"},
		"not the own":    {f: othersPlaylist(), to: "public", say: "couldn't read who can see the playlist"},
		"refused": {
			f:  &fakeYT{page: sharedPlaylist("PRIVATE").page, reply: map[string]string{"browse/edit_playlist": `"status":"STATUS_FAILED"`}},
			to: "public", say: "YouTube Music refused", sent: [][]map[string]any{{privacy("PUBLIC")}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := newTestWriter(t, tc.f).SetPlaylistVisibility(context.Background(), ownID, tc.to)
			if tc.say != "" {
				require.ErrorContains(t, err, tc.say)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.sent, sent(t, tc.f))
		})
	}
}

func TestCreatingAnInviteLink(t *testing.T) {
	answering := func(privacyValue, reply string) *fakeYT {
		f := sharedPlaylist(privacyValue)
		f.reply["browse/edit_playlist"] = reply
		return f
	}
	const noLink = `"status":"STATUS_SUCCEEDED"`
	for name, tc := range map[string]struct {
		f         *fakeYT
		unlist    bool
		want, say string
		code      string
		sent      [][]map[string]any
	}{
		"private, not agreed to unlist":      {f: sharedPlaylist("PRIVATE"), code: "playlistPrivate", say: "private"},
		"private made unlisted":              {f: sharedPlaylist("PRIVATE"), unlist: true, want: testInvite, sent: [][]map[string]any{{privacy("UNLISTED"), newInvite}}},
		"unlisted":                           {f: sharedPlaylist("UNLISTED"), want: testInvite, sent: [][]map[string]any{{newInvite}}},
		"public stays public":                {f: sharedPlaylist("PUBLIC"), unlist: true, want: testInvite, sent: [][]map[string]any{{newInvite}}},
		"no link in the reply":               {f: answering("UNLISTED", noLink), say: "sent no link", sent: [][]map[string]any{{newInvite}}},
		"no link, private again":             {f: answering("PRIVATE", noLink), unlist: true, say: "sent no link", sent: [][]map[string]any{{privacy("UNLISTED"), newInvite}, {privacy("PRIVATE")}}},
		"a link elsewhere":                   {f: answering("PUBLIC", `"status":"STATUS_SUCCEEDED","collaborationInviteLink":"https://example.com/x?jct=headlessSecretToken"`), say: "sent no link", sent: [][]map[string]any{{newInvite}}},
		"refused, the restore refused too":   {f: answering("PRIVATE", `"status":"STATUS_FAILED"`), unlist: true, code: "playlistExposed", say: "may be unlisted now", sent: [][]map[string]any{{privacy("UNLISTED"), newInvite}, {privacy("PRIVATE")}}},
		"a playlist of someone else's":       {f: othersPlaylist(), unlist: true, say: "couldn't read who can see the playlist"},
		"the visibility can't be made sense": {f: sharedPlaylist("FRIENDS"), unlist: true, say: "couldn't read who can see the playlist"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := newTestWriter(t, tc.f).CreatePlaylistInvite(context.Background(), ownID, tc.unlist)
			if tc.say != "" {
				require.ErrorContains(t, err, tc.say)
				assert.NotContains(t, err.Error(), "headlessSecretToken")
			} else {
				require.NoError(t, err)
			}
			if tc.code != "" {
				var ce source.CodeError
				require.ErrorAs(t, err, &ce)
				assert.Equal(t, tc.code, ce.Code)
			}
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.sent, sent(t, tc.f))
		})
	}
}

func TestWithdrawingAnInviteLink(t *testing.T) {
	closed := [][]map[string]any{{{"action": "ACTION_SET_CLOSED_TO_CONTRIBUTIONS", "closedToContributions": true}}}
	for name, tc := range map[string]struct {
		reply     string
		status    int
		say       string
		signedOut bool
	}{
		"withdrawn":  {reply: `"status":"STATUS_SUCCEEDED"`},
		"refused":    {reply: `"status":"STATUS_FAILED"`, say: "couldn't withdraw the link"},
		"never made": {status: http.StatusForbidden, say: "couldn't withdraw the link"},
		"signed out": {status: http.StatusUnauthorized, say: "signed out", signedOut: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := sharedPlaylist("UNLISTED")
			f.reply["browse/edit_playlist"] = tc.reply
			f.status = map[string]int{"browse/edit_playlist": tc.status}
			err := newTestWriter(t, f).WithdrawPlaylistInvite(context.Background(), ownID)
			if tc.say == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.say)
			}
			assert.Equal(t, tc.signedOut, errors.Is(err, innertube.ErrSignedOut))
			assert.Equal(t, closed, sent(t, f))
		})
	}
}
