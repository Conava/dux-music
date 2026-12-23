// Package capture holds what a process printed, up to a bound.
package capture

import (
	"bytes"
	"sync"
)

// Head keeps the first Max bytes written to it and drops the rest. It may be
// read while something still writes.
type Head struct {
	Max int

	mu sync.Mutex
	// Not embedded: its ReadFrom would let io.Copy bypass Max.
	buf bytes.Buffer
}

func (h *Head) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if room := h.Max - h.buf.Len(); room > 0 {
		h.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// Bytes is what was kept; it is valid until the next Write.
func (h *Head) Bytes() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.Bytes()
}

func (h *Head) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.String()
}
