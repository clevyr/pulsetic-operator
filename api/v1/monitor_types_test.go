package v1

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMonitorValues_DesiredRunning(t *testing.T) {
	ptr := func(v int32) *int32 { return &v }

	assert.Nil(t, MonitorValues{}.DesiredRunning())
	if got := (MonitorValues{Status: ptr(0)}).DesiredRunning(); assert.NotNil(t, got) {
		assert.False(t, *got)
	}
	if got := (MonitorValues{Status: ptr(1)}).DesiredRunning(); assert.NotNil(t, got) {
		assert.True(t, *got)
	}
}
