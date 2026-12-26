package source

import "context"

// FolderBrowser lists a library by the folders its tracks lie in.
type FolderBrowser interface {
	Folders(ctx context.Context, q FolderQuery) (FolderPage, error)
}

// FolderQuery asks for one folder. A path is "root/folder/folder", "" the list
// of roots. A path only comes from an earlier answer: bytes JSON can't carry
// are written %XX in it.
type FolderQuery struct {
	Path string
	// Search lists what below the folder matches it instead.
	Search string
	// All asks for the refs of every track below, in folder order.
	All bool
}

// FolderEntry is a folder; Folders and Tracks count what lies directly in it.
type FolderEntry struct {
	Library string `json:"library"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Folders int    `json:"folders"`
	Tracks  int    `json:"tracks"`
	// Unavailable says the folder's files aren't there, as with a drive
	// that is unplugged.
	Unavailable bool `json:"unavailable,omitempty"`
}

// FolderPage answers a FolderQuery. Crumbs lead from the root to the folder;
// Tracks are in file name order.
type FolderPage struct {
	Path    string        `json:"path"`
	Crumbs  []FolderEntry `json:"crumbs"`
	Folders []FolderEntry `json:"folders"`
	Tracks  []Track       `json:"tracks"`
	Refs    []Ref         `json:"refs,omitempty"`
}
