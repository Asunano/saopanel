package dockerctl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"saopanel/pkg/protocol"
)

func TestListVolumesFiltersAndPages(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.45/containers/json" {
			// P10 T7 attribution scan: no containers in this fixture.
			_, _ = io.WriteString(w, `[]`)
			return
		}
		if r.URL.Path != "/v1.45/volumes" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"Volumes":[
			{"Name":"zeta","Driver":"local","Mountpoint":"/var/lib/docker/volumes/zeta/_data","Scope":"local"},
			{"Name":"alpha","Driver":"local","Mountpoint":"/var/lib/docker/volumes/alpha/_data"},
			{"Name":"beta","Driver":"local"}]}`)
	})
	list, err := client.ListVolumesPage(context.Background(), "", 2, 0)
	if err != nil || list.Total != 3 || list.Count != 3 || !list.HasMore {
		t.Fatalf("page = %+v err=%v", list, err)
	}
	if list.Volumes[0].Name != "alpha" || list.Volumes[1].Name != "beta" {
		t.Fatalf("order = %+v", list.Volumes)
	}
	filtered, err := client.ListVolumesPage(context.Background(), "ZET", 0, 0)
	if err != nil || filtered.Total != 1 || filtered.Volumes[0].Name != "zeta" {
		t.Fatalf("filter = %+v err=%v", filtered, err)
	}
}

func TestCreateAndRemoveVolume(t *testing.T) {
	var created map[string]string
	removed := ""
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.45/volumes/create":
			_ = json.NewDecoder(r.Body).Decode(&created)
			_, _ = io.WriteString(w, `{"Name":"app-data","Driver":"local","Mountpoint":"/v/app-data"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/volumes/app-data":
			removed = r.URL.Query().Get("force")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	volume, err := client.CreateVolume(context.Background(), "app-data")
	if err != nil || volume.Name != "app-data" || created["Driver"] != "local" {
		t.Fatalf("create = %+v err=%v body=%v", volume, err, created)
	}
	if _, err := client.RemoveVolume(context.Background(), "app-data", "wrong", false); CodeOf(err) != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("wrong confirm = %v", err)
	}
	if removed != "" {
		t.Fatal("daemon must not be called before the confirmation matches")
	}
	out, err := client.RemoveVolume(context.Background(), "app-data", "app-data", true)
	if err != nil || !out.Removed || removed != "1" {
		t.Fatalf("remove = %+v err=%v force=%q", out, err, removed)
	}
}

func TestCreateNetworkRejectsOtherDrivers(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"Id":"net-1","Warning":""}`)
	})
	if _, err := client.CreateNetwork(context.Background(), "front", "overlay"); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("overlay = %v", err)
	}
	out, err := client.CreateNetwork(context.Background(), "front", "bridge")
	if err != nil || out.ID != "net-1" || out.Name != "front" {
		t.Fatalf("create = %+v err=%v", out, err)
	}
}

func TestRemoveNetworkResolvesNameFirst(t *testing.T) {
	deleted := ""
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.45/networks":
			_, _ = io.WriteString(w, `[{"Id":"net-9","Name":"front","Driver":"bridge"}]`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.45/networks/net-9":
			deleted = "net-9"
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	if _, err := client.RemoveNetwork(context.Background(), "front", "back"); CodeOf(err) != protocol.CodeDockerConfirmInvalid {
		t.Fatalf("wrong confirm = %v", err)
	}
	if deleted != "" {
		t.Fatal("daemon must not be called before the confirmation matches")
	}
	out, err := client.RemoveNetwork(context.Background(), "front", "front")
	if err != nil || out.ID != "net-9" || deleted != "net-9" {
		t.Fatalf("remove = %+v err=%v deleted=%q", out, err, deleted)
	}
	if _, err := client.RemoveNetwork(context.Background(), "missing", "missing"); CodeOf(err) != protocol.CodeDockerContainerNotFound {
		t.Fatalf("missing = %v", err)
	}
}

// TestPageVolumesCountIsTheTotal keeps Count the filtered total, like every
// other list shape: a client that reads count must not get the page length.
func TestPageVolumesCountIsTheTotal(t *testing.T) {
	rows := make([]protocol.DockerVolume, 0, 10)
	for i := 0; i < 10; i++ {
		rows = append(rows, protocol.DockerVolume{Name: fmt.Sprintf("v%d", i)})
	}
	out := pageVolumes(rows, 4, 0)
	if out.Count != 10 || out.Total != 10 || len(out.Volumes) != 4 || !out.HasMore {
		t.Fatalf("page = %+v", out)
	}
}
