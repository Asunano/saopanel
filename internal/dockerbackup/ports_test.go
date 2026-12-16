package dockerbackup

// Port parsing and the conflict probe. Only published host ports can conflict;
// a bare container port is not ours to bind.

import (
	"errors"
	"net"
	"testing"
)

func TestComposeHostPorts(t *testing.T) {
	body := []byte(`services:
  web:
    ports:
      - "8080:80"
      - "127.0.0.1:8443:443/tcp"
      - "5353:53/udp"
      - "9000-9001:9000-9001"
      - "3000"
      - 4000:4000
      - target: 5000
        published: 5001
        protocol: udp
  other:
    ports:
      - "8080:81"
`)
	ports, err := composeHostPorts(body)
	if err != nil {
		t.Fatalf("composeHostPorts: %v", err)
	}
	got := map[string]bool{}
	for _, port := range ports {
		got[formatHostPort(port)] = true
	}
	for _, want := range []string{
		"0.0.0.0:8080/tcp", "127.0.0.1:8443/tcp", "0.0.0.0:5353/udp",
		"0.0.0.0:9000/tcp", "0.0.0.0:9001/tcp", "0.0.0.0:4000/tcp",
		"0.0.0.0:5001/udp",
	} {
		if !got[want] {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if len(ports) != 7 {
		t.Fatalf("ports = %v", got)
	}
}

func TestComposeHostPortsRejectsGarbage(t *testing.T) {
	ports, err := composeHostPorts([]byte(`services:
  web:
    ports: ["not-a-port", "99999:80", "8080:80/sctp"]
`))
	if err != nil {
		t.Fatalf("composeHostPorts: %v", err)
	}
	if len(ports) != 0 {
		t.Fatalf("ports = %v", ports)
	}
}

func TestPortConflictsUseProbe(t *testing.T) {
	probe := func(ip string, port int, proto string) error {
		if port == 8080 {
			return errors.New("in use")
		}
		return nil
	}
	restorer := &Restorer{PortProbe: probe}
	conflicts := restorer.portConflicts([]hostPort{
		{Number: 8080, Proto: "tcp"}, {Number: 8081, Proto: "tcp"},
	})
	if len(conflicts) != 1 || conflicts[0].Kind != "port" ||
		conflicts[0].Name != "0.0.0.0:8080/tcp" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	if got := (&Restorer{}).portConflicts([]hostPort{{Number: 1}}); got != nil {
		t.Fatalf("a restorer without a probe must not guess: %+v", got)
	}
}

func TestPlatformMatches(t *testing.T) {
	cases := map[string]bool{
		"linux/amd64": true, "linux/amd64/v3": true, "linux/arm64/v8": false,
		"windows/amd64": false, "": true,
	}
	for platform, want := range cases {
		if got := platformMatches(platform, "amd64"); got != want {
			t.Fatalf("%q = %v, want %v", platform, got, want)
		}
	}
}

func TestProbeHostPortIPv6(t *testing.T) {
	free, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"::1", "[::1]"} {
		if err := ProbeHostPort(ip, port, "tcp"); err != nil {
			t.Fatalf("a free IPv6 port was reported busy for %q: %v", ip, err)
		}
	}
	if err := ProbeHostPort("::1", port, "udp"); err != nil {
		t.Fatalf("a free IPv6 udp port was reported busy: %v", err)
	}
	busy, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if err := ProbeHostPort("::1", busy.Addr().(*net.TCPAddr).Port, "tcp"); err == nil {
		t.Fatal("an occupied IPv6 port was reported free")
	}
	if err := ProbeHostPort("127.0.0.1", port, "tcp"); err != nil {
		t.Fatalf("a free IPv4 port was reported busy: %v", err)
	}
}

func TestIPv6Host(t *testing.T) {
	for raw, want := range map[string]string{"::1": "::1", "[::1]": "::1", "::": "::"} {
		host, ok := ipv6Host(raw)
		if !ok || host != want {
			t.Fatalf("ipv6Host(%q) = %q,%v", raw, host, ok)
		}
	}
	for _, raw := range []string{"127.0.0.1", "0.0.0.0", "localhost", ""} {
		if _, ok := ipv6Host(raw); ok {
			t.Fatalf("ipv6Host(%q) reported an IPv6 address", raw)
		}
	}
}
