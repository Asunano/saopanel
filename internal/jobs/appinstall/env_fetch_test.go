package appinstall

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHostFetchDirectWritesFile(t *testing.T) {
	body := bytes.Repeat([]byte("payload-"), 128)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	host := NewHost()
	host.Client = srv.Client()
	dst := filepath.Join(t.TempDir(), "artifact.tar.gz")

	n, err := host.Fetch(context.Background(), srv.URL+"/artifact", dst, int64(len(body)))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if n != int64(len(body)) {
		t.Fatalf("n = %d, want %d", n, len(body))
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatal("downloaded bytes differ from the response")
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", st.Mode().Perm())
	}
}

func TestHostFetchRejectsStatusAndOversize(t *testing.T) {
	t.Run("status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusBadGateway)
		}))
		defer srv.Close()
		host := NewHost()
		host.Client = srv.Client()
		defer host.Client.CloseIdleConnections()
		dst := filepath.Join(t.TempDir(), "artifact")
		if _, err := host.Fetch(context.Background(), srv.URL+"/x", dst, 100); err == nil {
			t.Fatal("a 502 response was accepted")
		}
	})
	t.Run("oversize", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("0123456789"))
		}))
		defer srv.Close()
		host := NewHost()
		host.Client = srv.Client()
		defer host.Client.CloseIdleConnections()
		dst := filepath.Join(t.TempDir(), "artifact")
		if _, err := host.Fetch(context.Background(), srv.URL+"/x", dst, 5); err == nil {
			t.Fatal("oversized body was accepted")
		}
	})
}

// failTransport refuses every request with 502 without touching the network,
// counting the candidates the mirror layer tried for a GitHub URL.
type failTransport struct{ hits atomic.Int64 }

func (t *failTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.hits.Add(1)
	return &http.Response{
		StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway",
		Body:   io.NopCloser(strings.NewReader("blocked")),
		Header: make(http.Header), Request: req,
	}, nil
}

func TestHostFetchAppliesMirrorMode(t *testing.T) {
	raw := "https://github.com/acme/app/releases/download/v1/app.tar.gz"
	cases := []struct {
		mode string
		want int64
	}{
		{"direct", 1}, {"mirror", 2}, {"auto", 3}, {"", 3},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			tr := &failTransport{}
			host := NewHost()
			host.Client = &http.Client{Transport: tr}
			host.MirrorMode = tc.mode
			dst := filepath.Join(t.TempDir(), "artifact")
			if _, err := host.Fetch(context.Background(), raw, dst, 100); err == nil {
				t.Fatal("all candidates failed but Fetch succeeded")
			}
			if got := tr.hits.Load(); got != tc.want {
				t.Fatalf("candidate attempts = %d, want %d", got, tc.want)
			}
		})
	}
}
