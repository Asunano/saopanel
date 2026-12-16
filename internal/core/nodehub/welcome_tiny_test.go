package nodehub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWelcomeCarriesTinyProfile(t *testing.T) {
	stdHub, stdSrv := testHub(t, newClock(time.Now()))
	_ = stdHub
	conn, welcome := dialNode(t, stdSrv, "node-std", "web-std")
	conn.Close()
	if welcome.Tiny {
		t.Fatalf("standard welcome tiny = true, want false")
	}

	tinyHub := New(Options{
		Logger: testLogger(), Token: "secret",
		Heartbeat: 200 * time.Millisecond, OfflineAfter: 30 * time.Second,
		SampleEvery: 60 * time.Second, Tiny: true, Now: newClock(time.Now()).Now,
	})
	tinySrv := httptest.NewServer(http.HandlerFunc(tinyHub.HandleWS))
	defer tinySrv.Close()
	conn, welcome = dialNode(t, tinySrv, "node-tiny", "web-tiny")
	defer conn.Close()
	if !welcome.Tiny {
		t.Fatal("tiny welcome tiny = false, want true")
	}
	if welcome.SampleSec != 60 {
		t.Fatalf("tiny welcome sample_sec = %d, want 60", welcome.SampleSec)
	}
}
