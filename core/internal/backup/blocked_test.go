package backup

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-music/core/internal/history"
)

func blockSong(t *testing.T, d Dirs, b history.BlockedSong) {
	t.Helper()
	h := openHistory(t, d)
	defer h.Close()
	require.NoError(t, h.BlockSong(ctx, b))
}

// blockedSongs are the ids of the blocks in history.db.
func blockedSongs(t *testing.T, d Dirs) []string {
	t.Helper()
	out := []string{}
	if !exists(d.historyDB()) {
		return out
	}
	h := openHistory(t, d)
	defer h.Close()
	all, err := h.BlockedSongs(ctx)
	require.NoError(t, err)
	for _, b := range all {
		out = append(out, b.ID)
	}
	return out
}

func TestBlockedSongsArePartOfWhatIsHiddenNotOfTheHistory(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	blockSong(t, a, history.BlockedSong{Library: libID, ID: "theirs", Title: "T", Artist: "A", At: 5, Disliked: true})
	file := create(t, a)
	rewrite(t, file, true, func(f map[string][]byte, _ *Manifest) {
		assert.NotContains(t, string(f["history/history.db"]), "theirs", "they are not in the history")
	})
	for _, c := range []struct {
		name  string
		modes map[string]string
		want  []string
	}{
		{"restoring the history keeps this device's", map[string]string{"history": Replace}, []string{"mine"}},
		{"adding the history keeps this device's", map[string]string{"history": Add}, []string{"mine"}},
		{"replacing what is hidden takes the backup's", map[string]string{"hidden": Replace}, []string{"theirs"}},
		{"adding what is hidden keeps both", map[string]string{"hidden": Add}, []string{"mine", "theirs"}},
		{"both parts", map[string]string{"history": Replace, "hidden": Replace}, []string{"theirs"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newDirs(t)
			addPlays(t, b, "c")
			blockSong(t, b, history.BlockedSong{Library: libID, ID: "mine", At: 9})
			restore(t, b, file, c.modes)
			assert.ElementsMatch(t, c.want, blockedSongs(t, b))
		})
	}

	b := newDirs(t)
	restore(t, b, file, map[string]string{"hidden": Replace})
	h := openHistory(t, b)
	defer h.Close()
	got, err := h.BlockedSongs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []history.BlockedSong{{Library: libID, ID: "theirs", Title: "T", Artist: "A", At: 5, Disliked: true}}, got)
}

func toldToDislike(t *testing.T, d Dirs, id string) {
	t.Helper()
	h := openHistory(t, d)
	defer h.Close()
	require.NoError(t, h.SetAccountDislike(ctx, libID, id, true))
}

func accountDislikes(t *testing.T, d Dirs) []string {
	t.Helper()
	h := openHistory(t, d)
	defer h.Close()
	all, err := h.AccountDislikes(ctx)
	require.NoError(t, err)
	out := []string{}
	for _, b := range all {
		out = append(out, b.ID)
	}
	return out
}

// What this device told an account to dislike is needed to take it back.
func TestToldDislikesStayOnTheirDevice(t *testing.T) {
	a := newDirs(t)
	addPlays(t, a, "a")
	blockSong(t, a, history.BlockedSong{Library: libID, ID: "blocked"})
	toldToDislike(t, a, "theirs-told")
	full := create(t, a)
	rewrite(t, full, true, func(f map[string][]byte, _ *Manifest) {
		assert.NotContains(t, string(f["history/history.db"]), "theirs-told")
	})
	bare := newDirs(t)
	write(t, filepath.Join(bare.Config, "settings.json"), `{}`)
	noHistory := create(t, bare)

	for name, c := range map[string]struct {
		file  string
		modes map[string]string
	}{
		"history replaced":         {full, map[string]string{"history": Replace}},
		"history added":            {full, map[string]string{"history": Add}},
		"blocks replaced":          {full, map[string]string{"hidden": Replace}},
		"both replaced":            {full, map[string]string{"history": Replace, "hidden": Replace}},
		"a backup without history": {noHistory, map[string]string{"history": Replace, "hidden": Replace}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			addPlays(t, b, "c")
			toldToDislike(t, b, "mine-told")
			restore(t, b, c.file, c.modes)
			assert.Equal(t, []string{"mine-told"}, accountDislikes(t, b))
			undo(t, b)
			assert.Equal(t, []string{"mine-told"}, accountDislikes(t, b))
		})
	}
}

// Earlier versions kept hidden songs in the window's state, and the window
// moves what is left there into the blocks.
func TestHiddenSongsOfTheWindowBecomeBlocks(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.State, "ui-state.json"), `{"hiddenItems":[{"library":"`+libID+`","id":"old","name":"Old","artist":"A"}]}`)
	now := create(t, a)
	earlier := rewrite(t, now, true, func(f map[string][]byte, _ *Manifest) {
		delete(f, "hidden/blocked.json")
		f["hidden/hidden.json"] = []byte(`[{"library":"` + libID + `","id":"old","name":"Old","artist":"A"}]`)
	})
	for name, file := range map[string]string{"a backup of now": now, "an earlier backup": earlier} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			state := filepath.Join(b.State, "ui-state.json")
			write(t, state, `{"lastPane":"queue","hiddenItems":[{"library":"x","id":"waiting"}]}`)
			restore(t, b, file, map[string]string{"hidden": Add})
			assert.Equal(t, []string{"old"}, blockedSongs(t, b))
			assert.Contains(t, read(t, state), "waiting", "adding leaves it to the window")

			restore(t, b, file, map[string]string{"hidden": Replace})
			assert.Equal(t, []string{"old"}, blockedSongs(t, b))
			assert.NotContains(t, read(t, state), "waiting", "or the window would block it again")
			assert.Contains(t, read(t, state), "queue")
			undo(t, b)
			assert.ElementsMatch(t, []string{"old", "waiting"}, blockedSongs(t, b), "undo brings it back as a block")
		})
	}
}

func TestBlocksStayWhenTheBackupCouldNotReadThem(t *testing.T) {
	a := newDirs(t)
	write(t, filepath.Join(a.State, "ui-state.json"), `{"hid`)
	hideArtist(t, a, "Theirs")
	unread := create(t, a)
	blockSong(t, a, history.BlockedSong{Library: libID, ID: "theirs"})
	read := create(t, a)
	for name, c := range map[string]struct {
		file, want string
	}{"nothing to take": {unread, "mine"}, "the table was read": {read, "theirs"}} {
		t.Run(name, func(t *testing.T) {
			b := newDirs(t)
			blockSong(t, b, history.BlockedSong{Library: libID, ID: "mine"})
			restore(t, b, c.file, map[string]string{"hidden": Replace})
			assert.Equal(t, []string{c.want}, blockedSongs(t, b))
		})
	}
}

func TestBlockedSongsWithoutAnIDAreRefused(t *testing.T) {
	a := newDirs(t)
	blockSong(t, a, history.BlockedSong{Library: libID, ID: "theirs"})
	file := rewrite(t, create(t, a), true, func(f map[string][]byte, _ *Manifest) {
		f["hidden/blocked.json"] = []byte(`[{"library":"l","id":""}]`)
	})
	assert.Error(t, Stage(ctx, newDirs(t), file, map[string]string{"hidden": Replace}))
}
