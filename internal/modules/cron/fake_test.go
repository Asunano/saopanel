package cron

// A queue with no queue, for the module's own tests.

import (
	"context"

	"saopanel/internal/jobs"
)

type fakeQueue struct {
	list []jobs.Job
	last jobs.Spec
}

func (f *fakeQueue) List(context.Context, int) ([]jobs.Job, error) { return f.list, nil }

func (f *fakeQueue) Submit(_ context.Context, spec jobs.Spec) (jobs.Job, bool, error) {
	f.last = spec
	return jobs.Job{ID: "j1", Kind: spec.Kind, Target: spec.Target}, true, nil
}
