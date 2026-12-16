package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/metrics"
)

const secretChannelURL = "https://hooks.example.com/services/T111/B222/supersecret?token=tok123"

func createStoredChannel(t *testing.T, m *Module, name, rawURL string) metrics.Channel {
	t.Helper()
	ch, err := m.store.CreateChannel(context.Background(), metrics.ChannelInput{
		Name: name, Kind: "webhook", URL: rawURL,
	}, m.deps.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func TestToolChannelsMaskedAndGate(t *testing.T) {
	m, _, _ := monitorFixture(t)
	ch := createStoredChannel(t, m, "ops", secretChannelURL)
	sink := captureAuditSink(t)
	tl := findMonitorTool(t, m, "monitor.channels")
	if err := tl.Validate(json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := tl.Validate(json.RawMessage(`{"node":"n1"}`)); err == nil {
		t.Fatal("unknown arg accepted")
	}
	out, err := tl.Call(adminToolCtx("alice"), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	checkMasked(t, string(raw), "supersecret", "tok123")
	list := out.(map[string]any)["channels"].([]metrics.Channel)
	if len(list) != 1 || list[0].ID != ch.ID {
		t.Fatalf("channels = %+v", list)
	}
	if _, err := tl.Call(viewerToolCtx(), json.RawMessage(`{}`)); metrics.CodeOf(err) != codeAdminRequired {
		t.Fatalf("viewer err = %v", err)
	}
	if len(sink.events) != 0 {
		t.Fatalf("read emitted audit: %+v", sink.events)
	}
}

func TestToolAlertsListMasksChannels(t *testing.T) {
	m, _, _ := monitorFixture(t)
	createStoredChannel(t, m, "ops", secretChannelURL)
	out, err := findMonitorTool(t, m, "monitor.alerts.list").
		Call(adminToolCtx("alice"), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	checkMasked(t, string(raw), "supersecret", "tok123")
}

func TestHTTPChannelsMasked(t *testing.T) {
	m, _, _ := monitorFixture(t)
	createStoredChannel(t, m, "ops", secretChannelURL)
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec,
		monitorRequest(http.MethodGet, "/alerts/channels", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	checkMasked(t, rec.Body.String(), "supersecret", "tok123")

	body := `{"name":"ops2","kind":"webhook","url":"` + secretChannelURL + `"}`
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec,
		monitorRequest(http.MethodPost, "/alerts/channels", body, true))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	checkMasked(t, rec.Body.String(), "supersecret", "tok123")
}

func TestToolChannelCreateUpdate(t *testing.T) {
	m, _, _ := monitorFixture(t)
	sink := captureAuditSink(t)
	create := findMonitorTool(t, m, "monitor.channel_create")
	if err := create.Validate(json.RawMessage(
		`{"name":"ops","kind":"webhook","url":"http://example.com/hook"}`)); err == nil {
		t.Fatal("non-loopback http URL accepted")
	}
	if err := create.Validate(json.RawMessage(
		`{"name":"ops","url":"https://hooks.example.com/x?token=a","extra":1}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	out, err := create.Call(adminToolCtx("alice"), json.RawMessage(
		`{"name":"ops","kind":"webhook","url":"`+secretChannelURL+`","enabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	ch := out.(metrics.Channel)
	raw, _ := json.Marshal(ch)
	checkMasked(t, string(raw), "supersecret", "tok123")
	stored, err := m.store.GetChannel(context.Background(), ch.ID)
	if err != nil || stored.URL != secretChannelURL {
		t.Fatalf("stored = %+v err=%v", stored, err)
	}

	update := findMonitorTool(t, m, "monitor.channel_update")
	upBody := `{"id":"` + ch.ID + `","name":"ops2","kind":"webhook",` +
		`"url":"https://hooks.example.com/new?key=abc","enabled":false}`
	out, err = update.Call(adminToolCtx("alice"), json.RawMessage(upBody))
	if err != nil {
		t.Fatal(err)
	}
	updated := out.(metrics.Channel)
	uraw, _ := json.Marshal(updated)
	checkMasked(t, string(uraw), "abc")
	if updated.Name != "ops2" || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}
	if len(sink.named("monitor.channel.create")) != 1 ||
		len(sink.named("monitor.channel.update")) != 1 {
		t.Fatalf("audit events = %+v", sink.events)
	}
	if _, err := update.Call(adminToolCtx("alice"), json.RawMessage(
		`{"id":"missing","name":"x","url":"https://hooks.example.com/x"}`)); metrics.CodeOf(err) != "monitor_channel_not_found" {
		t.Fatalf("update missing err = %v", err)
	}
	if _, err := create.Call(viewerToolCtx(), json.RawMessage(
		`{"name":"x","url":"https://hooks.example.com/x"}`)); metrics.CodeOf(err) != codeAdminRequired {
		t.Fatalf("viewer err = %v", err)
	}
}

func TestToolChannelDeleteConfirm(t *testing.T) {
	m, _, _ := monitorFixture(t)
	sink := captureAuditSink(t)
	ch := createStoredChannel(t, m, "ops", "https://hooks.example.com/safe")
	tl := findMonitorTool(t, m, "monitor.channel_delete")
	if err := tl.Validate(json.RawMessage(`{"id":"` + ch.ID + `"}`)); err == nil {
		t.Fatal("missing confirm accepted")
	}
	bad := `{"id":"` + ch.ID + `","confirm":"wrong"}`
	if _, err := tl.Call(adminToolCtx("alice"), json.RawMessage(bad)); metrics.CodeOf(err) != "monitor_confirm_invalid" {
		t.Fatalf("wrong confirm err = %v", err)
	}
	if _, err := m.store.GetChannel(context.Background(), ch.ID); err != nil {
		t.Fatalf("channel deleted despite bad confirm: %v", err)
	}
	good := `{"id":"` + ch.ID + `","confirm":"ops"}`
	out, err := tl.Call(adminToolCtx("alice"), json.RawMessage(good))
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["deleted"] != true {
		t.Fatalf("delete result = %+v", out)
	}
	if _, err := m.store.GetChannel(context.Background(), ch.ID); metrics.CodeOf(err) != "monitor_channel_not_found" {
		t.Fatalf("get deleted err = %v", err)
	}
	events := sink.named("monitor.channel.delete")
	if len(events) != 1 || events[0].Actor != "alice" || events[0].Extra["channel_id"] != ch.ID {
		t.Fatalf("audit = %+v", events)
	}
}

func TestToolChannelTestNotifier(t *testing.T) {
	m, _, _ := monitorFixture(t)
	fake := &fakeChannelTester{}
	m.deps.Notifier = fake
	sink := captureAuditSink(t)
	ch := createStoredChannel(t, m, "ops", secretChannelURL)
	tl := findMonitorTool(t, m, "monitor.channel_test")
	out, err := tl.Call(adminToolCtx("alice"), json.RawMessage(`{"id":"`+ch.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["ok"] != true || fake.got.ID != ch.ID || fake.got.URL != secretChannelURL {
		t.Fatalf("test result=%+v got=%+v", out, fake.got)
	}
	if len(sink.named("monitor.channel.test")) != 1 {
		t.Fatalf("audit = %+v", sink.events)
	}
	fake.err = fmt.Errorf("post %s failed", secretChannelURL)
	_, err = tl.Call(adminToolCtx("alice"), json.RawMessage(`{"id":"`+ch.ID+`"}`))
	if metrics.CodeOf(err) != "monitor_webhook_failed" {
		t.Fatalf("test failure code = %v", err)
	}
	checkMasked(t, err.Error(), "supersecret", "tok123")
	if _, err := tl.Call(viewerToolCtx(), json.RawMessage(`{"id":"`+ch.ID+`"}`)); metrics.CodeOf(err) != codeAdminRequired {
		t.Fatalf("viewer err = %v", err)
	}
}

func checkMasked(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("secret %q leaked in %s", secret, text)
		}
	}
	if !strings.Contains(text, "hooks.example.com") && !strings.Contains(text, "127.0.0.1") {
		t.Fatalf("masked view lost host: %s", text)
	}
}
