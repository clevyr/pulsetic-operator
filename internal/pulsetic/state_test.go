package pulsetic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

type fakeAPI struct {
	monitors []Monitor
	status   int
	requests atomic.Int32
	lists    atomic.Int32
	gets     atomic.Int32
	puts     atomic.Int32
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(`{"message":"error"}`))
		return
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/monitors":
		f.lists.Add(1)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		const perPage = 2
		lastPage := max((len(f.monitors)+perPage-1)/perPage, 1)
		start := min((page-1)*perPage, len(f.monitors))
		end := min(start+perPage, len(f.monitors))
		_ = json.NewEncoder(w).Encode(ListResponse{CurrentPage: page, LastPage: lastPage, Data: f.monitors[start:end]})
	case strings.HasPrefix(r.URL.Path, "/monitors/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/monitors/"), 10, 64)
		if r.Method == http.MethodPut {
			f.puts.Add(1)
		} else {
			f.gets.Add(1)
		}
		for _, m := range f.monitors {
			if m.ID == id {
				_ = json.NewEncoder(w).Encode(UpdateResponse{Data: m})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not found."}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newFakeClient(t *testing.T, api *fakeAPI) Client {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return Client{url: srv.URL, apiKey: t.Name(), state: &state{}}
}

func fakeMonitors(n int) []Monitor {
	monitors := make([]Monitor, 0, n)
	for i := 1; i <= n; i++ {
		monitors = append(monitors, Monitor{
			ID:        int64(i),
			URL:       "https://example.com/" + strconv.Itoa(i),
			IsRunning: true,
		})
	}
	return monitors
}

func TestFindByIDUsesOneListForMany(t *testing.T) {
	api := &fakeAPI{monitors: fakeMonitors(5)}
	c := newFakeClient(t, api)

	for id := int64(1); id <= 5; id++ {
		m, err := c.Monitors().FindByID(t.Context(), id)
		require.NoError(t, err)
		assert.Equal(t, id, m.ID)
	}
	assert.EqualValues(t, 3, api.lists.Load(), "one full list across 3 pages")
	assert.Zero(t, api.gets.Load())
}

func TestFindByIDNotFound(t *testing.T) {
	api := &fakeAPI{monitors: fakeMonitors(1)}
	c := newFakeClient(t, api)

	_, err := c.Monitors().FindByID(t.Context(), 99)
	require.ErrorIs(t, err, ErrMonitorNotFound)
	assert.EqualValues(t, 1, api.gets.Load(), "falls back to a direct lookup")
}

func TestFindByURLRefreshesBeforeNotFound(t *testing.T) {
	api := &fakeAPI{monitors: fakeMonitors(1)}
	c := newFakeClient(t, api)

	_, err := c.Monitors().FindByURL(t.Context(), "https://example.com/1")
	require.NoError(t, err)

	api.monitors = fakeMonitors(2)
	m, err := c.Monitors().FindByURL(t.Context(), "https://example.com/2/")
	require.NoError(t, err)
	assert.EqualValues(t, 2, m.ID)
	assert.EqualValues(t, 2, api.lists.Load())

	_, err = c.Monitors().FindByURL(t.Context(), "https://example.com/missing")
	require.ErrorIs(t, err, ErrMonitorNotFound)
}

func TestGetDoesNotFallBackOnRateLimit(t *testing.T) {
	api := &fakeAPI{status: http.StatusTooManyRequests}
	c := newFakeClient(t, api)

	_, err := c.Monitors().Get(t.Context(), FindByID(1), FindByURL("https://example.com"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrMonitorNotFound)

	var respErr ResponseError
	require.ErrorAs(t, err, &respErr)
	assert.Equal(t, http.StatusTooManyRequests, respErr.Response.StatusCode)
	assert.EqualValues(t, 1, api.requests.Load(), "no URL fallback after a 429")
	assert.Greater(t, c.state.waitDuration(), time.Duration(0), "Retry-After blocks further requests")
}

func TestUpdateRefreshesCache(t *testing.T) {
	api := &fakeAPI{monitors: fakeMonitors(1)}
	c := newFakeClient(t, api)

	_, err := c.Monitors().FindByID(t.Context(), 1)
	require.NoError(t, err)

	const name = "Updated"
	api.monitors[0].Name = name
	_, err = c.Monitors().UpdateParams(t.Context(), 1, MonitorEditParams{Name: name})
	require.NoError(t, err)

	m, err := c.Monitors().FindByID(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, name, m.Name)
	assert.EqualValues(t, 1, api.lists.Load())
}

func TestStoreListSkipsAfterConcurrentWrite(t *testing.T) {
	key := t.Name()
	gen := listGeneration(key)
	storeCachedMonitor(key, Monitor{ID: 1, Name: "Updated"})
	storeList(key, []Monitor{{ID: 1, Name: "Stale"}}, gen)

	_, ok := cachedList(key)
	assert.False(t, ok, "a list fetched before a write must not be cached")

	storeList(key, []Monitor{{ID: 1, Name: "Fresh"}}, listGeneration(key))
	list, ok := cachedList(key)
	require.True(t, ok)
	assert.Equal(t, "Fresh", list[0].Name)
}

func TestDoTreatsBadRequestAsError(t *testing.T) {
	api := &fakeAPI{status: http.StatusBadRequest}
	c := newFakeClient(t, api)

	res, err := c.Do(t.Context(), http.MethodGet, "/monitors", nil) //nolint:bodyclose
	assert.Nil(t, res)
	var respErr ResponseError
	require.ErrorAs(t, err, &respErr)
	assert.Equal(t, http.StatusBadRequest, respErr.Response.StatusCode)
	assert.Equal(t, "error", respErr.Message)
}
