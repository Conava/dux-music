package testenv

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func failingSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewSteps(t)
		assert.Fail(s, "before any step")
		s.Step("the clock moves")
		time.Sleep(time.Hour)
		assert.Equal(s, 1, 2)
		s.Errorf("plain %d", 7)
		s.Step("a required result")
		var tb testing.TB = s
		require.True(tb, false, "stops here")
		s.Errorf("never reached")
	})
}

func TestStepsNameTheFailingStep(t *testing.T) {
	out, err := helper("steps", false).CombinedOutput()
	require.Error(t, err)
	got := string(out)
	assert.Contains(t, got, `in step "the clock moves": `)
	assert.Contains(t, got, `in step "the clock moves": plain 7`)
	assert.Contains(t, got, `in step "a required result": `)
	assert.Contains(t, got, "stops here")
	assert.Regexp(t, `steps_test\.go:18: in step`, got, "the failing line is named")
	assert.NotContains(t, got, "never reached")
	assert.NotContains(t, got, `in step "": `)
}
