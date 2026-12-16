package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/metrics"
	"saopanel/pkg/tool"
)

func channelUpdateBody(name, url string) string {
	raw, _ := json.Marshal(map[string]any{
		"name": name, "kind": "webhook", "url": url,
	})
	return string(raw)
}

func TestHTTPUpdateChannelPreservesOriginalURL(t *testing.T) {
	m, _, _ := monitorFixture(t)
	ch := createStoredChannel(t, m, "ops", secretChannelURL)
	masked := channelView(ch).URL
	if masked == secretChannelURL {
		t.Fatalf("test channel URL was not masked: %s", masked)
	}
	for _, tc := range []struct {
		name string
		url  string
	}{
		{name: "empty-url", url: ""},
		{name: "masked-url", url: masked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertHTTPUpdateKeepsStoredURL(t, m, ch, masked, tc.url)
		})
	}
	assertHTTPUpdateChangesURL(t, m, ch)
}

func assertHTTPUpdateKeepsStoredURL(t *testing.T, m *Module, ch metrics.Channel,
	masked, url string) {
	t.Helper()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodPut,
		"/alerts/channels/"+ch.ID, channelUpdateBody("ops", url), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	checkMasked(t, rec.Body.String(), "supersecret", "tok123")
	var view metrics.Channel
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.URL != masked {
		t.Fatalf("response url = %q want masked %q", view.URL, masked)
	}
	stored, err := m.store.GetChannel(context.Background(), ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.URL != secretChannelURL {
		t.Fatalf("stored url = %q want original %q", stored.URL, secretChannelURL)
	}
}

func assertHTTPUpdateChangesURL(t *testing.T, m *Module, ch metrics.Channel) {
	t.Helper()
	newURL := "https://hooks.example.com/new?key=abc"
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodPut,
		"/alerts/channels/"+ch.ID, channelUpdateBody("ops2", newURL), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("new url status=%d body=%s", rec.Code, rec.Body.String())
	}
	checkMasked(t, rec.Body.String(), "abc", "supersecret", "tok123")
	stored, err := m.store.GetChannel(context.Background(), ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.URL != newURL || stored.Name != "ops2" {
		t.Fatalf("stored = %+v want url=%q name=ops2", stored, newURL)
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodGet, "/alerts/channels", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	checkMasked(t, rec.Body.String(), "abc", "supersecret", "tok123")
	assertHTTPCreateNeedsURL(t, m)
}

func assertHTTPCreateNeedsURL(t *testing.T, m *Module) {
	t.Helper()
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodPost, "/alerts/channels",
		`{"name":"missing","kind":"webhook"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create missing url status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, monitorRequest(http.MethodPost, "/alerts/channels",
		channelUpdateBody("missing", ""), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create empty url status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestToolChannelUpdatePreservesOriginalURL(t *testing.T) {
	m, _, _ := monitorFixture(t)
	ch := createStoredChannel(t, m, "ops", secretChannelURL)
	masked := channelView(ch).URL
	update := findMonitorTool(t, m, "monitor.channel_update")
	assertToolCreateURLRules(t, findMonitorTool(t, m, "monitor.channel_create"))
	assertToolUpdateValidatesEmptyAndMasked(t, update, ch, masked)
	assertToolUpdateKeepsURL(t, m, update, ch, masked)
	assertToolUpdateChangesAndLists(t, m, update, ch)
}

func assertToolCreateURLRules(t *testing.T, create tool.Tool) {
	t.Helper()
	if err := create.Validate(json.RawMessage(`{"name":"ops","kind":"webhook"}`)); err == nil {
		t.Fatal("create accepted missing url")
	}
	if err := create.Validate(json.RawMessage(
		`{"name":"ops","kind":"webhook","url":""}`)); err == nil {
		t.Fatal("create accepted empty url")
	}
}

func assertToolUpdateValidatesEmptyAndMasked(t *testing.T, update tool.Tool,
	ch metrics.Channel, masked string) {
	t.Helper()
	for _, raw := range []string{
		`{"id":"` + ch.ID + `","name":"ops","kind":"webhook"}`,
		`{"id":"` + ch.ID + `","name":"ops","kind":"webhook","url":""}`,
		channelUpdateBody("ops", masked),
	} {
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		payload["id"] = ch.ID
		rawBytes, _ := json.Marshal(payload)
		if err := update.Validate(rawBytes); err != nil {
			t.Fatalf("update Validate rejected %s: %v", raw, err)
		}
	}
}

func assertToolUpdateKeepsURL(t *testing.T, m *Module, update tool.Tool,
	ch metrics.Channel, masked string) {
	t.Helper()
	for _, tc := range []struct {
		name string
		url  string
	}{
		{name: "omitted-url"},
		{name: "empty-url", url: ""},
		{name: "masked-url", url: masked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"id": ch.ID, "name": "ops", "kind": "webhook"}
			if tc.name != "omitted-url" {
				payload["url"] = tc.url
			}
			raw, _ := json.Marshal(payload)
			out, err := update.Call(adminToolCtx("alice"), raw)
			if err != nil {
				t.Fatal(err)
			}
			outRaw, _ := json.Marshal(out)
			checkMasked(t, string(outRaw), "supersecret", "tok123")
			view := out.(metrics.Channel)
			if view.URL != masked {
				t.Fatalf("response url = %q want masked %q", view.URL, masked)
			}
			stored, err := m.store.GetChannel(context.Background(), ch.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.URL != secretChannelURL {
				t.Fatalf("stored url = %q want original %q", stored.URL, secretChannelURL)
			}
		})
	}
}

func assertToolUpdateChangesAndLists(t *testing.T, m *Module, update tool.Tool,
	ch metrics.Channel) {
	t.Helper()
	newURL := "https://hooks.example.com/new?key=abc"
	raw, _ := json.Marshal(map[string]any{
		"id": ch.ID, "name": "ops2", "kind": "webhook", "url": newURL, "enabled": false,
	})
	out, err := update.Call(adminToolCtx("alice"), raw)
	if err != nil {
		t.Fatal(err)
	}
	outRaw, _ := json.Marshal(out)
	checkMasked(t, string(outRaw), "abc", "supersecret", "tok123")
	stored, err := m.store.GetChannel(context.Background(), ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.URL != newURL || stored.Name != "ops2" || stored.Enabled {
		t.Fatalf("stored = %+v want url=%q name=ops2 enabled=false", stored, newURL)
	}
	channelsOut, err := findMonitorTool(t, m, "monitor.channels").
		Call(adminToolCtx("alice"), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	listRaw, _ := json.Marshal(channelsOut)
	checkMasked(t, string(listRaw), "abc", "supersecret", "tok123")
}
