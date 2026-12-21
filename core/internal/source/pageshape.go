package source

import "context"

// PageShaper is a source that can describe the structure of one of its
// service's pages, for a developer to see what the service sends without
// any of the account's text.
type PageShaper interface {
	// PageShape reads page and returns a report with no title, name, URL or
	// full id of the reply.
	PageShape(ctx context.Context, page string) (string, error)
}
