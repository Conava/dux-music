package mp4

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// moofOffsets lists the offsets of the top-level moof boxes of a file.
func moofOffsets(t *testing.T, data []byte) []int {
	t.Helper()
	var offs []int
	for off := 0; off+8 <= len(data); {
		size := int(binary.BigEndian.Uint32(data[off:]))
		if string(data[off+4:off+8]) == "moof" {
			offs = append(offs, off)
		}
		require.GreaterOrEqual(t, size, 8)
		off += size
	}
	return offs
}

func TestScanDurationFailingOnACorruptMoofKeepsTheReadPlace(t *testing.T) {
	data := fixture(t, "tone-frag-nosidx.m4a")
	all := readAll(t, open(t, data, true))
	offs := moofOffsets(t, data)
	require.Greater(t, len(offs), 3)

	// A moof whose size is below a box header stops the walk.
	bad := append([]byte(nil), data...)
	binary.BigEndian.PutUint32(bad[offs[2]:], 4)

	for _, read := range []int{0, 2} {
		d := open(t, bad, true)
		for range read {
			_, err := d.ReadPacket()
			require.NoError(t, err)
		}
		_, err := d.ScanDuration()
		require.ErrorIs(t, err, ErrInvalid)
		for i := read; i < read+2; i++ {
			p, err := d.ReadPacket()
			require.NoError(t, err)
			assert.Equal(t, all[i], p, "packet %d after the failed scan (read %d before)", i, read)
		}
	}
}
