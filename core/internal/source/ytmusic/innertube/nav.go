// Package innertube is the client for YouTube Music's private web API
// (InnerTube, the WEB_REMIX client), with cookie auth and helpers to walk its
// deep, irregular JSON. Its structure follows the MIT-licensed prune-ytm
// crate of the Prune project.
package innertube

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// maxFindDepth bounds Find; real pages nest under 30 levels, hostile ones
// can nest far deeper.
const maxFindDepth = 40

// Node is a position in decoded JSON. Every accessor is safe on a missing or
// wrongly typed value and returns the zero value.
type Node struct{ v any }

// ParseNode decodes a JSON document.
func ParseNode(data []byte) (Node, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return Node{}, err
	}
	return Node{v}, nil
}

// Get follows string keys and int indexes; a negative index counts from the end.
func (n Node) Get(path ...any) Node {
	cur := n.v
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := cur.(map[string]any)
			if !ok {
				return Node{}
			}
			cur = m[k]
		case int:
			a, ok := cur.([]any)
			if !ok {
				return Node{}
			}
			if k < 0 {
				k += len(a)
			}
			if k < 0 || k >= len(a) {
				return Node{}
			}
			cur = a[k]
		default:
			return Node{}
		}
	}
	return Node{cur}
}

// Has says whether the node holds a value (JSON null counts as none).
func (n Node) Has() bool { return n.v != nil }

// Str is the string value, or "".
func (n Node) Str() string {
	s, _ := n.v.(string)
	return s
}

// Int is a number, or a string holding one, truncated; 0 otherwise.
func (n Node) Int() int {
	switch v := n.v.(type) {
	case float64:
		if v > 1<<53 || v < -(1<<53) {
			return 0
		}
		return int(v)
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0
		}
		return i
	}
	return 0
}

// Bool is the boolean value, or false.
func (n Node) Bool() bool {
	b, _ := n.v.(bool)
	return b
}

// Keys is the sorted keys of an object, nil for any other value.
func (n Node) Keys() []string {
	m, ok := n.v.(map[string]any)
	if !ok {
		return nil
	}
	return slices.Sorted(maps.Keys(m))
}

// Arr is the elements of an array, or nil.
func (n Node) Arr() []Node {
	a, ok := n.v.([]any)
	if !ok {
		return nil
	}
	out := make([]Node, len(a))
	for i, x := range a {
		out[i] = Node{x}
	}
	return out
}

// Runs joins the text of a {runs: [...]} or {simpleText} node.
func (n Node) Runs() string {
	if s := n.Get("simpleText").Str(); s != "" {
		return s
	}
	var b strings.Builder
	for _, r := range n.Get("runs").Arr() {
		b.WriteString(r.Get("text").Str())
	}
	return b.String()
}

// Find returns every value under key, depth first, without descending into
// a match and not deeper than maxFindDepth.
func (n Node) Find(key string) []Node {
	var out []Node
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > maxFindDepth {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				if k == key {
					out = append(out, Node{x[k]})
					continue
				}
				walk(x[k], depth+1)
			}
		case []any:
			for _, c := range x {
				walk(c, depth+1)
			}
		}
	}
	walk(n.v, 0)
	return out
}

// First is the value under key at this level, else the first Find match
// (map keys in sorted order, arrays in document order).
func (n Node) First(key string) Node {
	if m, ok := n.v.(map[string]any); ok {
		if c, ok := m[key]; ok {
			return Node{c}
		}
	}
	if f := n.Find(key); len(f) > 0 {
		return f[0]
	}
	return Node{}
}
