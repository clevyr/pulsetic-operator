package pulsetic

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

//nolint:gochecknoglobals
var states sync.Map

// state is shared by every Client using the same API key.
type state struct {
	mu           sync.Mutex
	blockedUntil time.Time
}

func stateFor(apiKey string) *state {
	if s, ok := states.Load(apiKey); ok {
		return s.(*state) //nolint:errcheck
	}
	s, _ := states.LoadOrStore(apiKey, &state{})
	return s.(*state) //nolint:errcheck
}

func (s *state) waitDuration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Until(s.blockedUntil)
}

func (s *state) blockFor(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if until := time.Now().Add(d); until.After(s.blockedUntil) {
		s.blockedUntil = until
	}
}

const defaultRetryAfter = time.Minute

func retryAfter(res *http.Response) time.Duration {
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return defaultRetryAfter
}
