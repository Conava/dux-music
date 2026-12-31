package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/duxlabs-dev/dux-music/core/internal/source/ytmusic/stream"
)

func TestStreamReportSaysWhichWayWorked(t *testing.T) {
	assert.Equal(t, "visionos      failed: refused\nios_producer  works: aac, 128 kbit/s\n", streamReport([]stream.Tried{
		{Way: "visionos", Err: errors.New("refused")},
		{Way: "ios_producer", Format: stream.Format{Codec: "aac", Bitrate: 128_000, URL: "https://secret"}},
	}))
}
