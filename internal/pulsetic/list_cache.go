package pulsetic

import (
	"sync"
	"time"

	"github.com/jellydator/ttlcache/v3"
)

const listCacheTTL = time.Minute

//nolint:gochecknoglobals
var (
	listCache = ttlcache.New[string, []Monitor](
		ttlcache.WithTTL[string, []Monitor](listCacheTTL),
		ttlcache.WithDisableTouchOnHit[string, []Monitor](),
	)
	listCacheStart sync.Once
	listCacheMu    sync.Mutex
	// listCacheGen counts cache writes per API key, so a list fetched while a
	// monitor was being updated doesn't overwrite that update.
	listCacheGen = map[string]uint64{}
)

func cachedList(apiKey string) ([]Monitor, bool) {
	item := listCache.Get(apiKey)
	if item == nil {
		return nil, false
	}
	return item.Value(), true
}

// listGeneration must be read before fetching a list that will be passed to storeList.
func listGeneration(apiKey string) uint64 {
	listCacheMu.Lock()
	defer listCacheMu.Unlock()
	return listCacheGen[apiKey]
}

// storeList caches list unless the cache was written to since gen was read.
func storeList(apiKey string, list []Monitor, gen uint64) {
	listCacheStart.Do(func() { go listCache.Start() })
	listCacheMu.Lock()
	defer listCacheMu.Unlock()
	if listCacheGen[apiKey] != gen {
		return
	}
	listCache.Set(apiKey, list, ttlcache.DefaultTTL)
}

// updateCachedList edits a cached list in place without extending its expiry.
func updateCachedList(apiKey string, update func([]Monitor) []Monitor) {
	listCacheMu.Lock()
	defer listCacheMu.Unlock()
	listCacheGen[apiKey]++

	item := listCache.Get(apiKey)
	if item == nil {
		return
	}
	if ttl := time.Until(item.ExpiresAt()); ttl > 0 {
		listCache.Set(apiKey, update(item.Value()), ttl)
	}
}

func storeCachedMonitor(apiKey string, m Monitor) {
	updateCachedList(apiKey, func(list []Monitor) []Monitor {
		out := make([]Monitor, 0, len(list)+1)
		found := false
		for _, existing := range list {
			if existing.ID == m.ID {
				existing, found = m, true
			}
			out = append(out, existing)
		}
		if !found {
			out = append(out, m)
		}
		return out
	})
}

func forgetCachedMonitor(apiKey string, id int64) {
	updateCachedList(apiKey, func(list []Monitor) []Monitor {
		out := make([]Monitor, 0, len(list))
		for _, existing := range list {
			if existing.ID != id {
				out = append(out, existing)
			}
		}
		return out
	})
}
