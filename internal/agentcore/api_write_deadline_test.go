package agentcore

// The write-deadline table. Every routed action whose daemon budget exceeds the
// server's 30s write timeout must raise the connection deadline, and the
// handlers that do not go through writeDockerResult must call the helper
// themselves.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// deadlineRecorder records the one deadline a handler asks for.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	set   bool
	until time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	w.set, w.until = true, t
	return nil
}

func TestExtendDockerWriteDeadlineCoversLongActions(t *testing.T) {
	// Each of these has a daemon budget above the server's write timeout, so
	// without the extension the response cannot be written.
	for _, action := range []string{
		protocol.DockerActionComposeSave, protocol.DockerActionComposeApply,
		protocol.DockerActionComposeUp, protocol.DockerActionComposeDown,
		protocol.DockerActionComposePull, protocol.DockerActionComposeRebuild,
		protocol.DockerActionComposeRestart, protocol.DockerActionComposeBackup,
		protocol.DockerActionImageSave, protocol.DockerActionPull,
		protocol.DockerActionImageRemove, protocol.DockerActionPrune,
		protocol.DockerActionCreate, protocol.DockerActionRemove,
	} {
		t.Run(action, func(t *testing.T) {
			budget := dockerctl.Timeout(action)
			if budget <= apiRequestTimeout {
				t.Fatalf("fixture: %s budget %s does not exceed the %s write timeout",
					action, budget, apiRequestTimeout)
			}
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			start := time.Now()
			extendDockerWriteDeadline(w, action)
			if !w.set {
				t.Fatalf("%s: write deadline not extended (budget %s)", action, budget)
			}
			want := budget + writeDeadlineMargin
			if got := w.until.Sub(start); got < want-time.Second || got > want+time.Second {
				t.Fatalf("%s: deadline in %s, want about %s", action, got, want)
			}
		})
	}
	// The object prunes and the short writes the table also names share one
	// budget; they must still be extended, never left at the 30s default.
	for _, action := range []string{
		protocol.DockerActionPruneContainers, protocol.DockerActionPruneVolumes,
		protocol.DockerActionPruneNetworks, protocol.DockerActionPruneBuildCache,
		protocol.DockerActionComposeRemove, protocol.DockerActionStart,
		protocol.DockerActionStop, protocol.DockerActionRestart,
		protocol.DockerActionLogs,
	} {
		t.Run("shared/"+action, func(t *testing.T) {
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			start := time.Now()
			extendDockerWriteDeadline(w, action)
			if !w.set {
				t.Fatalf("%s: write deadline not extended", action)
			}
			if got := w.until.Sub(start); got < apiRequestTimeout {
				t.Fatalf("%s: deadline in %s, want more than the %s server default",
					action, got, apiRequestTimeout)
			}
		})
	}
}

func TestExtendDockerWriteDeadlineLeavesShortActionsAlone(t *testing.T) {
	for _, action := range []string{
		protocol.DockerActionPS, protocol.DockerActionInspect,
		protocol.DockerActionStats, protocol.DockerActionImages,
		protocol.DockerActionImageTag, protocol.DockerActionVolumeCreate,
		protocol.DockerActionNetworkRemove, protocol.DockerActionStatsBatch,
	} {
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		extendDockerWriteDeadline(w, action)
		if w.set {
			t.Fatalf("%s: a short action extended the write deadline", action)
		}
	}
}

// TestCreateContainerExtendsWriteDeadline pins AG-3: the create handler does
// not go through writeDockerResult, so it raises the deadline itself and the
// 60s daemon budget is not cut at the server's 30s.
func TestCreateContainerExtendsWriteDeadline(t *testing.T) {
	mgr := &apiDockerManager{data: protocol.DockerCreateResult{
		ID: "c1", Name: "web", Image: "nginx:alpine", Started: true,
	}}
	s := newDockerHTTPTestServer(t, mgr)
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, apiPathContainers,
		bytes.NewReader([]byte(`{"image":"nginx:alpine","name":"web"}`)))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	start := time.Now()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if !rec.set {
		t.Fatal("create did not extend the write deadline")
	}
	want := dockerctl.Timeout(protocol.DockerActionCreate) + writeDeadlineMargin
	if got := rec.until.Sub(start); got < want-time.Second || got > want+time.Second {
		t.Fatalf("deadline in %s, want about %s", got, want)
	}
}
