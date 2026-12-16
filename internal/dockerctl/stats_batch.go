package dockerctl

// Batch stats for the overview card wall (P10 T4). The daemon has no batch
// endpoint, so this issues bounded concurrent single-container calls: at most
// four at a time, three seconds each, eight seconds total. A failed sample is
// reported by name and does not fail the batch.

import (
	"context"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

const (
	// MaxStatsBatch is the page's hard ceiling. A host with more running
	// containers shows the first 64 and says so; an unbounded fan-out would
	// turn the overview into a daemon load test.
	MaxStatsBatch     = 64
	statsBatchWorkers = 4
	statsSampleBudget = 3 * time.Second
	statsBatchBudget  = 8 * time.Second
)

// StatsBatch samples up to 64 containers. An empty list means "every running
// container", which is the overview's first paint.
func (c *Client) StatsBatch(ctx context.Context, ids []string) (protocol.DockerStatsBatch, error) {
	refs, skipped, err := c.statsBatchRefs(ctx, ids)
	if err != nil {
		return protocol.DockerStatsBatch{}, err
	}
	batchCtx, cancel := context.WithTimeout(ctx, statsBatchBudget)
	defer cancel()
	out := protocol.DockerStatsBatch{
		ReadAt: c.now().UTC(), Skipped: skipped,
		Samples: make([]protocol.DockerStatsSample, 0, len(refs)),
	}
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		jobs = make(chan string)
	)
	workers := make([]<-chan struct{}, 0, statsBatchWorkers)
	for i := 0; i < statsBatchWorkers; i++ {
		wg.Add(1)
		workers = append(workers, rt.Go("docker.stats_batch", func(_ context.Context) {
			defer wg.Done()
			for ref := range jobs {
				sample, err := c.sample(batchCtx, ref)
				mu.Lock()
				if err != nil {
					out.Errors = append(out.Errors, ref+": "+err.Error())
				} else {
					out.Samples = append(out.Samples, sample)
				}
				mu.Unlock()
			}
		}))
	}
dispatch:
	for _, ref := range refs {
		select {
		case jobs <- ref:
		case <-batchCtx.Done():
			// One named summary for the whole overflow: the containers that were
			// never sampled are not each a failure of their own.
			mu.Lock()
			out.Errors = append(out.Errors, "batch: "+batchCtx.Err().Error())
			mu.Unlock()
			break dispatch
		}
	}
	close(jobs)
	for _, done := range workers {
		<-done
	}
	wg.Wait()
	sortStats(out.Samples)
	return out, nil
}

// sample derives its budget from the batch context, so a sample that is still
// running when the batch budget expires is cut with it instead of overrunning.
func (c *Client) sample(batch context.Context, ref string) (protocol.DockerStats, error) {
	ctx, cancel := context.WithTimeout(batch, statsSampleBudget)
	defer cancel()
	return c.Stats(ctx, ref)
}

// statsBatchRefs resolves the requested ids, deduplicates them and enforces the
// 64 ceiling. The overflow is reported as skipped rather than silently cut.
func (c *Client) statsBatchRefs(ctx context.Context, ids []string) ([]string, []string, error) {
	seen := make(map[string]bool, len(ids))
	refs := make([]string, 0, len(ids))
	for _, raw := range ids {
		ref := strings.TrimSpace(raw)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		list, err := c.fetchContainers(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range list {
			refs = append(refs, item.ID)
		}
	}
	var skipped []string
	if len(refs) > MaxStatsBatch {
		skipped = append(skipped, refs[MaxStatsBatch:]...)
		refs = refs[:MaxStatsBatch]
	}
	return refs, skipped, nil
}

func sortStats(samples []protocol.DockerStatsSample) {
	for i := 1; i < len(samples); i++ {
		for j := i; j > 0 && samples[j].Name < samples[j-1].Name; j-- {
			samples[j], samples[j-1] = samples[j-1], samples[j]
		}
	}
}

// NormalizeStatsIDs validates the comma separated ids query. The limit is the
// same 64 as the batch so the request fails before the daemon is listed.
func NormalizeStatsIDs(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > MaxStatsBatch {
		return nil, requestInvalid("批量 stats 最多 64 个容器")
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		ref := strings.TrimSpace(part)
		if ref == "" {
			continue
		}
		if _, err := NormalizeContainerRef(ref); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, nil
}

// normalizeStatsBatch is the stats_batch branch of NormalizeManageRequest. The
// ids stay a comma separated string on the wire; this validates each entry.
func normalizeStatsBatch(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "ids", "force"); err != nil {
		return err
	}
	ids, err := NormalizeStatsIDs(req.IDs)
	if err != nil {
		return err
	}
	req.IDs = strings.Join(ids, ",")
	return nil
}
