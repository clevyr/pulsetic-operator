package pulsetic

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRetryAfter(t *testing.T) {
	res := &http.Response{Header: http.Header{}}
	assert.Equal(t, defaultRetryAfter, retryAfter(res))

	res.Header.Set("Retry-After", "53")
	assert.Equal(t, 53*time.Second, retryAfter(res))

	res.Header.Set("Retry-After", "soon")
	assert.Equal(t, defaultRetryAfter, retryAfter(res))
}

func TestStateBlockFor(t *testing.T) {
	s := &state{}
	s.blockFor(time.Minute)
	s.blockFor(time.Second)
	assert.Greater(t, s.waitDuration(), 50*time.Second)
}

func TestStateFor(t *testing.T) {
	first := stateFor(t.Name())
	assert.Same(t, first, stateFor(t.Name()))
	assert.NotSame(t, first, stateFor(t.Name()+"-other"))
}
