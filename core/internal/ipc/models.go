// Package ipc is the daemon's socket protocol: newline-delimited JSON
// requests and replies plus an event stream, on dux-go/ipc.
package ipc

import (
	duxipc "github.com/duxlabs-dev/dux-go/ipc"
)

const (
	AppName    = "dmusic"
	APIVersion = 1

	// TopicPlaylists says a server playlist changed through this player.
	TopicPlaylists = "playlists"
	// TopicPlaylistLoad says the rest of a playlist that came as a first page
	// has loaded (playlistComplete) or could not (playlistFailed).
	TopicPlaylistLoad = "playlistLoad"
)

type (
	Request    = duxipc.Request
	ConnWriter = duxipc.ConnWriter
	Subscriber = duxipc.Subscriber
	Client     = duxipc.Client
)

var Dial = duxipc.Dial

func FindRunningSocket() (string, error) { return duxipc.FindRunningSocket(AppName) }
