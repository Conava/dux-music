package recommend

import (
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/Conava/dux-music/core/internal/history"
	"github.com/Conava/dux-music/core/internal/ipc"
	"github.com/Conava/dux-music/core/internal/source"
)

// TopicBlocked says that what is blocked changed.
const TopicBlocked = "blocked"

const (
	// maxBlockedSongs bounds what blocking one song at a time can add up to.
	maxBlockedSongs = 10_000
	maxBlockedText  = 200
)

var errBlockedFull = errors.New("too many songs are blocked")

// Blocks is everything the user blocked.
type Blocks struct {
	Songs   []history.BlockedSong `json:"songs"`
	Artists []HiddenArtist        `json:"artists"`
}

// SongBlocked reads memory only, so the player can ask; Load fills it.
func (s *Service) SongBlocked(ref source.Ref) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.songs[ref]
	return ok
}

// ArtistBlocked says whether one of a track's artists is blocked. Like
// SongBlocked it reads memory only.
func (s *Service) ArtistBlocked(t source.Track) bool {
	artists := t.Artists
	if len(artists) == 0 {
		artists = []source.ArtistRef{{ID: t.ArtistID, Name: t.Artist}}
	}
	keys := make([]string, len(artists))
	for i, a := range artists {
		keys[i] = ArtistKey(t.Library, a.ID, a.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(keys, func(k string) bool { return s.choices[k].HiddenAt > 0 })
}

// Load reads the choices and blocks, once.
func (s *Service) Load(ctx context.Context) error {
	_, err := s.loadedStore(ctx)
	return err
}

func (s *Service) loadedStore(ctx context.Context) (*history.Store, error) {
	h, err := s.store()
	if err != nil {
		return nil, err
	}
	return h, s.load(ctx, h)
}

// Blocks are the blocked songs, the latest first, and artists by name.
func (s *Service) Blocks(ctx context.Context) (Blocks, error) {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return Blocks{}, err
	}
	songs, err := h.BlockedSongs(ctx)
	if err != nil {
		return Blocks{}, err
	}
	artists, err := s.BlockedArtists(ctx)
	return Blocks{Songs: append([]history.BlockedSong{}, songs...), Artists: artists}, err
}

func clip(text string) string {
	text = source.Clean(text)
	for utf8.RuneCountInString(text) > maxBlockedText {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}

func named(library, id string) bool {
	return library != "" && id != "" && source.Clean(library) == library && source.Clean(id) == id
}

// BlockSong stores the block; blocking a blocked song changes nothing.
func (s *Service) BlockSong(ctx context.Context, b history.BlockedSong) error {
	_, err := s.addBlock(ctx, b)
	return err
}

// addBlock is BlockSong; added is false when it was blocked already.
func (s *Service) addBlock(ctx context.Context, b history.BlockedSong) (added bool, err error) {
	added, err = s.storeBlock(ctx, b, maxBlockedSongs)
	if added {
		s.blocksChanged()
	}
	return added, err
}

// storeBlock stores a block without telling anyone; limit 0 is no limit.
func (s *Service) storeBlock(ctx context.Context, b history.BlockedSong, limit int) (added bool, err error) {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return false, err
	}
	if !named(b.Library, b.ID) {
		return false, errors.New("library and id are required")
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	ref := source.Ref{Library: b.Library, ID: b.ID}
	s.mu.Lock()
	_, was := s.songs[ref]
	full := limit > 0 && len(s.songs) >= limit
	s.mu.Unlock()
	switch {
	case was:
		return false, nil
	case full:
		return false, errBlockedFull
	}
	b.Title, b.Artist, b.At = clip(b.Title), clip(b.Artist), h.Now().Unix()
	if err := h.BlockSong(ctx, b); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.songs[ref] = b
	s.mu.Unlock()
	return true, nil
}

// UnblockSong takes a block back; one that isn't there is no error.
func (s *Service) UnblockSong(ctx context.Context, ref source.Ref) error {
	_, _, err := s.unblockSong(ctx, ref)
	return err
}

func (s *Service) unblockSong(ctx context.Context, ref source.Ref) (was history.BlockedSong, removed bool, err error) {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return was, false, err
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	was, ok := s.songs[ref]
	s.mu.Unlock()
	if !ok {
		return was, false, nil
	}
	if err := h.UnblockSong(ctx, ref.Library, ref.ID); err != nil {
		return was, false, err
	}
	s.mu.Lock()
	delete(s.songs, ref)
	s.mu.Unlock()
	s.blocksChanged()
	return was, true, nil
}

// DislikeState says whether ref's account should dislike it, and whether it
// may already. Like SongBlocked it reads memory only.
func (s *Service) DislikeState(ref source.Ref) (want, has bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.songs[ref].Disliked, s.told[ref]
}

// OwedDislikes are a library's songs whose account is behind.
func (s *Service) OwedDislikes(library string) []source.Ref {
	s.mu.Lock()
	defer s.mu.Unlock()
	var owed []source.Ref
	for ref, b := range s.songs {
		if ref.Library == library && b.Disliked && !s.told[ref] {
			owed = append(owed, ref)
		}
	}
	for ref := range s.told {
		if ref.Library == library && !s.songs[ref].Disliked {
			owed = append(owed, ref)
		}
	}
	return owed
}

// Epoch changes when an account's dislikes are forgotten.
func (s *Service) Epoch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// SetDisliked notes what an account was told. It does nothing once an account
// was forgotten since epoch, as the news may be about the old one.
func (s *Service) SetDisliked(ctx context.Context, ref source.Ref, disliked bool, epoch int) error {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return err
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	stale := epoch != s.epoch || s.told[ref] == disliked
	s.mu.Unlock()
	if stale {
		return nil
	}
	if err := h.SetAccountDislike(ctx, ref.Library, ref.ID, disliked); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if disliked {
		s.told[ref] = true
	} else {
		delete(s.told, ref)
	}
	return nil
}

// ForgetDislike is for one the account keeps refusing.
func (s *Service) ForgetDislike(ctx context.Context, ref source.Ref) error {
	return s.forgetDislikes(ctx, func(r source.Ref) bool { return r == ref })
}

// ForgetDislikes is for a library that changed accounts: nothing of the old
// one's may be sent to the new one.
func (s *Service) ForgetDislikes(ctx context.Context, library string) error {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return err
	}
	if err := s.forgetDislikes(ctx, func(ref source.Ref) bool { return ref.Library == library }); err != nil {
		return err
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	s.epoch++
	var told []source.Ref
	for ref := range s.told {
		if ref.Library == library {
			told = append(told, ref)
			delete(s.told, ref)
		}
	}
	s.mu.Unlock()
	for _, ref := range told {
		if err := h.SetAccountDislike(ctx, ref.Library, ref.ID, false); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) forgetDislikes(ctx context.Context, of func(source.Ref) bool) error {
	h, err := s.loadedStore(ctx)
	if err != nil {
		return err
	}
	s.choosing.Lock()
	defer s.choosing.Unlock()
	s.mu.Lock()
	var disliked []history.BlockedSong
	for ref, b := range s.songs {
		if b.Disliked && of(ref) {
			b.Disliked = false
			disliked = append(disliked, b)
		}
	}
	s.mu.Unlock()
	for _, b := range disliked {
		if err := h.BlockSong(ctx, b); err != nil {
			return err
		}
		s.mu.Lock()
		s.songs[source.Ref{Library: b.Library, ID: b.ID}] = b
		s.mu.Unlock()
	}
	return nil
}

// blocksChanged has Home follow and tells the clients.
func (s *Service) blocksChanged() {
	s.Changed(true)
	s.publishBlocked()
}

func (s *Service) publishBlocked() {
	s.cfg.Publish(TopicBlocked, map[string]any{"type": "changed"})
}

// Effects is what a change of the blocks asks of the rest of the app.
type Effects interface {
	// Dislikes says whether the song's account takes a dislike for a block.
	Dislikes(ref source.Ref) bool
	// Blocked takes the song's heart away and has the dislike sent; favorite is
	// what the client saw.
	Blocked(ctx context.Context, b history.BlockedSong, favorite bool)
	// Unblocked has the dislike taken back.
	Unblocked(ctx context.Context, b history.BlockedSong)
	// Changed tells playback; added is a song just blocked.
	Changed(ctx context.Context, added source.Ref)
}

// RegisterBlocks adds the blocked methods; svc is read per request because it
// exists only in the daemon.
func RegisterBlocks(r *ipc.Registry, svc func() *Service, fx Effects) {
	r.Topics(TopicBlocked)
	song := []ipc.ParamSpec{ipc.Req("library", ""), ipc.Req("id", "track id")}
	artist := []ipc.ParamSpec{ipc.Opt("artist", "the artist's name, which holds in every library"), ipc.Opt("library", "with artistId, for an artist without a name"), ipc.Opt("artistId", "")}
	r.Group("blocked", BlocksHandler(svc, fx),
		ipc.MethodSpec{Name: "blocked.list", Desc: "The blocked songs, the latest first, and artists by name", Read: true},
		ipc.MethodSpec{Name: "blocked.addSong", Desc: "Never let a song come up by itself: queues pass over it and nothing suggests it. Takes its heart away and, in a YouTube Music library, dislikes it in the account while Sync favorites is on",
			Params: append(slices.Clone(song), ipc.Opt("title", "shown in the list of blocked songs"), ipc.Opt("artist", "likewise"), ipc.Opt("favorite", "true: it has a heart"))},
		ipc.MethodSpec{Name: "blocked.removeSong", Desc: "Unblock a song, and take back the dislike that blocking it set", Params: song},
		ipc.MethodSpec{Name: "blocked.addArtist", Desc: "Keep an artist out of suggestions, radios, autoplay and library shuffles; albums and playlists still play in full", Params: artist},
		ipc.MethodSpec{Name: "blocked.removeArtist", Desc: "Unblock an artist", Params: artist},
		ipc.MethodSpec{Name: "blocked.import", Desc: "Block songs from a list kept elsewhere, leaving hearts and accounts alone", Params: []ipc.ParamSpec{ipc.Req("songs", "[{library, id, name, artist}]")}},
	)
}

// BlocksHandler answers the blocked methods.
func BlocksHandler(svc func() *Service, fx Effects) ipc.Handler {
	return func(ctx context.Context, w *ipc.ConnWriter, req ipc.Request) {
		s := svc()
		if s == nil {
			w.RespondError(req.ID, "blocking is not available")
			return
		}
		p := req.Params
		a := Artist{Library: ipc.Str(p, "library"), ArtistID: ipc.Str(p, "artistId"), Artist: ipc.Str(p, "artist")}
		ref := source.Ref{Library: ipc.Str(p, "library"), ID: ipc.Str(p, "id")}
		var v any = map[string]bool{"ok": true}
		var err error
		// The window may leave before the account has been told.
		on := context.WithoutCancel(ctx)
		switch req.Method {
		case "blocked.list":
			v, err = s.Blocks(ctx)
		case "blocked.addSong":
			b := history.BlockedSong{Library: ref.Library, ID: ref.ID, Title: ipc.Str(p, "title"), Artist: ipc.Str(p, "artist"),
				Disliked: named(ref.Library, ref.ID) && fx.Dislikes(ref)}
			favorite, _ := ipc.Bool(p, "favorite")
			var added bool
			if added, err = s.addBlock(on, b); added {
				// The song stops before anything else happens to it.
				fx.Changed(on, ref)
				fx.Blocked(on, b, favorite)
			}
		case "blocked.removeSong":
			var was history.BlockedSong
			var removed bool
			if was, removed, err = s.unblockSong(on, ref); removed {
				fx.Unblocked(on, was)
				fx.Changed(on, source.Ref{})
			}
		case "blocked.addArtist":
			if err = s.BlockArtist(on, a); err == nil {
				fx.Changed(on, source.Ref{})
			}
		case "blocked.removeArtist":
			if err = s.UnblockArtist(on, a); err == nil {
				fx.Changed(on, source.Ref{})
			}
		case "blocked.import":
			err = s.importSongs(on, p["songs"], fx)
		}
		ipc.Reply(w, req.ID)(v, err)
	}
}

// importSongs blocks what is listed and not blocked yet; entries without a
// library and id are left out. A list kept elsewhere moves in full, so the
// limit on blocks doesn't apply.
func (s *Service) importSongs(ctx context.Context, list any, fx Effects) error {
	entries, ok := list.([]any)
	if !ok {
		return errors.New("songs must be a list")
	}
	changed := false
	var err error
	// The window's list has the oldest first.
	for _, e := range entries {
		m, _ := e.(map[string]any)
		b := history.BlockedSong{Library: ipc.Str(m, "library"), ID: ipc.Str(m, "id"), Title: ipc.Str(m, "name"), Artist: ipc.Str(m, "artist")}
		if !named(b.Library, b.ID) {
			continue
		}
		var added bool
		if added, err = s.storeBlock(ctx, b, 0); err != nil {
			break
		}
		changed = changed || added
	}
	if changed {
		s.blocksChanged()
		fx.Changed(ctx, source.Ref{})
	}
	return err
}
