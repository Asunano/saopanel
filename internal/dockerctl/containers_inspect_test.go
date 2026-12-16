package dockerctl

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// TestInspectProjectsPublishedPorts keeps the detail answer self-contained: the
// list row carries the published ports, so the inspect projection must too.
func TestInspectProjectsPublishedPorts(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"Id":"abc","Name":"/web","Created":"2026-12-01T00:00:00Z",
			"Config":{"Image":"nginx:1.27"},"State":{"Status":"running"},
			"NetworkSettings":{
				"Networks":{"bridge":{}},
				"Ports":{
					"80/tcp":[{"HostIp":"::","HostPort":"8080"},{"HostIp":"0.0.0.0","HostPort":"8080"}],
					"53/udp":[{"HostIp":"127.0.0.1","HostPort":"5353"}],
					"9000/tcp":null
				}
			}}`)
	})
	detail, err := client.InspectContainer(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		ip          string
		privatePort int
		publicPort  int
		kind        string
	}{
		{"127.0.0.1", 53, 5353, "udp"},
		{"0.0.0.0", 80, 8080, "tcp"},
		{"::", 80, 8080, "tcp"},
		{"", 9000, 0, "tcp"},
	}
	if len(detail.Ports) != len(want) {
		t.Fatalf("ports = %+v", detail.Ports)
	}
	for i, row := range want {
		got := detail.Ports[i]
		if got.IP != row.ip || got.PrivatePort != row.privatePort ||
			got.PublicPort != row.publicPort || got.Type != row.kind {
			t.Fatalf("port %d = %+v, want %+v", i, got, row)
		}
	}
}
