package pulsetic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonitorEditParams_IsRunning(t *testing.T) {
	running, paused := true, false
	tests := []struct {
		name      string
		isRunning *bool
		want      any
	}{
		{"unset", nil, nil},
		{"running", &running, true},
		{"paused", &paused, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(MonitorEditParams{URL: "https://example.com", IsRunning: tt.isRunning})
			require.NoError(t, err)

			var got map[string]any
			require.NoError(t, json.Unmarshal(b, &got))
			v, ok := got["is_running"]
			if tt.want == nil {
				assert.False(t, ok)
				return
			}
			assert.Equal(t, tt.want, v)
		})
	}
}
