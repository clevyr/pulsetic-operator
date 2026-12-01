package maintenance

// DesiredRunning decides the running state to send to Pulsetic.
//
// spec is the running state requested by the Monitor (nil when unset), isRunning is the monitor's current state,
// active reports whether a maintenance window is in effect, and pausedByMaintenance reports whether an earlier
// maintenance window paused the monitor.
//
// It returns the running state to send (nil leaves it unchanged) and whether the monitor is now paused by
// maintenance. Maintenance never resumes a monitor it didn't pause.
func DesiredRunning(spec *bool, isRunning, active, pausedByMaintenance bool) (*bool, bool) {
	if active {
		if isRunning || pausedByMaintenance {
			return ptr(false), true
		}
		if spec != nil && !*spec {
			return spec, false
		}
		return nil, false
	}

	if spec != nil {
		return spec, false
	}
	if pausedByMaintenance {
		return ptr(true), false
	}
	return nil, false
}

func ptr[T any](v T) *T {
	return &v
}
