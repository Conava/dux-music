package innertube

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAClientKeepsTheRealRateUnlessToldOtherwise(t *testing.T) {
	real, err := New(Options{})
	require.NoError(t, err)
	assert.EqualValues(t, rateLimit, real.lim.rate)

	quick, err := New(Options{Rate: 1000})
	require.NoError(t, err)
	assert.EqualValues(t, 1000, quick.lim.rate)
}
