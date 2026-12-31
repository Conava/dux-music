package ipc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-music/core/internal/library"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Param readers for every handler. The CLI sends every value as a string
// (a repeated key as a list), the UI sends JSON types; both are read.

func Str(p map[string]any, key string) string {
	s, _ := p[key].(string)
	return s
}

func Strs(p map[string]any, key string) []string {
	switch v := p[key].(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Num reads a number; ok is false when the key is absent.
func Num(p map[string]any, key string) (n float64, ok bool, err error) {
	switch v := p[key].(type) {
	case nil:
		return 0, false, nil
	case float64:
		return v, true, nil
	case string:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false, fmt.Errorf("%s: %q is not a number", key, v)
		}
		return f, true, nil
	}
	return 0, false, fmt.Errorf("%s: not a number", key)
}

// Int reads a whole number; def when absent or not a number.
func Int(p map[string]any, key string, def int) (int, error) {
	f, ok, err := Num(p, key)
	if err != nil || !ok {
		return def, err
	}
	return int(f), nil
}

func Ints(p map[string]any, key string) ([]int, error) {
	raw, ok := p[key].([]any)
	if !ok && p[key] != nil {
		raw = []any{p[key]}
	}
	out := make([]int, 0, len(raw))
	for _, x := range raw {
		i, err := Int(map[string]any{key: x}, key, 0)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

// playlistRows reads the rows a playlist edit expects, each written
// "position:track id". A malformed one is an error: dropping it would drop the
// protection it asks for.
func playlistRows(p map[string]any, key string) (source.PlaylistRows, error) {
	raw, ok := p[key].([]any)
	switch {
	case p[key] == nil:
		return nil, nil
	case !ok:
		raw = []any{p[key]}
	}
	rows := make(source.PlaylistRows, len(raw))
	for _, x := range raw {
		s, _ := x.(string)
		pos, id, ok := strings.Cut(s, ":")
		at, err := strconv.Atoi(pos)
		if !ok || err != nil || at < 0 {
			return nil, fmt.Errorf("%s: %v is not position:track id", key, x)
		}
		if old, twice := rows[at]; twice && old != id {
			return nil, fmt.Errorf("%s: position %d has two ids", key, at)
		}
		rows[at] = id
	}
	return rows, nil
}

// Bool reads true/false; ok is false when the key is absent or not a bool.
func Bool(p map[string]any, key string) (v, ok bool) {
	switch b := p[key].(type) {
	case bool:
		return b, true
	case string:
		v, err := strconv.ParseBool(b)
		return v, err == nil
	}
	return false, false
}

// first says whether the request asked for a playlist's first page.
func first(p map[string]any) bool {
	v, _ := Bool(p, "first")
	return v
}

// Refs reads track references given as {"library","id"} objects or as
// "library:id" strings.
func Refs(p map[string]any, key string) ([]source.Ref, error) {
	var raw []any
	switch v := p[key].(type) {
	case nil:
		return nil, nil
	case []any:
		raw = v
	default:
		raw = []any{v}
	}
	out := make([]source.Ref, 0, len(raw))
	for _, x := range raw {
		switch v := x.(type) {
		case string:
			lib, id, ok := strings.Cut(v, ":")
			if !ok || lib == "" || id == "" {
				return nil, fmt.Errorf("%s: %q is not library:id", key, v)
			}
			out = append(out, source.Ref{Library: lib, ID: id})
		case map[string]any:
			ref := source.Ref{Library: Str(v, "library"), ID: Str(v, "id")}
			if ref.Library == "" || ref.ID == "" {
				return nil, fmt.Errorf("%s: a track needs library and id", key)
			}
			out = append(out, ref)
		default:
			return nil, fmt.Errorf("%s: unsupported track reference", key)
		}
	}
	return out, nil
}

// Reply writes v or err, for calls that return both. It is for what stays on
// this machine; a handler that calls a server answers with replyServer.
func Reply(w *ConnWriter, id int) func(any, error) {
	return replyWith(w, id, func(err error) { respondLocal(w, id, err) })
}

func replyServer(w *ConnWriter, id int) func(any, error) {
	return replyWith(w, id, func(err error) { respondErr(w, id, err) })
}

func replyWith(w *ConnWriter, id int, fail func(error)) func(any, error) {
	return func(v any, err error) {
		if err != nil {
			fail(err)
			return
		}
		w.Respond(id, v)
	}
}

// errorCoder is an error that names itself for the UI, like source.CodeError.
type errorCoder interface{ ErrorCode() string }

// errorReply is the one mapping of errors to the codes the UI words. Error is
// plain English and Code empty when the UI has none to word; Detail names the
// folder or library a refusal is about.
func errorReply(err error) codedError {
	var d library.Detailed
	var r library.Reason
	var c errorCoder
	switch {
	case errors.As(err, &d):
		return codedError{Error: d.Message, Code: d.Code, Detail: d.Detail}
	case errors.As(err, &r):
		return codedError{Error: r.Message, Code: r.Code}
	case errors.As(err, &c):
		return codedError{Error: source.Clean(err.Error()), Code: c.ErrorCode()}
	case errors.Is(err, source.ErrNotFound):
		return codedError{Error: err.Error(), Code: library.CodeNotFound}
	case errors.Is(err, context.DeadlineExceeded):
		return codedError{Error: "it took too long"}
	}
	return codedError{Error: source.Clean(err.Error())}
}

// serverReply is errorReply for a call to a server: a timeout is the server's.
func serverReply(err error) codedError {
	reply := errorReply(err)
	if reply.Code == "" && errors.Is(err, context.DeadlineExceeded) {
		return codedError{Error: "the server didn't answer in time", Code: library.CodeServerUnreachable}
	}
	return reply
}

// respondErr answers the error of a call to a server.
func respondErr(w *ConnWriter, id int, err error) { writeError(w, id, err, serverReply(err)) }

// respondLocal answers the error of what stays on this machine, a timeout too.
func respondLocal(w *ConnWriter, id int, err error) { writeError(w, id, err, errorReply(err)) }

// RespondCoded is respondLocal for the features outside this package.
func RespondCoded(w *ConnWriter, id int, err error) { respondLocal(w, id, err) }

// writeError sends reply, or for an error without a code its own text.
func writeError(w *ConnWriter, id int, err error, reply codedError) {
	if reply.Code == "" {
		message := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			message = reply.Error
		}
		w.RespondError(id, message)
		return
	}
	reply.ID = id
	_ = w.WriteResponse(reply)
}

type codedError struct {
	ID     int    `json:"id,omitempty"`
	Error  string `json:"error"`
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// ReplyOK answers {ok: true} or the error.
func ReplyOK(w *ConnWriter, id int, err error) {
	Reply(w, id)(map[string]bool{"ok": err == nil}, err)
}

// Capability returns a library's source as the optional interface T, or
// says the library doesn't support what.
func Capability[T any](libs *library.Manager, lib, what string) (T, error) {
	var zero T
	src, err := libs.Get(lib)
	if err != nil {
		return zero, err
	}
	c, ok := src.(T)
	if !ok {
		return zero, errors.New("source " + lib + " does not support " + what)
	}
	return c, nil
}
