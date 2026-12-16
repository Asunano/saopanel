package agentcore

// The stats caches and the registry-auth projection (P10 T4/T3). They live
// beside the manager rather than in docker_tool.go so that file stays inside the
// architecture budget; the cache semantics are unchanged.

import (
	"context"
	"sort"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const (
	dockerStatsCacheTTL      = 60 * time.Second
	dockerStatsBatchCacheTTL = 10 * time.Second
	// dockerStatsBatchCacheMax bounds the batch cache. Its key is the id set, so
	// a page that filters or pages differently leaves one entry per combination
	// behind; without a ceiling a long-running agent grows the map forever.
	dockerStatsBatchCacheMax = 64
)

// registryAuthOf projects the optional panel-injected credential. An empty
// pair means anonymous; the agent never keeps either value.
func registryAuthOf(req protocol.DockerManageRequest) *dockerctl.RegistryAuth {
	if req.Username == "" && req.Password == "" {
		return nil
	}
	return &dockerctl.RegistryAuth{
		Username: req.Username, Password: req.Password,
		Server: dockerImageHost(req.Reference),
	}
}

// dockerImageHost is the registry host an image reference names, or "" for a
// Docker Hub short name. It is used only as the header's serveraddress.
func dockerImageHost(reference string) string {
	first := strings.SplitN(reference, "/", 2)[0]
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return first
	}
	return ""
}

// cachedStatsBatch is the overview's 10s cache. The key is the canonical id
// set, so a page that hides or reveals one container gets a fresh sample while a
// 15s poll in the same set reuses the last answer.
func (d *agentDocker) cachedStatsBatch(ctx context.Context,
	req protocol.DockerManageRequest) (protocol.DockerStatsBatch, error) {
	key := strings.Join(sortedCommaList(req.IDs), ",")
	if key == "" {
		key = "all"
	}
	now := d.now().UTC()
	d.mu.Lock()
	if cached, ok := d.batches[key]; ok && !req.Force &&
		now.Sub(cached.at) < dockerStatsBatchCacheTTL {
		value := cached.value
		value.Cached = true
		d.mu.Unlock()
		return value, nil
	}
	d.mu.Unlock()
	sampler := d.statsBatchFn
	if sampler == nil {
		sampler = d.client.StatsBatch
	}
	value, err := sampler(ctx, splitCommaList(req.IDs))
	if err != nil {
		return protocol.DockerStatsBatch{}, err
	}
	d.mu.Lock()
	d.storeStatsBatchLocked(key, now, value)
	d.mu.Unlock()
	return value, nil
}

// storeStatsBatchLocked inserts one sample under a bounded cache: entries past
// the TTL go first, and while the map is still at its ceiling the oldest entry
// is dropped. It never changes which entries a lookup may hit. The caller holds
// d.mu.
func (d *agentDocker) storeStatsBatchLocked(key string, now time.Time, value protocol.DockerStatsBatch) {
	if d.batches == nil {
		d.batches = make(map[string]dockerStatsBatchCache)
	}
	for name, cached := range d.batches {
		if now.Sub(cached.at) >= dockerStatsBatchCacheTTL {
			delete(d.batches, name)
		}
	}
	for len(d.batches) >= dockerStatsBatchCacheMax && len(d.batches) > 0 {
		oldest, at, found := "", time.Time{}, false
		for name, cached := range d.batches {
			if !found || cached.at.Before(at) {
				oldest, at, found = name, cached.at, true
			}
		}
		delete(d.batches, oldest)
	}
	d.batches[key] = dockerStatsBatchCache{at: now, value: value}
}

// invalidateAfter drops the samples only when the action succeeded: a refused
// stop must not force every card to re-sample.
func (d *agentDocker) invalidateAfter(err error) {
	if err == nil {
		d.invalidateStatsCaches()
	}
}

// invalidateStatsCaches drops both samples after a lifecycle change, so the
// wall and a single detail cannot disagree about a container that just stopped.
func (d *agentDocker) invalidateStatsCaches() {
	d.mu.Lock()
	d.stats = make(map[string]dockerStatsCache)
	d.batches = make(map[string]dockerStatsBatchCache)
	d.mu.Unlock()
}

func splitCommaList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func sortedCommaList(raw string) []string {
	out := splitCommaList(raw)
	sort.Strings(out)
	return out
}

func (d *agentDocker) cachedStats(ctx context.Context, id string) (protocol.DockerStats, error) {
	now := d.now().UTC()
	d.mu.Lock()
	if cached, ok := d.stats[id]; ok && now.Sub(cached.at) < dockerStatsCacheTTL {
		d.mu.Unlock()
		return cached.value, nil
	}
	d.mu.Unlock()

	value, err := d.client.Stats(ctx, id)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	d.mu.Lock()
	if d.stats == nil {
		d.stats = make(map[string]dockerStatsCache)
	}
	d.stats[id] = dockerStatsCache{at: now, value: value}
	d.mu.Unlock()
	return value, nil
}

// StatsNow samples one container without reading the cache and replaces the
// cached entry, so the explicit refresh of GET /v1/containers/{id}/stats
// ?refresh=1 is also what the next cached read of the same container sees.
func (d *agentDocker) StatsNow(ctx context.Context, id string) (protocol.DockerStats, error) {
	value, err := d.client.Stats(ctx, id)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	d.mu.Lock()
	if d.stats == nil {
		d.stats = make(map[string]dockerStatsCache)
	}
	d.stats[id] = dockerStatsCache{at: d.now().UTC(), value: value}
	d.mu.Unlock()
	return value, nil
}
