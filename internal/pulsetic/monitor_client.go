//nolint:bodyclose
package pulsetic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"path"
	"strconv"
)

var ErrMonitorNotFound = errors.New("monitor not found")

type MonitorClient struct {
	client Client
}

const endpointMonitors = "monitors"

type CreateMonitorRequest struct {
	URLs []string `json:"urls"`
}

func (m MonitorClient) Create(ctx context.Context, monitor Monitor) (Monitor, error) {
	req := CreateMonitorRequest{
		URLs: []string{monitor.URL},
	}
	b, err := json.Marshal(req)
	if err != nil {
		return Monitor{}, err
	}

	res, err := m.client.Do(ctx, http.MethodPost, endpointMonitors, bytes.NewReader(b))
	if err != nil {
		return Monitor{}, err
	}
	defer consumeAndClose(res.Body)

	var monitors []Monitor
	if err := json.NewDecoder(res.Body).Decode(&monitors); err != nil {
		return Monitor{}, err
	}
	consumeAndClose(res.Body)

	if len(monitors) == 0 {
		return Monitor{}, ErrMonitorNotFound
	}
	monitor.ID = monitors[0].ID

	return m.Update(ctx, monitor.ID, monitor)
}

type ListResponse struct {
	CurrentPage int       `json:"current_page"`
	LastPage    int       `json:"last_page"`
	Data        []Monitor `json:"data"`
}

func (m MonitorClient) List(ctx context.Context) iter.Seq2[Monitor, error] {
	return func(yield func(Monitor, error) bool) {
		page := 1
		for {
			res, err := m.ListPage(ctx, page)
			if err != nil {
				yield(Monitor{}, err)
				return
			}

			for _, monitor := range res.Data {
				if !yield(monitor, nil) {
					return
				}
			}

			if page >= res.LastPage {
				break
			}
			page++
		}
	}
}

// ListAll fetches every monitor and refreshes the shared list cache.
func (m MonitorClient) ListAll(ctx context.Context) ([]Monitor, error) {
	gen := listGeneration(m.client.apiKey)
	var list []Monitor
	for monitor, err := range m.List(ctx) {
		if err != nil {
			return nil, err
		}
		list = append(list, monitor)
	}
	storeList(m.client.apiKey, list, gen)
	return list, nil
}

func (m MonitorClient) cachedList() ([]Monitor, bool) {
	return cachedList(m.client.apiKey)
}

func (m MonitorClient) remember(monitor Monitor) {
	if monitor.ID != 0 {
		storeCachedMonitor(m.client.apiKey, monitor)
	}
}

func (m MonitorClient) ListPage(ctx context.Context, page int) (*ListResponse, error) {
	u := endpointMonitors + "?page=" + strconv.Itoa(page)

	res, err := m.client.Do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	defer consumeAndClose(res.Body)

	decoder := json.NewDecoder(res.Body)

	var data ListResponse
	if err := decoder.Decode(&data); err != nil {
		return nil, err
	}
	return &data, nil
}

func (m MonitorClient) Get(ctx context.Context, opts ...FindOption) (Monitor, error) {
	var findBy FindRequest
	for _, opt := range opts {
		opt(&findBy)
	}

	if findBy.ID != nil && *findBy.ID != 0 {
		monitor, err := m.FindByID(ctx, *findBy.ID)
		if !errors.Is(err, ErrMonitorNotFound) {
			return monitor, err
		}
	}

	if findBy.URL != nil && *findBy.URL != "" {
		return m.FindByURL(ctx, *findBy.URL)
	}

	return Monitor{}, ErrMonitorNotFound
}

func (m MonitorClient) FindByID(ctx context.Context, id int64) (Monitor, error) {
	list, ok := m.cachedList()
	if !ok {
		var err error
		if list, err = m.ListAll(ctx); err != nil {
			return Monitor{}, err
		}
	}
	for _, monitor := range list {
		if monitor.ID == id {
			return monitor, nil
		}
	}

	u := path.Join(endpointMonitors, strconv.FormatInt(id, 10))

	res, err := m.client.Do(ctx, http.MethodGet, u, nil)
	if err != nil {
		if respErr := (ResponseError{}); errors.As(err, &respErr) &&
			respErr.Response != nil && respErr.Response.StatusCode == http.StatusNotFound {
			return Monitor{}, ErrMonitorNotFound
		}
		return Monitor{}, err
	}
	defer consumeAndClose(res.Body)

	var parsed UpdateResponse
	err = json.NewDecoder(res.Body).Decode(&parsed)

	if parsed.Data.ID == 0 {
		return Monitor{}, ErrMonitorNotFound
	}
	if err == nil {
		m.remember(parsed.Data)
	}
	return parsed.Data, err
}

// FindByURL searches the cached monitor list, and only reports ErrMonitorNotFound
// after a fresh list, so a stale cache can't cause a duplicate monitor.
func (m MonitorClient) FindByURL(ctx context.Context, url string) (Monitor, error) {
	if list, ok := m.cachedList(); ok {
		if monitor, found := findURL(list, url); found {
			return monitor, nil
		}
	}

	list, err := m.ListAll(ctx)
	if err != nil {
		return Monitor{}, err
	}
	if monitor, found := findURL(list, url); found {
		return monitor, nil
	}
	return Monitor{}, ErrMonitorNotFound
}

func findURL(list []Monitor, url string) (Monitor, bool) {
	for _, monitor := range list {
		if URLsEqual(monitor.URL, url) {
			return monitor, true
		}
	}
	return Monitor{}, false
}

type UpdateResponse struct {
	Data Monitor `json:"data"`
}

func (m MonitorClient) Update(ctx context.Context, id int64, monitor Monitor) (Monitor, error) {
	return m.UpdateParams(ctx, id, monitor.EditParams())
}

func (m MonitorClient) UpdateParams(ctx context.Context, id int64, params MonitorEditParams) (Monitor, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return Monitor{}, err
	}

	u := path.Join(endpointMonitors, strconv.FormatInt(id, 10))
	res, err := m.client.Do(ctx, http.MethodPut, u, bytes.NewReader(b))
	if err != nil {
		return Monitor{}, err
	}
	defer consumeAndClose(res.Body)

	var parsed UpdateResponse
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return Monitor{}, err
	}

	m.remember(parsed.Data)
	return parsed.Data, nil
}

func (m MonitorClient) Delete(ctx context.Context, id int64) error {
	p := path.Join(endpointMonitors, strconv.FormatInt(id, 10))
	res, err := m.client.Do(ctx, http.MethodDelete, p, nil)
	if err != nil {
		return err
	}
	defer consumeAndClose(res.Body)
	forgetCachedMonitor(m.client.apiKey, id)
	return nil
}
