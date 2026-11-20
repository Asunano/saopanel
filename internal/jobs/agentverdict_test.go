package jobs

import (
	"context"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// TestAgentVerdictKeepsTheThreeEndingsApart: a dropped link is not a cancel.
// The row has to say executor_unavailable so the operator knows to retry, and
// cancel_requested must stay false because nobody cancelled anything.
func TestAgentVerdictKeepsTheThreeEndingsApart(t *testing.T) {
	limit := time.Minute
	cases := []struct {
		name     string
		res      protocol.JobResult
		err      error
		ctxDone  bool
		canceled bool
		want     Status
		wantMsg  string
	}{
		{
			name: "link dropped mid-run", res: protocol.JobResult{Code: protocol.CodeNodeOffline},
			want: StatusFailed, wantMsg: CodeExecutorUnavailable,
		},
		{
			name: "no agent at all", err: ErrNoAgent,
			want: StatusFailed, wantMsg: CodeExecutorUnavailable,
		},
		{
			name: "user pressed cancel", ctxDone: true, canceled: true,
			want: StatusCanceled, wantMsg: "canceled",
		},
		{
			name: "context died without a cancel request", ctxDone: true,
			want: StatusFailed, wantMsg: CodeExecutorUnavailable,
		},
		{
			name: "install failed", res: protocol.JobResult{Code: "checksum_mismatch", Msg: "bad sum"},
			want: StatusFailed, wantMsg: "checksum_mismatch: bad sum",
		},
		{
			name: "install ok", res: protocol.JobResult{OK: true},
			want: StatusSucceeded,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			if c.ctxDone {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			status, msg := agentVerdict(ctx, c.res, c.err, c.canceled, time.Second, limit)
			if status != c.want {
				t.Fatalf("status = %v, want %v (msg %q)", status, c.want, msg)
			}
			if c.wantMsg != "" && msg != c.wantMsg {
				t.Fatalf("msg = %q, want %q", msg, c.wantMsg)
			}
		})
	}
}

// TestNoAgentFailsTheJobInsteadOfRunningItHere: M2-C removed the local
// executor. A deployment without an agent has jobs disabled, and the row says
// executor_unavailable instead of quietly installing in the panel's cgroup.
func TestNoAgentFailsTheJobInsteadOfRunningItHere(t *testing.T) {
	svc, cancel := newTestService(t, script(t, "sleep 0.1"))
	defer cancel()
	svc.SetAgent(nil, true)
	ctx := context.Background()

	j, created, err := svc.Submit(ctx, Spec{Kind: KindAppInstall, Target: "nginx",
		Priority: PriorityManual, AppsRoot: "/a", UnitDir: "/u", ManifestDir: "/m"})
	if err != nil || !created {
		t.Fatalf("submit: %v created=%v", err, created)
	}
	got := waitStatus(t, svc, j.ID, StatusFailed)
	if got.Message != CodeExecutorUnavailable {
		t.Fatalf("message = %q, want %q", got.Message, CodeExecutorUnavailable)
	}
	if got.Isolation == "agent" {
		t.Fatalf("a job with no agent recorded isolation=agent: %+v", got)
	}
}
