package agentcore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func newStatsBatchAgent(calls *int) *agentDocker {
	return &agentDocker{
		now:     func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) },
		stats:   make(map[string]dockerStatsCache),
		batches: make(map[string]dockerStatsBatchCache),
		statsBatchFn: func(_ context.Context, ids []string) (protocol.DockerStatsBatch, error) {
			*calls++
			return protocol.DockerStatsBatch{
				ReadAt: time.Now().UTC(),
				Samples: []protocol.DockerStatsSample{{
					ContainerID: ids[0], Name: ids[0], CPUPercent: 12.5,
				}},
			}, nil
		},
	}
}

func TestStatsBatchCacheAndRefresh(t *testing.T) {
	calls := 0
	d := newStatsBatchAgent(&calls)
	req := protocol.DockerManageRequest{Action: protocol.DockerActionStatsBatch, IDs: "b,a"}
	first, err := d.cachedStatsBatch(context.Background(), req)
	if err != nil || first.Cached || calls != 1 {
		t.Fatalf("first = %+v calls=%d err=%v", first, calls, err)
	}
	// The key is order-insensitive: a,b and b,a share one sample.
	second, err := d.cachedStatsBatch(context.Background(),
		protocol.DockerManageRequest{Action: protocol.DockerActionStatsBatch, IDs: "a,b"})
	if err != nil || !second.Cached || calls != 1 {
		t.Fatalf("second = %+v calls=%d err=%v", second, calls, err)
	}
	third, err := d.cachedStatsBatch(context.Background(),
		protocol.DockerManageRequest{Action: protocol.DockerActionStatsBatch, IDs: "a,b", Force: true})
	if err != nil || third.Cached || calls != 2 {
		t.Fatalf("refresh = %+v calls=%d err=%v", third, calls, err)
	}
	// A successful lifecycle change drops the cache; a failed one does not.
	d.invalidateAfter(errors.New("stop failed"))
	if _, err := d.cachedStatsBatch(context.Background(), req); err != nil || calls != 2 {
		t.Fatalf("failed mutation invalidated: calls=%d err=%v", calls, err)
	}
	d.invalidateAfter(nil)
	if _, err := d.cachedStatsBatch(context.Background(), req); err != nil || calls != 3 {
		t.Fatalf("successful mutation did not invalidate: calls=%d err=%v", calls, err)
	}
}

func TestAPIDockerStatsBatchRoute(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerStatsBatch{
		Samples: []protocol.DockerStatsSample{{ContainerID: "a", Name: "web"}},
	}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathDockerStatsBatch, url.Values{
		"ids": {"a,b"}, "refresh": {"1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	call := dockerCall(t, mgr)
	if call.Action != protocol.DockerActionStatsBatch || call.IDs != "a,b" || !call.Force {
		t.Fatalf("call = %+v", call)
	}
	out := dataAs[protocol.DockerStatsBatch](t, envelopeOf(t, rec))
	if len(out.Samples) != 1 || out.Samples[0].Name != "web" {
		t.Fatalf("payload = %+v", out)
	}
}

func TestAPIDockerStatsBatchRejectsTooMany(t *testing.T) {
	mgr := &apiDockerManager{}
	s := newDockerHTTPTestServer(t, mgr)
	ids := strings.TrimSuffix(strings.Repeat("x,", 65), ",")
	rec := apiGet(t, s, apiPathDockerStatsBatch, url.Values{"ids": {ids}})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	if len(mgr.calls) != 0 {
		t.Fatalf("oversized batch reached backend: %+v", mgr.calls)
	}
}

// TestAgentDockerStatsBatchEmptyDispatch pins the dispatch table fix: an empty
// overview asks stats_batch with no ids and must receive samples[] from the
// daemon's running list (empty here), not docker_unsupported. The real
// dockerctl client is pointed at an httptest Engine so the whole path runs.
func TestAgentDockerStatsBatchEmptyDispatch(t *testing.T) {
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"Version":"29.1.0","ApiVersion":"1.45"}`))
		case "/v1.45/containers/json":
			if r.URL.Path == "/v1.45/containers/json" && r.URL.Query().Get("all") != "" {
				t.Errorf("empty stats batch must list running containers only")
			}
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer engine.Close()

	client := dockerctl.NewClient(dockerctl.Options{BaseURL: engine.URL, HTTPClient: engine.Client()})
	d := &agentDocker{
		client:  client,
		now:     time.Now,
		stats:   make(map[string]dockerStatsCache),
		batches: make(map[string]dockerStatsBatchCache),
	}
	data, err := d.Do(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionStatsBatch,
	})
	if err != nil {
		t.Fatalf("empty batch = %v", err)
	}
	batch, ok := data.(protocol.DockerStatsBatch)
	if !ok || len(batch.Samples) != 0 || len(batch.Errors) != 0 {
		t.Fatalf("batch = %#v", data)
	}
}

// statsRefreshManager adds the uncached sampler to the route fixture: the
// cached read still goes through Do.
type statsRefreshManager struct {
	apiDockerManager
	fresh    int
	freshErr error
}

func (m *statsRefreshManager) StatsNow(_ context.Context, id string) (protocol.DockerStats, error) {
	m.fresh++
	if m.freshErr != nil {
		return protocol.DockerStats{}, m.freshErr
	}
	return protocol.DockerStats{ContainerID: id, CPUPercent: 42}, nil
}

// TestAPIDockerStatsRefresh pins AG-6: only an absent value and "1" are
// accepted, "1" samples again instead of reading the 60s cache, and every
// other spelling is a 422 that never reaches the backend.
func TestAPIDockerStatsRefresh(t *testing.T) {
	mgr := &statsRefreshManager{apiDockerManager: apiDockerManager{
		data: protocol.DockerStats{ContainerID: "web", CPUPercent: 1},
	}}
	s := newDockerHTTPTestServer(t, mgr)
	target := apiPathContainers + "/web/stats"

	rec := apiGet(t, s, target, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cached status = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.fresh != 0 || len(mgr.calls) != 1 || mgr.calls[0].Action != protocol.DockerActionStats {
		t.Fatalf("cached read = %+v fresh=%d", mgr.calls, mgr.fresh)
	}

	mgr.calls = nil
	rec = apiGet(t, s, target, url.Values{"refresh": {"1"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh status = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.fresh != 1 || len(mgr.calls) != 0 {
		t.Fatalf("refresh read = %+v fresh=%d", mgr.calls, mgr.fresh)
	}
	if out := dataAs[protocol.DockerStats](t, envelopeOf(t, rec)); out.CPUPercent != 42 {
		t.Fatalf("refresh payload = %+v", out)
	}

	for _, raw := range []string{"0", "true", "yes", "2"} {
		wantAPIError(t, apiGet(t, s, target, url.Values{"refresh": {raw}}),
			http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
	if mgr.fresh != 1 || len(mgr.calls) != 0 {
		t.Fatalf("an invalid refresh reached the backend: %+v fresh=%d", mgr.calls, mgr.fresh)
	}

	mgr.freshErr = dockerctl.Coded(protocol.CodeDockerContainerNotFound, "no such container")
	wantAPIError(t, apiGet(t, s, target, url.Values{"refresh": {"1"}}),
		http.StatusNotFound, protocol.CodeDockerContainerNotFound)
}

// TestAPIDockerStatsRefreshWithoutSampler: a backend that does not implement
// the uncached sampler keeps answering the cached read.
func TestAPIDockerStatsRefreshWithoutSampler(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerStats{ContainerID: "web"}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := apiGet(t, s, apiPathContainers+"/web/stats", url.Values{"refresh": {"1"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if call := dockerCall(t, mgr); call.Action != protocol.DockerActionStats || call.ID != "web" {
		t.Fatalf("call = %+v", call)
	}
}

// TestStatsBatchCacheIsBounded pins the bounded batch cache: the 10s TTL hit
// behaviour is unchanged, the id-set keyed map never grows past its ceiling
// (the oldest sample is dropped), and an insert purges every expired entry.
func TestStatsBatchCacheIsBounded(t *testing.T) {
	calls := 0
	d := newStatsBatchAgent(&calls)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	sample := func(id string) protocol.DockerStatsBatch {
		t.Helper()
		out, err := d.cachedStatsBatch(context.Background(), protocol.DockerManageRequest{
			Action: protocol.DockerActionStatsBatch, IDs: id,
		})
		if err != nil {
			t.Fatalf("sample %s: %v", id, err)
		}
		return out
	}

	// TTL: a read inside 10s is served from the cache, one at 10s samples again.
	sample("ttl")
	if out := sample("ttl"); !out.Cached || calls != 1 {
		t.Fatalf("inside TTL = %+v calls=%d", out, calls)
	}
	now = now.Add(dockerStatsBatchCacheTTL)
	if out := sample("ttl"); out.Cached || calls != 2 {
		t.Fatalf("at TTL = %+v calls=%d", out, calls)
	}

	// Distinct id sets at one instant: none is expired, so only the ceiling
	// bounds the map.
	for i := 0; i < dockerStatsBatchCacheMax+10; i++ {
		sample(fmt.Sprintf("c%d", i))
		if n := len(d.batches); n > dockerStatsBatchCacheMax {
			t.Fatalf("after %d id sets the cache holds %d entries, want <= %d",
				i+1, n, dockerStatsBatchCacheMax)
		}
	}
	if len(d.batches) != dockerStatsBatchCacheMax {
		t.Fatalf("cache holds %d entries, want exactly %d", len(d.batches), dockerStatsBatchCacheMax)
	}

	// One insert after the TTL: every older entry is purged first.
	before := len(d.batches)
	now = now.Add(dockerStatsBatchCacheTTL)
	sample("fresh")
	if len(d.batches) != 1 {
		t.Fatalf("expired entries were not purged: %d entries (was %d)", len(d.batches), before)
	}
	if _, ok := d.batches["fresh"]; !ok {
		t.Fatal("the new sample was not stored")
	}
}
