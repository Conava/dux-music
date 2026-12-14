package stream

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseVisitorToken(t *testing.T) {
	const tok = "CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D"
	tests := []struct {
		name, text, want string
	}{
		{"known position", ")]}'\n[[\"yt.sw.adr\",null,[[[\"en\",\"US\",null,\"1.2.3.4\",null,null,null,null,null,null,null,\"\",\"\",\"" + tok + "\",null]]]]]", tok},
		{"moved", ")]}'\n[{\"x\":[1,\"CgtuTERhbWhxeElkWSizjPHYBjIK\"]}]", "CgtuTERhbWhxeElkWSizjPHYBjIK"},
		{"garbage", "garbage", ""},
		{"no token", ")]}'\n[[\"a\",\"b\"]]", ""},
		{"token with a quote", ")]}'\n[\"CgtuTERhbWhxeElkWSiz\\\"jPHYB\"]", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parseSWData(tt.text))
		})
	}
	assert.Equal(t, "CgtlMHB6cHZ3MVJ5VSj3i_HYBjIKCg", parsePageVisitor(`<script>ytcfg.set({"VISITOR_DATA":"CgtlMHB6cHZ3MVJ5VSj3i_HYBjIKCg","X":1})</script>`))
	assert.Empty(t, parsePageVisitor(`{"VISITOR_DATA":"short"}`))
}
