package recommend

import (
	"encoding/json"
	"errors"

	"github.com/Conava/dux-music/core/internal/source"
)

// Home's own shelves.
const (
	ShelfBecause       = "because"
	ShelfDiscover      = "discover"
	ShelfNewReleases   = "newReleases"
	ShelfForgotten     = "forgotten"
	ShelfKeepListening = "keepListening"
	ShelfTimeOfDay     = "timeOfDay"
	ShelfWeekly        = "weekly"
)

// Why an item is on its shelf.
const (
	ReasonSimilar   = "similar"
	ReasonBecause   = "because"
	ReasonNew       = "new"
	ReasonForgotten = "forgotten"
	ReasonContinue  = "continue"
	ReasonTime      = "time"
	ReasonFresh     = "fresh"
)

const kindPlaylist = "playlist"

// Reason is a code the UI words, and the item it goes back to, if any.
type Reason struct {
	Code        string `json:"code"`
	SeedKind    string `json:"seedKind,omitempty"`
	SeedID      string `json:"seedId,omitempty"`
	SeedLibrary string `json:"seedLibrary,omitempty"`
	SeedName    string `json:"seedName,omitempty"`
}

// Item is a shelf entry. Clients get the fields of its track, album, artist or
// playlist with what every kind has in common beside them.
type Item struct {
	source.ShelfItem
	Reason Reason `json:"reason"`
	Policy int    `json:"policy"`
	// SeedArtists are the keys of the artists Reason goes back to. They are
	// kept, not told to clients.
	SeedArtists []string `json:"seedArtists,omitempty"`
}

// keptItem is an Item as it is stored: whole, and not flattened.
type keptItem Item

func (it Item) MarshalJSON() ([]byte, error) {
	type common struct {
		Kind   string `json:"kind"`
		Reason Reason `json:"reason"`
		Policy int    `json:"policy"`
	}
	c := common{it.Type, it.Reason, it.Policy}
	switch {
	case it.Track != nil:
		return json.Marshal(struct {
			*source.Track
			common
		}{it.Track, c})
	case it.Album != nil:
		return json.Marshal(struct {
			*source.Album
			common
			Title string `json:"title"`
		}{it.Album, c, it.Album.Name})
	case it.Artist != nil:
		return json.Marshal(struct {
			*source.Artist
			common
			Title string `json:"title"`
			By    string `json:"artist"`
			ByID  string `json:"artistId"`
		}{it.Artist, c, it.Artist.Name, it.Artist.Name, it.Artist.ID})
	case it.Playlist != nil:
		return json.Marshal(struct {
			*source.Playlist
			common
			Title string `json:"title"`
		}{it.Playlist, c, it.Playlist.Name})
	}
	return nil, errors.New("an item without content")
}

// Seed is what a whole shelf goes back to.
type Seed struct {
	Kind    string `json:"kind"`
	Library string `json:"library"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Artist  string `json:"artist,omitempty"`
}

// Shelf is one of Home's own.
type Shelf struct {
	ID    string `json:"id"`
	Seed  *Seed  `json:"seed,omitempty"`
	Items []Item `json:"items"`
}

// Home is the answer to recs.home. Preparing says a fuller one follows.
type Home struct {
	Day       string  `json:"day"`
	Shelves   []Shelf `json:"shelves"`
	Preparing bool    `json:"preparing"`
}

func trackItem(t source.Track) Item {
	return Item{ShelfItem: source.ShelfItem{Type: source.ItemTrack, Track: &t}}
}

func albumItem(a source.Album) Item {
	a.Tracks = nil
	return Item{ShelfItem: source.ShelfItem{Type: source.ItemAlbum, Album: &a}}
}

func artistItem(a source.Artist) Item {
	return Item{ShelfItem: source.ShelfItem{Type: source.ItemArtist, Artist: &a}}
}

func playlistItem(p source.Playlist) Item {
	return Item{ShelfItem: source.ShelfItem{Type: kindPlaylist, Playlist: &p}}
}

func (it Item) key() itemKey {
	switch {
	case it.Track != nil:
		return itemKey{source.ItemTrack, it.Track.Library, it.Track.ID}
	case it.Album != nil:
		return itemKey{source.ItemAlbum, it.Album.Library, it.Album.ID}
	case it.Artist != nil:
		return itemKey{source.ItemArtist, it.Artist.Library, it.Artist.ID}
	case it.Playlist != nil:
		return itemKey{kindPlaylist, it.Playlist.Library, it.Playlist.ID}
	}
	return itemKey{}
}

// artistsOf are the keys of everyone the item is credited to.
func (m *Model) artistsOf(it Item) []string {
	switch {
	case it.Track != nil:
		return m.trackKeys(*it.Track)
	case it.Album != nil:
		return m.albumKeys(*it.Album)
	case it.Artist != nil:
		return m.keysOf(it.Artist.Library, nil, it.Artist.Name, it.Artist.ID)
	}
	return nil
}
