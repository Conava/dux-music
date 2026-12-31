package main

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/player"

	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

// A wrong argument is refused with what to use instead.
func TestChoiceArgumentsAreChecked(t *testing.T) {
	s := testenv.NewSteps(t)
	cases := []struct {
		name    string
		cmd     *cobra.Command
		args    []string
		wantErr string
	}{
		{"mute bogus", muteCmd, []string{"bogus"}, `"bogus"`},
		{"mute on", muteCmd, []string{"on"}, ""},
		{"mute toggles with no argument", muteCmd, nil, ""},
		{"repeat x", repeatCmd, []string{"x"}, `"x"`},
		{"repeat all", repeatCmd, []string{"all"}, ""},
		{"continue y", continueCmd, []string{"y"}, `"y"`},
		{"continue similar", continueCmd, []string{"similar"}, ""},
	}
	for _, c := range cases {
		s.Run(c.name, func(s *testing.T) {
			err := c.cmd.Args(c.cmd, c.args)
			if c.wantErr == "" {
				assert.NoError(s, err)
				return
			}
			require.Error(s, err)
			assert.Contains(s, err.Error(), c.wantErr)
			assert.Contains(s, err.Error(), "use ")
		})
	}

	s.Step("the forms of sleep")
	{
		cases := []struct {
			args    []string
			want    map[string]any
			wantErr string
		}{
			{[]string{"-5"}, nil, "minutes must be a positive number"},
			{[]string{"abc"}, nil, "minutes must be a positive number"},
			{[]string{"0"}, nil, "minutes must be a positive number"},
			{[]string{"5"}, map[string]any{"minutes": "5"}, ""},
			{[]string{"end"}, map[string]any{"endOfTrack": true}, ""},
			{[]string{"off"}, map[string]any{"off": true}, ""},
			{[]string{"after", "3"}, map[string]any{"mode": "afterEntry", "index": 2}, ""},
			{[]string{"after"}, nil, "queue number"},
		}
		for _, c := range cases {
			got, err := sleepParams(c.args)
			if c.wantErr != "" {
				require.Error(s, err, c.args)
				assert.Contains(s, err.Error(), c.wantErr)
				continue
			}
			require.NoError(s, err, c.args)
			assert.Equal(s, c.want, got)
		}
	}
}

func TestVolumeCapNote(t *testing.T) {
	cases := []struct {
		name        string
		level       float64
		relative    bool
		before, max float64
		wantNote    string
	}{
		{"absolute over the maximum", 150, false, 40, 100, "volume capped at 100%"},
		{"absolute over a raised maximum", 150, false, 40, 130, "volume capped at 130%"},
		{"absolute at the maximum", 100, false, 40, 100, ""},
		{"relative past the maximum", 20, true, 90, 100, "volume capped at 100%"},
		{"relative to the maximum", 10, true, 90, 100, ""},
		{"lowering never caps", -20, true, 90, 100, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.wantNote, volumeCapNote(c.level, c.relative, c.before, c.max))
		})
	}
}

// The queue names where it came from, and libraries by name.
func TestQueueOriginInWords(t *testing.T) {
	s := testenv.NewSteps(t)
	names := map[string]string{"lib1": "Home"}
	cases := []struct {
		origin player.Origin
		want   string
	}{
		{player.Origin{Kind: "album", Name: "Day"}, `album "Day"`},
		{player.Origin{Kind: "playlist", Name: "Mix"}, `playlist "Mix"`},
		{player.Origin{Kind: "artist", Name: "Alpha"}, `artist "Alpha"`},
		{player.Origin{Kind: "library", Library: "lib1", ID: "lib1"}, `library "Home"`},
		{player.Origin{Kind: "library", Library: "gone"}, `library "gone"`},
		{player.Origin{Kind: "favorites", Name: "Favorites"}, "favorites"},
		{player.Origin{Kind: "tracks"}, "tracks"},
		{player.Origin{Kind: "adhoc", Name: "Test Album"}, `"Test Album"`},
		{player.Origin{Kind: "adhoc"}, "files"},
	}
	for _, c := range cases {
		assert.Equal(s, c.want, originWords(c.origin, names), c.origin.Kind)
	}

	s.Step("a library by name, else by id")
	{
		names := map[string]string{"lib1": "Home"}
		assert.Equal(s, "Home", libraryLabel("lib1", names))
		assert.Equal(s, "other", libraryLabel("other", names))
	}
}
