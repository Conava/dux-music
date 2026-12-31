package library

import (
	"context"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// renewSource accepts SID=me and SID=me2 (account @me) and SID=other (another account); the rest is refused.
type renewSource struct {
	fakeServer
	cookies string
}

func (s renewSource) Session() source.SessionSpec {
	return source.SessionSpec{SignInURL: "https://music.example.com", Required: []string{"SID"}}
}

func (s renewSource) Ping(context.Context) (source.ServerInfo, error) {
	switch s.cookies {
	case "SID=me", "SID=me2":
		return source.ServerInfo{Account: "Me", AccountID: "@me"}, nil
	case "SID=other":
		return source.ServerInfo{Account: "Other", AccountID: "@other"}, nil
	}
	return source.ServerInfo{}, source.ErrSignInNeeded
}
