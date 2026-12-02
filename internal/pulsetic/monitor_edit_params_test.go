package pulsetic

import (
	"encoding/json"
	"testing"

	"github.com/clevyr/pulsetic-operator/internal/pulsetic/pulsetictypes"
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

func TestMonitorEditParamsMatches(t *testing.T) {
	running, paused := true, false
	current := Monitor{
		Name:                 "Example",
		URL:                  "https://example.org",
		UptimeCheckFrequency: 60,
		IsRunning:            true,
		RequestMethod:        pulsetictypes.MethodHEAD,
		RequestTimeout:       10,
	}

	tests := []struct {
		name   string
		params MonitorEditParams
		want   bool
	}{
		{"empty", MonitorEditParams{}, true},
		{"same", MonitorEditParams{Name: "Example", URL: "https://example.org", UptimeCheckFrequency: 60}, true},
		{"same running", MonitorEditParams{IsRunning: &running}, true},
		{"same request", MonitorEditParams{Request: Request{Method: "head", Timeout: 10}}, true},
		{"renamed", MonitorEditParams{Name: "Other"}, false},
		{"interval", MonitorEditParams{UptimeCheckFrequency: 300}, false},
		{"pause", MonitorEditParams{IsRunning: &paused}, false},
		{"request method", MonitorEditParams{Request: Request{Method: "get"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.params.Matches(current))
		})
	}
}
