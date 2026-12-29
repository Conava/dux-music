package source

import "sync/atomic"

// Emptied is a server's own word that its index lists no music, though the app
// holds songs of it.
type Emptied struct{ gone atomic.Bool }

// Gone notes it and is the error for it.
func (m *Emptied) Gone() error {
	m.gone.Store(true)
	return ErrNoMusic
}

// Back says that the server lists its library again.
func (m *Emptied) Back() { m.gone.Store(false) }

// Empty says whether the library was last seen without its music.
func (m *Emptied) Empty() bool { return m.gone.Load() }

// Notices adds the notice of a library without its music.
func (m *Emptied) Notices(out []Notice, library string) []Notice {
	if !m.Empty() {
		return out
	}
	return append(out, Notice{Code: NoticeLibraryEmpty, Detail: library,
		Message: "The server has no music right now. Its music folder may be unavailable."})
}
