package dockerctl

// The raw backup inspect must preserve the real environment (a bundle needs it
// to rebuild the container), unlike InspectContainer which masks credentials.

import (
	"context"
	"io"
	"net/http"
	"testing"
)

const rawBackupInspectJSON = `{
			"Id":"sha256:fullid","Name":"/webapp","Image":"sha256:imgid",
			"Platform":"linux/amd64","Created":"2026-12-12T10:00:00Z",
			"State":{"Status":"running","Running":true},
			"Config":{
				"Image":"busybox:1.36","Cmd":["sleep","infinity"],
				"Entrypoint":["/entry.sh"],
				"Env":["SECRET_TOKEN=raw-secret","EMPTY=","NOEQUALS"],
				"User":"1000:1000","WorkingDir":"/app","Hostname":"explicit-host",
				"ExposedPorts":{"8080/tcp":{},"9090/udp":{}},
				"Labels":{"app":"shop"},
				"StopSignal":"SIGTERM","StopTimeout":15,"OpenStdin":true,"Tty":true,
				"Healthcheck":{"Test":["CMD-SHELL","wget -qO- localhost"],
					"Interval":30000000000,"Timeout":5000000000,"StartPeriod":1000000000,
					"Retries":3}
			},
			"HostConfig":{
				"PortBindings":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"18080"}],
					"9090/udp":[{"HostIp":"","HostPort":""}]},
				"RestartPolicy":{"Name":"on-failure","MaximumRetryCount":3},
				"Memory":536870912,"NanoCpus":1500000000,"CpuShares":512,"PidsLimit":100,
				"CapAdd":["NET_ADMIN"],"CapDrop":["ALL"],
				"Devices":[{"PathOnHost":"/dev/fuse","PathInContainer":"/dev/fuse",
					"CgroupPermissions":"rwm"}],
				"Privileged":true,"SecurityOpt":["no-new-privileges:true"],
				"Tmpfs":{"/run":"rw,noexec"},"ReadonlyRootfs":true,
				"NetworkMode":"appnet","VolumesFrom":["other"],
				"Links":["db:db"],"PidMode":"host","IpcMode":"host",
				"ExtraHosts":["db:10.0.0.2"],"Dns":["1.1.1.1"],
				"LogConfig":{"Type":"json-file"},"Runtime":"runc"
			},
			"NetworkSettings":{"Networks":{"appnet":{"NetworkID":"net1",
				"IPAddress":"172.20.0.5","MacAddress":"02:42:ac:14:00:05",
				"Aliases":["web"]}}},
			"Mounts":[
				{"Type":"volume","Name":"webdata","Source":"/var/lib/docker/volumes/webdata/_data",
				 "Destination":"/data","RW":true},
				{"Type":"bind","Source":"/srv/app","Destination":"/app","RW":false}
			]
		}`

func TestInspectContainerBackupKeepsRawEnvAndRebuildFields(t *testing.T) {
	client, fake := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/containers/webapp/json" {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
		_, _ = io.WriteString(w, rawBackupInspectJSON)
	})
	spec, err := client.InspectContainerBackup(context.Background(), "webapp")
	if err != nil {
		t.Fatal(err)
	}
	assertBackupConfig(t, spec)
	assertBackupHost(t, spec)
	if len(spec.Mounts) != 2 || spec.Mounts[0].Name != "webdata" ||
		spec.Mounts[1].Source != "/srv/app" || spec.Mounts[1].RW {
		t.Fatalf("mounts = %+v", spec.Mounts)
	}
	if len(spec.Networks) != 1 || spec.Networks[0].Name != "appnet" ||
		spec.Networks[0].IPAddress != "172.20.0.5" {
		t.Fatalf("networks = %+v", spec.Networks)
	}
	if len(fake.requests) == 0 {
		t.Fatal("no request recorded")
	}
}

func assertBackupConfig(t *testing.T, spec ContainerBackupSpec) {
	t.Helper()
	if spec.Name != "webapp" || spec.Image != "busybox:1.36" ||
		spec.ImageID != "sha256:imgid" || !spec.Running || spec.State != "running" {
		t.Fatalf("spec = %+v", spec)
	}
	if len(spec.Config.Env) != 3 || spec.Config.Env[0] != "SECRET_TOKEN=raw-secret" ||
		spec.Config.Env[1] != "EMPTY=" || spec.Config.Env[2] != "NOEQUALS" {
		t.Fatalf("raw env was altered: %v", spec.Config.Env)
	}
	if len(spec.Config.Cmd) != 2 || spec.Config.User != "1000:1000" ||
		spec.Config.WorkingDir != "/app" || spec.Config.Hostname != "explicit-host" {
		t.Fatalf("config = %+v", spec.Config)
	}
	if len(spec.Config.ExposedPorts) != 2 || spec.Config.ExposedPorts[0] != "8080/tcp" ||
		spec.Config.ExposedPorts[1] != "9090/udp" {
		t.Fatalf("ports = %v", spec.Config.ExposedPorts)
	}
	if spec.Config.StopSignal != "SIGTERM" || spec.Config.StopTimeout == nil ||
		*spec.Config.StopTimeout != 15 || !spec.Config.OpenStdin || !spec.Config.Tty {
		t.Fatalf("stop/stdin config = %+v", spec.Config)
	}
	health := spec.Config.Healthcheck
	if health == nil || health.Interval != 30000000000 || health.Retries != 3 {
		t.Fatalf("healthcheck = %+v", health)
	}
}

func assertBackupHost(t *testing.T, spec ContainerBackupSpec) {
	t.Helper()
	host := spec.HostConfig
	if host.Memory != 536870912 || host.NanoCPUs != 1500000000 ||
		host.CPUShares != 512 || host.PidsLimit == nil || *host.PidsLimit != 100 {
		t.Fatalf("resources = %+v", host)
	}
	if !host.Privileged || host.NetworkMode != "appnet" || !host.ReadonlyRoot ||
		len(host.CapAdd) != 1 || len(host.Devices) != 1 || host.Tmpfs["/run"] != "rw,noexec" {
		t.Fatalf("host config = %+v", host)
	}
	if host.RestartPolicy.Name != "on-failure" || host.RestartPolicy.MaximumRetryCount != 3 {
		t.Fatalf("restart = %+v", host.RestartPolicy)
	}
	if len(host.VolumesFrom) != 1 || len(host.Links) != 1 || host.PidMode != "host" {
		t.Fatalf("unsupported markers not carried: %+v", host)
	}
	if len(host.PortBindings["8080/tcp"]) != 1 ||
		host.PortBindings["8080/tcp"][0].HostPort != "18080" {
		t.Fatalf("bindings = %+v", host.PortBindings)
	}
}

func TestInspectContainerBackupRejectsBadRefBeforeDaemon(t *testing.T) {
	client, _ := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("daemon was called for an invalid ref: %s", r.URL.RequestURI())
	})
	if _, err := client.InspectContainerBackup(context.Background(), "bad/name"); err == nil {
		t.Fatal("invalid container ref accepted")
	}
}

func TestProjectContainerConfigKeepsNilCommandAndEntrypoint(t *testing.T) {
	spec := projectContainerBackup(dockerBackupInspectRaw{})
	if spec.Config.Cmd != nil || spec.Config.Entrypoint != nil {
		t.Fatalf("null command/entrypoint must stay nil: %+v", spec.Config)
	}
	raw := dockerBackupInspectRaw{}
	raw.Config.Cmd = []string{}
	raw.Config.Entrypoint = []string{}
	spec = projectContainerBackup(raw)
	if spec.Config.Cmd == nil || len(spec.Config.Cmd) != 0 ||
		spec.Config.Entrypoint == nil || len(spec.Config.Entrypoint) != 0 {
		t.Fatalf("explicit empty command/entrypoint must stay non-nil: %+v", spec.Config)
	}
}
