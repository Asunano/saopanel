package dockerctl

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestEngineInfoProjectsInfoAndDF(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/info":
			_, _ = io.WriteString(w, `{"Containers":3,"ContainersRunning":2,`+
				`"ContainersPaused":0,"ContainersStopped":1,"Images":4,`+
				`"Driver":"overlay2","DockerRootDir":"/var/lib/docker"}`)
		case "/v1.45/volumes":
			_, _ = io.WriteString(w, `{"Volumes":[{"Name":"a"},{"Name":"b"}],"Warnings":null}`)
		case "/v1.45/networks":
			_, _ = io.WriteString(w, `[{"Name":"bridge"},{"Name":"host"},{"Name":"none"}]`)
		case "/v1.45/system/df":
			_, _ = io.WriteString(w, `{"LayersSize":1000,"Images":[`+
				`{"Size":600,"SharedSize":100,"Containers":1},`+
				`{"Size":400,"SharedSize":0,"Containers":0}],`+
				`"Containers":[{"SizeRw":50},{"SizeRw":25}],`+
				`"Volumes":[{"UsageData":{"Size":300,"RefCount":1}},`+
				`{"UsageData":{"Size":200,"RefCount":0}}],`+
				`"BuildCache":[{"Size":80,"InUse":true},{"Size":20,"InUse":false}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
	})
	info, err := client.EngineInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "27.0.0" || info.APIVersion != "1.45" ||
		info.StorageDriver != "overlay2" || info.RootDir != "/var/lib/docker" ||
		info.Containers != 3 || info.ContainersRunning != 2 ||
		info.Images != 4 || info.Volumes != 2 || info.Networks != 3 {
		t.Fatalf("info = %+v", info)
	}
	df := info.SystemDF
	if df == nil {
		t.Fatalf("df missing: %s", info.SystemDFError)
	}
	if df.Images != 2 || df.ImagesSize != 1000 || df.ImagesReclaimable != 400 ||
		df.Containers != 2 || df.ContainersSize != 75 ||
		df.Volumes != 2 || df.VolumesSize != 500 || df.VolumesReclaimable != 200 ||
		df.BuildCache != 2 || df.BuildCacheSize != 100 || df.BuildCacheReclaim != 20 {
		t.Fatalf("df = %+v", df)
	}
	if df.TotalSize != 1000+75+500+100 {
		t.Fatalf("total = %d", df.TotalSize)
	}
	if df.Reclaimable != 400+200+20 {
		t.Fatalf("reclaimable = %d", df.Reclaimable)
	}
}

func TestEngineInfoKeepsInfoWhenDFFails(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.45/info":
			_, _ = io.WriteString(w, `{"Containers":0,"Images":0,"Driver":"overlay2"}`)
		case "/v1.45/volumes", "/v1.45/networks":
			_, _ = io.WriteString(w, `[]`)
		case "/v1.45/system/df":
			http.Error(w, `{"message":"df unavailable"}`, http.StatusInternalServerError)
		}
	})
	info, err := client.EngineInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.SystemDF != nil || info.SystemDFError == "" {
		t.Fatalf("df failure must be reported, not fatal: %+v", info)
	}
	if info.StorageDriver != "overlay2" {
		t.Fatalf("info = %+v", info)
	}
}
