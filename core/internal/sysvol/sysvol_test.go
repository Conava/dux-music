package sysvol

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParse(t *testing.T) {
	cases := []struct {
		out     string
		vol     float64
		muted   bool
		wantErr bool
	}{
		{out: "Volume: 0.40\n", vol: 40},
		{out: "Volume: 1.00 [MUTED]\n", vol: 100, muted: true},
		{out: "Volume: 1.25\n", vol: 125},
		{out: "Translate: 0.40\n", wantErr: true},
		{out: "Volume: loud\n", wantErr: true},
		{out: "", wantErr: true},
	}
	for _, tc := range cases {
		vol, muted, err := parse(tc.out)
		if tc.wantErr {
			assert.Error(t, err, tc.out)
			continue
		}
		assert.NoError(t, err, tc.out)
		assert.InDelta(t, tc.vol, vol, 0.001, tc.out)
		assert.Equal(t, tc.muted, muted, tc.out)
	}
}

// Records as pw-dump --monitor prints them, trimmed to what the filter reads.
const (
	sinkParams   = `{"id":31,"type":"PipeWire:Interface:Node","info":{"change-mask":["params"],"props":{"media.class":"Audio/Sink"}}}`
	duplexParams = `{"id":33,"type":"PipeWire:Interface:Node","info":{"change-mask":["params"],"props":{"media.class":"Audio/Duplex"}}}`
	sinkState    = `{"id":31,"type":"PipeWire:Interface:Node","info":{"change-mask":["state"],"props":{"media.class":"Audio/Sink"}}}`
	streamNode   = `{"id":70,"type":"PipeWire:Interface:Node","info":{"change-mask":["params"],"props":{"media.class":"Stream/Output/Audio"}}}`
	clientProps  = `{"id":52,"type":"PipeWire:Interface:Client","info":{"change-mask":["props"],"props":{}}}`
	removed      = `{"id":52,"info":null}`
	defaultSink  = `{"id":40,"type":"PipeWire:Interface:Metadata","props":{"metadata.name":"default"},"metadata":[{"subject":0,"key":"default.audio.sink","type":"Spa:String:JSON","value":{"name":"headless_b"}}]}`
	defaultCfg   = `{"id":40,"type":"PipeWire:Interface:Metadata","props":{"metadata.name":"default"},"metadata":[{"subject":0,"key":"default.configured.audio.sink","type":"Spa:String:JSON","value":{"name":"headless_b"}}]}`
	otherMeta    = `{"id":36,"type":"PipeWire:Interface:Metadata","props":{"metadata.name":"sm-settings"},"metadata":[{"subject":0,"key":"default.audio.sink","value":1}]}`
)

func TestScanPingsOnlyForTheDefaultOutput(t *testing.T) {
	initial := "[" + sinkParams + "," + defaultSink + "]\n"
	cases := []struct {
		name  string
		input string
		pings int
	}{
		{"the first dump asks for a re-read", initial, 1},
		{"records after the first dump that don't matter", initial + "[" + clientProps + "]\n", 1},
		{"volume of a duplex node", initial + "[" + duplexParams + "]\n", 2},
		{"volume or mute of a sink", initial + "[" + sinkParams + "]\n", 2},
		{"new default output", initial + "[" + defaultSink + "]\n", 2},
		{"one ping per relevant record", initial + "[" + sinkParams + "," + clientProps + "," + defaultSink + "]\n[" + sinkParams + "]\n", 4},
		{"sink state change", initial + "[" + sinkState + "]\n", 1},
		{"a stream's params", initial + "[" + streamNode + "]\n", 1},
		{"client changes", initial + "[" + clientProps + "]\n", 1},
		{"removals", initial + "[" + removed + "]\n", 1},
		{"the configured default only", initial + "[" + defaultCfg + "]\n", 1},
		{"another metadata object", initial + "[" + otherMeta + "]\n", 1},
	}
	for _, tc := range cases {
		pings := 0
		err := scan(strings.NewReader(tc.input), func() { pings++ })
		assert.Error(t, err, tc.name)
		assert.Equal(t, tc.pings, pings, tc.name)
	}
}

func TestScanErrors(t *testing.T) {
	err := scan(strings.NewReader(""), func() {})
	assert.ErrorContains(t, err, "ended")

	err = scan(strings.NewReader("[{"), func() {})
	assert.Error(t, err)

	huge := "[" + strings.Repeat(" ", 2*maxRecord) + "]\n"
	err = scan(strings.NewReader("[]\n"+huge), func() {})
	assert.ErrorContains(t, err, "too large")
}
