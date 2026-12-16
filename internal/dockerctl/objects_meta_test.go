package dockerctl

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// TestNetworkMetadataProjection pins the diagnostic columns T6 adds: IPAM,
// labels and the daemon's created timestamp. A network with no IPAM (host/none)
// must keep the row; a bad Created field must not drop it either.
func TestNetworkMetadataProjection(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/networks" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `[
			{"Id":"n1","Name":"bridge","Driver":"bridge","Scope":"local",
			 "IPAM":{"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"},
			                    {"Subnet":"fd00::/64"}]},
			 "Labels":{"com.example.team":"edge"},
			 "Created":"2026-12-01T10:00:00.123456789Z"},
			{"Id":"n2","Name":"host","Driver":"host","Scope":"local","Created":"not-a-time"}
		]`)
	})
	list, err := client.ListNetworks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Networks) != 2 {
		t.Fatalf("networks = %+v", list.Networks)
	}
	bridge := list.Networks[0]
	if bridge.Name != "bridge" || len(bridge.IPAM) != 2 ||
		bridge.IPAM[0].Subnet != "172.17.0.0/16" ||
		bridge.IPAM[0].Gateway != "172.17.0.1" ||
		bridge.Labels["com.example.team"] != "edge" || bridge.Created.IsZero() {
		t.Fatalf("bridge = %+v", bridge)
	}
	host := list.Networks[1]
	if host.Name != "host" || len(host.IPAM) != 0 || !host.Created.IsZero() {
		t.Fatalf("host = %+v", host)
	}
}

func TestVolumeUsedByAndAnonymous(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/volumes":
			_, _ = io.WriteString(w, `{"Volumes":[
				{"Name":"shop-data","Driver":"local","CreatedAt":"2026-12-01T00:00:00Z"},
				{"Name":"`+anonVolumeName+`","Driver":"local","Labels":{"com.docker.volume.anonymous":""}},
				{"Name":"idle","Driver":"local"}
			]}`)
		case "/v1.45/containers/json":
			if r.URL.Query().Get("all") != "1" {
				t.Errorf("volume scan must be all=1: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[
				{"Id":"c1","Names":["/web"],"ImageID":"sha256:img",
				 "Mounts":[{"Type":"volume","Name":"shop-data"}]},
				{"Id":"c2","Names":["/db"],"ImageID":"sha256:img",
				 "Mounts":[{"Type":"volume","Name":"shop-data"},
				           {"Type":"bind","Name":"","Source":"/srv"}]}
			]`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	list, err := client.ListVolumesPage(context.Background(), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	type volumeView struct {
		UsedBy    []string
		Anonymous bool
	}
	byName := map[string]volumeView{}
	for _, v := range list.Volumes {
		byName[v.Name] = volumeView{UsedBy: v.UsedBy, Anonymous: v.Anonymous}
	}
	if got := byName["shop-data"].UsedBy; len(got) != 2 || got[0] != "db" || got[1] != "web" {
		t.Fatalf("shop-data used_by = %v", got)
	}
	if !byName[anonVolumeName].Anonymous {
		t.Fatal("anonymous volume not marked")
	}
	if len(byName["idle"].UsedBy) != 0 || byName["idle"].Anonymous {
		t.Fatalf("idle = %+v", byName["idle"])
	}
}

const anonVolumeName = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestImageUsedByNames(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/images/json":
			_, _ = io.WriteString(w, `[
				{"Id":"sha256:img","RepoTags":["app:1"],"Size":10,"Containers":2},
				{"Id":"sha256:none","RepoTags":["<none>:<none>"],"Size":5}
			]`)
		case "/v1.45/containers/json":
			_, _ = io.WriteString(w, `[
				{"Id":"c2","Names":["/web"],"ImageID":"sha256:img"},
				{"Id":"c1","Names":["/api"],"ImageID":"sha256:img"}
			]`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	list, err := client.ListImagesPage(context.Background(), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string][]string{}
	for _, img := range list.Images {
		byID[img.ID] = img.UsedBy
	}
	if got := byID["sha256:img"]; len(got) != 2 || got[0] != "api" || got[1] != "web" {
		t.Fatalf("used_by = %v", got)
	}
	if len(byID["sha256:none"]) != 0 {
		t.Fatalf("dangling used_by = %v", byID["sha256:none"])
	}
}
