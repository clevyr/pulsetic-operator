package maintenance

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDesiredRunning(t *testing.T) {
	running, paused := ptr(true), ptr(false)
	tests := []struct {
		name                string
		spec                *bool
		isRunning           bool
		active              bool
		pausedByMaintenance bool
		want                *bool
		wantPaused          bool
	}{
		{"unmanaged running", nil, true, false, false, nil, false},
		{"unmanaged paused by hand", nil, false, false, false, nil, false},
		{"spec running", running, false, false, false, running, false},
		{"spec paused", paused, true, false, false, paused, false},
		{"maintenance pauses running monitor", nil, true, true, false, paused, true},
		{"maintenance keeps its pause", nil, false, true, true, paused, true},
		{"maintenance leaves hand-paused monitor alone", nil, false, true, false, nil, false},
		{"maintenance does not resume spec running", running, false, true, false, nil, false},
		{"maintenance ends and resumes", nil, false, false, true, running, false},
		{"maintenance ends and spec stays paused", paused, false, false, true, paused, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotPaused := DesiredRunning(tt.spec, tt.isRunning, tt.active, tt.pausedByMaintenance)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantPaused, gotPaused)
		})
	}
}
