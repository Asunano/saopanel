package protocol

import "testing"

func TestNormalizeServicesRequest(t *testing.T) {
	req := SystemServicesRequest{}
	if err := NormalizeServicesRequest(&req); err != nil {
		t.Fatalf("default: %v", err)
	}
	if req.State != "all" || req.Limit != 200 {
		t.Fatalf("defaults = %+v", req)
	}
	req = SystemServicesRequest{State: "failed", Limit: 501}
	if err := NormalizeServicesRequest(&req); err == nil {
		t.Fatal("over-limit request accepted")
	}
	req = SystemServicesRequest{State: "mystery"}
	if err := NormalizeServicesRequest(&req); err == nil {
		t.Fatal("unknown state accepted")
	}
}

func TestNormalizeServiceRequestProtectsCriticalUnits(t *testing.T) {
	req := SystemServiceRequest{Unit: "sshd.service", Action: SystemServiceStop}
	if err := NormalizeServiceRequest(&req); SystemCodeOf(err) != CodeUnitProtected {
		t.Fatalf("sshd stop err = %v", err)
	}
	req = SystemServiceRequest{Unit: "ssh.service", Action: SystemServiceRestart}
	if err := NormalizeServiceRequest(&req); err != nil {
		t.Fatalf("sshd restart should be allowed: %v", err)
	}
	req = SystemServiceRequest{Unit: "saopanel.service", Action: SystemServiceRestart}
	if err := NormalizeServiceRequest(&req); SystemCodeOf(err) != CodeUnitConfirm {
		t.Fatalf("panel confirm err = %v", err)
	}
	req.Confirm = "saopanel.service"
	if err := NormalizeServiceRequest(&req); err != nil {
		t.Fatalf("panel confirm: %v", err)
	}
}

func TestNormalizeServiceRequestRejectsShellShapes(t *testing.T) {
	for _, unit := range []string{
		"nginx.service; rm -rf /",
		"../nginx.service",
		"-H.service",
		"nginx",
		"nginx.service ",
	} {
		req := SystemServiceRequest{Unit: unit, Action: SystemServiceStart}
		if err := NormalizeServiceRequest(&req); err == nil {
			t.Fatalf("unit %q accepted", unit)
		}
	}
}

func TestNormalizeProcessesRequest(t *testing.T) {
	req := SystemProcessesRequest{}
	if err := NormalizeProcessesRequest(&req); err != nil {
		t.Fatalf("default: %v", err)
	}
	if req.Sort != "rss" || req.Limit != 200 {
		t.Fatalf("defaults = %+v", req)
	}
	req = SystemProcessesRequest{Sort: "memory"}
	if err := NormalizeProcessesRequest(&req); err == nil {
		t.Fatal("unknown sort accepted")
	}
}

func TestNormalizeKillRequest(t *testing.T) {
	for _, pid := range []int{0, 1, -1} {
		req := SystemProcessKillRequest{PID: pid, Confirm: "1"}
		if err := NormalizeKillRequest(&req); SystemCodeOf(err) != CodeProcessProtected {
			t.Fatalf("pid %d err = %v", pid, err)
		}
	}
	req := SystemProcessKillRequest{PID: 42, Confirm: "41"}
	if err := NormalizeKillRequest(&req); SystemCodeOf(err) != CodeProcessConfirm {
		t.Fatalf("confirm err = %v", err)
	}
	req.Confirm = "42"
	if err := NormalizeKillRequest(&req); err != nil {
		t.Fatalf("valid kill: %v", err)
	}
}
