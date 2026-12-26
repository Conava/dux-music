package innertube

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNode(t *testing.T) {
	n, err := ParseNode([]byte(`{"a":[{"b":"x","n":3},{"b":"y"}],"runs":[{"text":"he"},{"text":"llo"}],"s":"12","t":{"simpleText":"plain"},"deep":{"c":{"key":1}},"k":{"key":2}}`))
	assert.NoError(t, err)
	assert.Equal(t, "x", n.Get("a", 0, "b").Str())
	assert.Equal(t, "y", n.Get("a", -1, "b").Str())
	assert.Equal(t, 3, n.Get("a", 0, "n").Int())
	assert.Equal(t, 12, n.Get("s").Int())
	assert.Equal(t, "hello", n.Runs())
	assert.Equal(t, "plain", n.Get("t").Runs())
	assert.False(t, n.Get("a", 9, "b").Has())
	assert.False(t, n.Get("a", "b").Has())
	assert.Equal(t, "", n.Get("a", 0, "n").Str())
	assert.Equal(t, 0, n.Get("a", 0, "b").Int())
	assert.Nil(t, n.Get("zz").Arr())
	assert.Len(t, n.Find("key"), 2)
	assert.Equal(t, 1, n.First("key").Int(), "sorted key order visits deep before k")
	assert.Equal(t, 3, n.Get("a").First("n").Int())
	assert.NotPanics(t, func() { n.Get(1.5, nil, true) })
	assert.Equal(t, []string{"a", "deep", "k", "runs", "s", "t"}, n.Keys())
	assert.Nil(t, n.Get("s").Keys())
	_, err = ParseNode([]byte("{"))
	assert.Error(t, err)

	// what is nested too deeply is not searched
	deep := strings.Repeat(`{"x":`, 5000) + `{"key":1}` + strings.Repeat(`}`, 5000)
	n, err = ParseNode([]byte(deep))
	assert.NoError(t, err)
	assert.Empty(t, n.Find("key"))
}

func FuzzNodePaths(f *testing.F) {
	f.Add(`{"a":[1,{"b":null}]}`, "a", 1)
	f.Add(`[[[]]]`, "x", -3)
	f.Fuzz(func(t *testing.T, doc, key string, idx int) {
		n, err := ParseNode([]byte(doc))
		if err != nil {
			return
		}
		x := n.Get(key, idx, key)
		_ = x.Str() + x.Runs()
		_, _ = x.Int(), x.Arr()
		_ = n.Find(key)
		_ = n.First(key)
		_, _ = TrackFromListItem(n)
		_, _ = ItemFromTwoRow(n)
		_, _ = TrackFromPlaylistPanel(n)
	})
}
