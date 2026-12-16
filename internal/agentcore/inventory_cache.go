package agentcore

import (
	"sync"
	"time"

	"saopanel/pkg/agentapi"
)

// inventoryCacheTTL is the §8.2 cache window: a dashboard that refreshes every
// second must not re-read the app tree or /proc/stat on a 1C1G box. `fresh=1`
// bypasses it.
const inventoryCacheTTL = 10 * time.Second

// inventoryCacheEntry is one built document. The revision is stored in the
// document's etag; the entry keeps its own build time so a clock that steps
// backwards cannot make an old document look fresh forever.
type inventoryCacheEntry struct {
	doc   agentapi.Inventory
	built time.Time
}

// inventoryCache holds at most one document per normalised `include` set. One
// entry per set keeps the ETag honest: two different bodies must never share a
// validator, and §8.2 fixes the etag format to "inv:<node_id>:<revision>", so
// the revision counter is what distinguishes them. The number of sets a client
// can ask for is bounded by the six section names, so the map stays small.
type inventoryCache struct {
	now func() time.Time
	ttl time.Duration

	mu      sync.Mutex
	rev     uint64
	entries map[string]inventoryCacheEntry
}

func newInventoryCache(now func() time.Time) *inventoryCache {
	if now == nil {
		now = time.Now
	}
	return &inventoryCache{
		now:     now,
		ttl:     inventoryCacheTTL,
		entries: make(map[string]inventoryCacheEntry, 4),
	}
}

// load returns the cached document for key, or builds a new one with the next
// revision. build runs under the cache lock on purpose: a burst of dashboard
// requests must collapse into one scan, not race six readdirs plus six /proc
// samples. The scan is local and bounded (two readdirs), so holding the lock
// costs milliseconds.
func (c *inventoryCache) load(key string, fresh bool, build func(revision uint64) agentapi.Inventory) agentapi.Inventory {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if !fresh {
		if e, ok := c.entries[key]; ok && now.Sub(e.built) < c.ttl {
			return e.doc
		}
	}
	c.rev++
	doc := build(c.rev)
	c.entries[key] = inventoryCacheEntry{doc: doc, built: now}
	return doc
}

// reset drops every entry. Only tests use it; production keeps the cache for
// the life of the listener.
func (c *inventoryCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]inventoryCacheEntry, 4)
	c.rev = 0
}
