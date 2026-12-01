package agentcore

import (
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestParseUnitRows(t *testing.T) {
	out := `● nginx.service loaded active running A high performance web server
ssh.service loaded active running OpenBSD Secure Shell server
dead.service loaded inactive dead A dead service
`
	rows := parseUnitRows(out)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows["nginx.service"].Description != "A high performance web server" ||
		rows["nginx.service"].Active != "active" ||
		rows["nginx.service"].Sub != "running" {
		t.Fatalf("nginx = %+v", rows["nginx.service"])
	}
}

func TestParseUnitFileRowsAndMerge(t *testing.T) {
	files := parseUnitFileRows("nginx.service enabled\nold.service disabled\n")
	units := parseUnitRows("nginx.service loaded active running nginx\n")
	rows := mergeServiceRows(units, files)
	if len(rows) != 2 {
		t.Fatalf("merged = %+v", rows)
	}
	if rows[0].Name != "nginx.service" || rows[0].Enabled != "enabled" {
		t.Fatalf("first = %+v", rows[0])
	}
	if rows[1].Name != "old.service" || rows[1].Load != "not-loaded" ||
		rows[1].Enabled != "disabled" {
		t.Fatalf("second = %+v", rows[1])
	}
}

func TestParseProcStatHandlesSpacesInComm(t *testing.T) {
	line := `123 (a worker (pool)) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22`
	st, ok := parseProcStat(line)
	if !ok {
		t.Fatal("stat not parsed")
	}
	if st.pid != 123 || st.ppid != 1 || st.comm != "a worker (pool)" ||
		st.utime != 11 || st.stime != 12 || st.rssPage != 21 {
		t.Fatalf("stat = %+v", st)
	}
}

func TestParseUidAndPasswd(t *testing.T) {
	status := "Name:\tnginx\nUid:\t0\t33\t33\t33\nGid:\t0\t0\n"
	if uid := parseUid(status); uid != "33" {
		t.Fatalf("uid = %q", uid)
	}
	users := parsePasswd("root:x:0:0:root:/root:/bin/bash\nwww:x:33:33:www:/var/www:/usr/sbin/nologin\n")
	if users["33"] != "www" || users["0"] != "root" {
		t.Fatalf("users = %+v", users)
	}
}

func TestCmdlineFromNUL(t *testing.T) {
	got := cmdlineFromNUL([]byte("nginx\x00-g\x00daemon off;\x00"))
	if got != "nginx -g daemon off;" {
		t.Fatalf("cmdline = %q", got)
	}
	if strings.ContainsRune(got, 0) {
		t.Fatal("NUL leaked")
	}
}

func TestServiceMatches(t *testing.T) {
	row := protocol.SystemService{
		Name: "nginx.service", Active: "active", Enabled: "enabled", Description: "web server",
	}
	cases := []struct {
		req  protocol.SystemServicesRequest
		want bool
	}{
		{req: protocol.SystemServicesRequest{State: "all"}, want: true},
		{req: protocol.SystemServicesRequest{State: "active"}, want: true},
		{req: protocol.SystemServicesRequest{State: "failed"}, want: false},
		{req: protocol.SystemServicesRequest{State: "enabled"}, want: true},
		{req: protocol.SystemServicesRequest{State: "disabled"}, want: false},
		{req: protocol.SystemServicesRequest{Query: "WEB"}, want: true},
		{req: protocol.SystemServicesRequest{Query: "php"}, want: false},
	}
	for _, tc := range cases {
		if got := serviceMatches(row, tc.req); got != tc.want {
			t.Fatalf("req %+v = %v want %v", tc.req, got, tc.want)
		}
	}
}
