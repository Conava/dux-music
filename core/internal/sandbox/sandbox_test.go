package sandbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsDocumentPathOnlyBelowAnIDFolder(t *testing.T) {
	cases := []struct {
		name, runtime, path string
		want                bool
	}{
		{"a shared folder", "/run/user/1000", "/run/user/1000/doc/abc/Music", true},
		{"a file below a shared folder", "/run/user/1000", "/run/user/1000/doc/abc/Music/a/b.flac", true},
		{"the doc dir itself", "/run/user/1000", "/run/user/1000/doc", false},
		{"an id folder", "/run/user/1000", "/run/user/1000/doc/abc", false},
		{"an id folder with a slash", "/run/user/1000", "/run/user/1000/doc/abc/", false},
		{"a path that cleans into the doc dir", "/run/user/1000", "/run/user/1000/doc/../doc/abc/x", true},
		{"a path that escapes with ..", "/run/user/1000", "/run/user/1000/doc/abc/../../x", false},
		{"a sibling of the doc dir", "/run/user/1000", "/run/user/1000/docs/abc/x", false},
		{"a home folder", "/run/user/1000", "/home/u/Music", false},
		{"a relative path", "/run/user/1000", "doc/abc/x", false},
		{"no runtime dir", "", "/run/user/1000/doc/abc/x", false},
		{"a relative runtime dir", "run/user/1000", "run/user/1000/doc/abc/x", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", c.runtime)
			assert.Equal(t, c.want, IsDocumentPath(c.path))
		})
	}
}

func TestLabelJoinsTheIDsHostPathWithTheRest(t *testing.T) {
	hosts := map[string]string{"abc": "/home/u/Ext/Music", "bad": "/home/u/a\nb", "rel": "home/u/x", "long": "/" + strings.Repeat("a", maxPath)}
	cases := []struct{ name, path, want string }{
		{"a file below the shared folder", "/run/user/1000/doc/abc/Music/a.flac", "/home/u/Ext/Music/a.flac"},
		{"the shared folder", "/run/user/1000/doc/abc/Music", "/home/u/Ext/Music"},
		{"an unknown id", "/run/user/1000/doc/zzz/Music/a.flac", "/run/user/1000/doc/zzz/Music/a.flac"},
		{"a path outside the document portal", "/home/u/Music/a.flac", "/home/u/Music/a.flac"},
		{"a host path with a control character", "/run/user/1000/doc/bad/x/a.flac", "/run/user/1000/doc/bad/x/a.flac"},
		{"a relative host path", "/run/user/1000/doc/rel/x", "/run/user/1000/doc/rel/x"},
		{"a host path over the path limit", "/run/user/1000/doc/long/x", "/run/user/1000/doc/long/x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, label("/run/user/1000", c.path, hosts))
		})
	}
}

func TestHostPathsAsksThePortalOncePerID(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	var asked [][]string
	d := &Documents{hosts: map[string]string{}, query: func(_ context.Context, ids []string) (map[string]string, error) {
		asked = append(asked, ids)
		return map[string]string{"abc": "/home/u/Music"}, nil
	}}
	paths := []string{"/run/user/1000/doc/abc/Music/a.flac", "/run/user/1000/doc/zzz/x/b.flac", "/home/u/c.flac"}
	for range 2 {
		got, err := d.HostPaths(context.Background(), paths)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{paths[0]: "/home/u/Music/a.flac", paths[1]: paths[1], paths[2]: paths[2]}, got)
	}
	assert.Equal(t, [][]string{{"abc", "zzz"}}, asked, "an id the portal doesn't know isn't asked again")
}

func TestHostPathsAsksAgainAfterAFailedCall(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	calls := 0
	d := &Documents{hosts: map[string]string{}, query: func(context.Context, []string) (map[string]string, error) {
		calls++
		return nil, errors.New("no portal")
	}}
	path := "/run/user/1000/doc/abc/Music/a.flac"
	for range 2 {
		got, err := d.HostPaths(context.Background(), []string{path})
		require.Error(t, err)
		assert.Equal(t, map[string]string{path: path}, got)
	}
	assert.Equal(t, 2, calls)
}

func TestFileFiltersBecomeOneGlobFilter(t *testing.T) {
	v, ok := fileFilters([]string{"*.json", "*.JSON"})
	require.True(t, ok)
	assert.Equal(t, "a(sa(us))", v.Signature().String())
	assert.Equal(t, []fileFilter{{Name: "*.json, *.JSON", Rules: []filterRule{{0, "*.json"}, {0, "*.JSON"}}}}, v.Value())
}

func TestFileFiltersLeaveOutWhatIsNoPattern(t *testing.T) {
	cases := map[string][]string{
		"none":                {},
		"an empty pattern":    {""},
		"a control character": {"*.js\non"},
		"a long pattern":      {strings.Repeat("a", maxFilterLen+1)},
		"too many":            slices.Repeat([]string{"*.a"}, maxFilters+1),
	}
	for name, patterns := range cases {
		t.Run(name, func(t *testing.T) {
			_, ok := fileFilters(patterns)
			assert.False(t, ok)
		})
	}
}
