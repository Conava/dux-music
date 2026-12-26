package source

import "context"

// LinkTarget is what a web link names: an ItemTrack, ItemAlbum, ItemArtist or ItemPlaylist by its id.
type LinkTarget struct {
	Kind string
	ID   string
}

// ShareLinks is optional: a source whose items have public web addresses.
type ShareLinks interface {
	// ParseLink reads an address of the service, from the address alone. The link is untrusted.
	ParseLink(link string) (LinkTarget, bool)
	// ShareLink is the public address of an item; ok is false for one that has none.
	ShareLink(kind, id string) (string, bool)
}

// SearchSuggester is optional: a source whose service completes a half-typed search.
type SearchSuggester interface {
	SearchSuggestions(ctx context.Context, query string) ([]string, error)
}
