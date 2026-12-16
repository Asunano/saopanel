package dockerctl

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// Removing a container with remove_volumes maps onto the Engine's DELETE ?v=1.
// The typed confirmation still has to name the resolved container.
func TestRemoveContainerSendsVolumeFlag(t *testing.T) {
	var deleteQuery string
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/containers/web/json":
			_, _ = io.WriteString(w, `{"Id":"web","Name":"/web"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/containers/web":
			deleteQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	out, err := client.RemoveContainer(context.Background(), "web", "web", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Removed || !out.RemovedVolumes {
		t.Fatalf("result = %+v", out)
	}
	if deleteQuery != "force=1&v=1" {
		t.Fatalf("query = %q, want force=1&v=1", deleteQuery)
	}
}

func TestRemoveContainerWithoutVolumesOmitsFlag(t *testing.T) {
	var deleteQuery string
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/containers/web/json":
			_, _ = io.WriteString(w, `{"Id":"web","Name":"/web"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/containers/web":
			deleteQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	})
	if _, err := client.RemoveContainer(context.Background(), "web", "web", false, false); err != nil {
		t.Fatal(err)
	}
	if deleteQuery != "" {
		t.Fatalf("query = %q, want empty", deleteQuery)
	}
}
