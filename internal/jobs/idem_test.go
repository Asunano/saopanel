package jobs

import (
	"context"
	"testing"
)

// TestFinishedJobDoesNotAbsorbANewSubmission: the bug that made an install look
// like it did nothing. A failed job with a key must not swallow the next one.
func TestFinishedJobDoesNotAbsorbANewSubmission(t *testing.T) {
	svc, cancel := newTestService(t, script(t, "exit 1"))
	defer cancel()
	ctx := context.Background()

	spec := Spec{Kind: KindProbe, Priority: PriorityManual, IdempotencyKey: "app_install:nginx", ProbeSec: 1}
	first, created, err := svc.Submit(ctx, spec)
	if err != nil || !created {
		t.Fatalf("first submit: %v created=%v", err, created)
	}
	waitStatus(t, svc, first.ID, StatusFailed)

	second, created, err := svc.Submit(ctx, spec)
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if !created || second.ID == first.ID {
		t.Fatalf("a finished job absorbed the next submission: id=%s created=%v", second.ID, created)
	}
	if second.IdempotencyKey == first.IdempotencyKey {
		t.Fatalf("the new job reused the finished job's key %q", second.IdempotencyKey)
	}
	if second.IdempotencyKey[:6] != "retry:" {
		t.Fatalf("new key = %q, want retry:<unix>", second.IdempotencyKey)
	}
}

// TestRunningJobAbsorbsASecondSubmission: the deduplication that we do want.
func TestRunningJobAbsorbsASecondSubmission(t *testing.T) {
	svc, cancel := newTestService(t, script(t, "sleep 30"))
	defer cancel()
	ctx := context.Background()

	spec := Spec{Kind: KindProbe, Priority: PriorityManual, IdempotencyKey: "app_install:nginx", ProbeSec: 30}
	first, _, err := svc.Submit(ctx, spec)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	waitStatus(t, svc, first.ID, StatusRunning)

	second, created, err := svc.Submit(ctx, spec)
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if created || second.ID != first.ID {
		t.Fatalf("a running job did not absorb the duplicate: id=%s created=%v", second.ID, created)
	}
}

// TestManualJobsGetTheirOwnKey: two manual clicks are two attempts.
func TestManualJobsGetTheirOwnKey(t *testing.T) {
	svc, cancel := newTestService(t, script(t, "sleep 0.1"))
	defer cancel()
	ctx := context.Background()

	a, _, err := svc.Submit(ctx, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := svc.Submit(ctx, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || a.IdempotencyKey == b.IdempotencyKey {
		t.Fatalf("two manual submissions collapsed: %s/%s %s/%s", a.ID, b.ID, a.IdempotencyKey, b.IdempotencyKey)
	}
	if a.IdempotencyKey[:7] != "manual:" {
		t.Fatalf("manual key = %q", a.IdempotencyKey)
	}
}
