package jobs

// Submission: validate, deduplicate, queue.
//
// The deduplication rule is the whole point of this file, so it is worth reading
// even if you only came for Submit: a finished job never absorbs a new one.

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// Submit validates, deduplicates and queues a job. created is false when the key
// matched a job that is still queued or running.
//
// Only a live job may absorb a submission. Deduplicating against a finished one
// meant that a single failure blocked every later attempt for 24 hours: the
// caller got the old failed row back and nothing ran. A finished job with the
// same key is history, so the new job gets a fresh key (retry:<unix>) and runs.
// A manual submission gets a random key for the same reason: two clicks are two
// attempts, unless the first is still in flight.
func (s *Service) Submit(ctx context.Context, spec Spec) (Job, bool, error) {
	if err := spec.Validate(); err != nil {
		return Job{}, false, err
	}
	key := spec.IdempotencyKey
	switch {
	case key == "" && spec.Priority == PriorityManual:
		key = "manual:" + NewID()
	case key == "":
		key = autoKey(spec, s.now())
	}

	s.subMu.Lock()
	defer s.subMu.Unlock()

	if key != "" {
		old, ok, err := s.st.FindIdem(ctx, key, s.now().Add(-24*time.Hour))
		if err != nil {
			return Job{}, false, err
		}
		if ok {
			if !old.Status.Terminal() {
				return old, false, nil
			}
			// The key belongs to a finished job. Keep the history and give this
			// attempt its own key, otherwise it would be deduplicated into a row
			// that is already over.
			key = "retry:" + strconv.FormatInt(s.now().Unix(), 10)
		}
	}

	now := s.now().UTC()
	specJSON := "{}"
	if spec.Cron != nil {
		if raw, err := json.Marshal(spec.Cron); err == nil {
			specJSON = string(raw)
		}
	} else if spec.Backup != nil {
		if raw, err := json.Marshal(spec.Backup); err == nil {
			specJSON = string(raw)
		}
	} else if spec.Database != nil {
		if raw, err := json.Marshal(spec.Database); err == nil {
			specJSON = string(raw)
		}
	}
	j := Job{
		ID: NewID(), Kind: spec.Kind, Target: spec.Target, Dest: spec.Dest,
		Node: spec.Node, Status: StatusQueued, Priority: spec.Priority,
		IdempotencyKey: key, Attempt: 1, CreatedAt: now,
		RuntimeMaxSec: spec.RuntimeMaxSec, ProbeSec: spec.ProbeSec,
		Command: spec.Command, RunAs: spec.RunAs, SpecJSON: specJSON,
	}
	if err := s.st.Insert(ctx, j); err != nil {
		return Job{}, false, err
	}
	s.signal()
	return j, true, nil
}

// checkDegraded refuses a backup whose input exceeds the degraded cap. With
// systemd the cgroup enforces 256MB regardless of input size; without it the
// copy runs in a plain process, and a 2GB backup could take the box down.
