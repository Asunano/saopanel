package provider

// Atomicity of the channel/model writes: a save that half-applied is worse than
// a save that failed, because the settings page then shows a state the chat path
// does not agree with.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/store/writer"
)

// TestConcurrentSavesOfOneNewChannel is the double-click / two-tabs case. The
// old SELECT-then-INSERT let both requests see "missing", both insert, and both
// fail on idx_ai_channels_endpoint — and since the writer commits a batch as one
// transaction, the collision also rolled back every unrelated write in that
// batch. Both saves must succeed and leave exactly one row.
func TestConcurrentSavesOfOneNewChannel(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for round := 0; round < 3; round++ {
		base := fmt.Sprintf("https://api-%d.example.com/v1", round)
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, 2)
		ids := make([]string, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				channel, err := h.svc.SaveChannel(ctx, ChannelSave{
					Kind: KindOpenAI, BaseURL: base,
					Key: fmt.Sprintf("sk-concurrent-%04d", i),
				})
				errs[i], ids[i] = err, channel.ID
			}(i)
		}
		close(start)
		wg.Wait()

		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d, save %d failed: %v", round, i, err)
			}
		}
		if ids[0] == "" || ids[0] != ids[1] {
			t.Fatalf("round %d: the two saves resolved to different channels: %q, %q",
				round, ids[0], ids[1])
		}
		var rows int
		if err := h.svc.db.QueryRow(`SELECT COUNT(*) FROM ai_channels
			WHERE kind=? AND base_url=?`, KindOpenAI, base).Scan(&rows); err != nil {
			t.Fatalf("round %d: count channels: %v", round, err)
		}
		if rows != 1 {
			t.Fatalf("round %d: %d channel rows for one endpoint, want 1", round, rows)
		}
	}
}

// TestDeleteChannelLeavesNoHalfState: the second DELETE fails the way a disk
// error or a tripped writer breaker would. The models must come back with the
// channel — a channel that kept its key but lost its models is a credential the
// operator can no longer see.
func TestDeleteChannelLeavesNoHalfState(t *testing.T) {
	h := newHarnessWith(t, func(e Execer) Execer {
		return breakStatement{Execer: e, needle: "DELETE FROM ai_channels"}
	})
	ctx := context.Background()
	channel, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Key: "sk-delete-1234",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	if _, err := h.svc.AddModels(ctx, channel.ID, []ModelSave{{Model: "a"}, {Model: "b"}}); err != nil {
		t.Fatalf("AddModels: %v", err)
	}
	if err := h.svc.DeleteChannel(ctx, channel.ID); err == nil {
		t.Fatal("the injected failure was not reported")
	}
	models, err := h.svc.Models(ctx, channel.ID)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("models after the failed delete = %d, want 2 (the delete must roll back)", len(models))
	}
	back, err := h.svc.channel(ctx, channel.ID)
	if err != nil {
		t.Fatalf("the channel was deleted while its models stayed: %v", err)
	}
	if back.KeyLast4 != "1234" {
		t.Fatalf("channel = %+v", back)
	}
	// The rollback must not leave the writer degraded for the next save.
	if _, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.other.com/v1",
	}); err != nil {
		t.Fatalf("save after the failed delete: %v", err)
	}
}

// TestEnablingAModelLeavesNoHalfState: "enable this one + disable the rest" is
// one transaction. When the disable half fails, the enable half must not stay
// behind, or the panel shows two enabled models and the chat path keeps the old
// one (it takes the first).
func TestEnablingAModelLeavesNoHalfState(t *testing.T) {
	h := newHarnessWith(t, func(e Execer) Execer {
		return breakStatement{Execer: e, needle: "WHERE enabled=1 AND id<>?"}
	})
	ctx := context.Background()
	channel, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Key: "sk-1234",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	if _, err := h.svc.AddModels(ctx, channel.ID, []ModelSave{{Model: "a"}, {Model: "b"}}); err != nil {
		t.Fatalf("AddModels: %v", err)
	}
	models, err := h.svc.Models(ctx, channel.ID)
	if err != nil || len(models) != 2 {
		t.Fatalf("models = %+v, %v", models, err)
	}
	// "a" is the model the operator is running now.
	if _, err := h.svc.db.Exec(`UPDATE ai_models SET enabled=1 WHERE id=?`, models[0].ID); err != nil {
		t.Fatalf("seed enabled model: %v", err)
	}
	if _, err := h.svc.EnableModel(ctx, models[1].ID, true); err == nil {
		t.Fatal("the injected failure was not reported")
	}
	after, err := h.svc.Models(ctx, channel.ID)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if !after[0].Enabled || after[1].Enabled {
		t.Fatalf("half-applied switch: %+v", after)
	}
	var enabled int
	if err := h.svc.db.QueryRow(`SELECT COUNT(*) FROM ai_models WHERE enabled=1`).Scan(&enabled); err != nil {
		t.Fatalf("count enabled: %v", err)
	}
	if enabled != 1 {
		t.Fatalf("enabled models = %d, want 1", enabled)
	}
}

// breakStatement forwards writes to the real single-writer queue, but replaces
// every statement whose SQL mentions needle with one that cannot run. The writer
// therefore executes the first half of a transaction for real and rolls it back
// when it reaches the broken statement — the failure a disk error or a tripped
// breaker produces in production, without needing either.
type breakStatement struct {
	Execer
	needle string
}

func (b breakStatement) Exec(ctx context.Context, query string, args ...any) error {
	return b.Execer.Exec(ctx, b.breakIf(query), args...)
}

func (b breakStatement) ExecGroup(ctx context.Context, stmts []writer.Stmt) error {
	out := make([]writer.Stmt, len(stmts))
	for i, stmt := range stmts {
		out[i] = writer.Stmt{Query: b.breakIf(stmt.Query), Args: stmt.Args}
	}
	return b.Execer.ExecGroup(ctx, out)
}

func (b breakStatement) breakIf(query string) string {
	if strings.Contains(query, b.needle) {
		return "UPDATE ai_models SET no_such_column=1"
	}
	return query
}
