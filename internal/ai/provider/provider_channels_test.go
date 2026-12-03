package provider

import (
	"context"
	"errors"
	"testing"
)

// TestChannelHoldsOneKeyForManyModels: the point of the channel split. Two
// models on one endpoint share the credential, and adding the second does not
// ask for it again.
func TestChannelHoldsOneKeyForManyModels(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	channel, err := h.svc.SaveChannel(ctx, ChannelSave{
		Name: "gateway", Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Key: "sk-shared-1234",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	if channel.Masked != "sk-****1234" || channel.KeyLast4 != "1234" {
		t.Fatalf("channel mask = %+v", channel)
	}
	if _, err := h.svc.AddModels(ctx, channel.ID, []ModelSave{
		{Model: "gpt-4o"}, {Model: "gpt-4o-mini"}, {Model: "gpt-4o"},
	}); err != nil {
		t.Fatalf("AddModels: %v", err)
	}
	list, err := h.svc.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if len(list) != 1 || len(list[0].Models) != 2 {
		t.Fatalf("channels = %+v, want one with two models", list)
	}
	for _, model := range list[0].Models {
		key, err := h.svc.Secret(ctx, model.ID)
		if err != nil {
			t.Fatalf("Secret(%s): %v", model.ID, err)
		}
		if key != "sk-shared-1234" {
			t.Fatalf("model %s key = %q", model.Model, key)
		}
	}
}

// TestChannelKeepsKeyWhenTheFormLeavesItEmpty: editing the endpoint or name must
// not require the key again, and must not clear it.
func TestChannelKeepsKeyWhenTheFormLeavesItEmpty(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	channel, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Key: "sk-keep-5678",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	updated, err := h.svc.SaveChannel(ctx, ChannelSave{
		ID: channel.ID, Name: "renamed", Kind: KindOpenAI, BaseURL: "https://api.example.com/v1",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "renamed" || updated.KeyLast4 != "5678" {
		t.Fatalf("updated = %+v", updated)
	}
}

// TestChannelConflict: two channels with the same kind+base_url are one channel;
// the editor reports the conflict instead of silently overwriting.
func TestChannelConflict(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	first, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1",
	})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1",
	})
	if err != nil || second.ID != first.ID {
		t.Fatalf("second save should touch the first channel: %+v, %v", second, err)
	}
	other, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.other.com/v1",
	})
	if err != nil {
		t.Fatalf("other: %v", err)
	}
	if _, err := h.svc.SaveChannel(ctx, ChannelSave{
		ID: other.ID, Kind: KindOpenAI, BaseURL: "https://api.example.com/v1",
	}); !errors.Is(err, ErrChannelConflict) {
		t.Fatalf("moving onto an existing endpoint: err = %v", err)
	}
}

// TestEnablingOneModelDisablesTheRest is the chat path's invariant: exactly one
// model is enabled, so "pick the enabled model" stays unambiguous.
func TestEnablingOneModelDisablesTheRest(t *testing.T) {
	h := newHarness(t)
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
	if models[0].Enabled || models[1].Enabled {
		t.Fatalf("a new channel must not enable anything: %+v", models)
	}
	if _, err := h.svc.EnableModel(ctx, models[0].ID, true); err != nil {
		t.Fatalf("enable a: %v", err)
	}
	if _, err := h.svc.EnableModel(ctx, models[1].ID, true); err != nil {
		t.Fatalf("enable b: %v", err)
	}
	after, err := h.svc.Models(ctx, channel.ID)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if after[0].Enabled || !after[1].Enabled {
		t.Fatalf("after enabling b = %+v", after)
	}
	list, err := h.svc.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	for _, p := range list {
		if p.Enabled && p.Model != "b" {
			t.Fatalf("two enabled: %+v", list)
		}
	}
}

// TestLegacySaveSharesTheChannelKey: the old "one row per model" write still
// works, but the key now lands on the channel and is shared.
func TestLegacySaveSharesTheChannelKey(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	first, err := h.svc.Save(ctx, Save{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o", Key: "sk-legacy-1111",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	second, err := h.svc.Save(ctx, Save{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o-mini", Key: "sk-legacy-2222",
	})
	if err != nil {
		t.Fatalf("Save second: %v", err)
	}
	if first.ChannelID != second.ChannelID {
		t.Fatalf("models did not share a channel: %s vs %s", first.ChannelID, second.ChannelID)
	}
	key, err := h.svc.Secret(ctx, second.ID)
	if err != nil {
		t.Fatalf("Secret: %v", err)
	}
	if key != "sk-legacy-2222" {
		t.Fatalf("the last rekey did not reach the shared channel: %q", key)
	}
}

// TestDeletingAChannelRemovesItsModels keeps rows from pointing at a channel
// that no longer exists.
func TestDeletingAChannelRemovesItsModels(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	channel, err := h.svc.SaveChannel(ctx, ChannelSave{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Key: "sk-1234",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	if _, err := h.svc.AddModels(ctx, channel.ID, []ModelSave{{Model: "a"}}); err != nil {
		t.Fatalf("AddModels: %v", err)
	}
	if err := h.svc.DeleteChannel(ctx, channel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	models, err := h.svc.Models(ctx, "")
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 0 {
		t.Fatalf("models left behind: %+v", models)
	}
}
