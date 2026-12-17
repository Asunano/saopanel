package mirror

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeMode(t *testing.T) {
	for raw, want := range map[string]string{"": "auto", " AUTHO ": "", "auto": "auto", "DIRECT": "direct", " Mirror ": "mirror"} {
		got, err := NormalizeMode(raw)
		if raw == " AUTHO " {
			if err == nil {
				t.Fatal("invalid mode accepted")
			}
			continue
		}
		if err != nil || got != want {
			t.Fatalf("NormalizeMode(%q) = %q, %v", raw, got, err)
		}
	}
}

func TestIsGitHubURL(t *testing.T) {
	yes := []string{
		"https://github.com/Asunano/saopanel/releases/download/v1/x",
		"https://raw.githubusercontent.com/a/b/c",
		"https://objects.githubusercontent.com/x",
		"https://codeload.github.com/a/b/tar.gz/x",
	}
	for _, u := range yes {
		if !IsGitHubURL(u) {
			t.Fatalf("%s should be GitHub", u)
		}
	}
	for _, u := range []string{
		"https://mirror-axis.drxian.qzz.io/https://github.com/a/b",
		"https://example.com/a", "not a url", "",
	} {
		if IsGitHubURL(u) {
			t.Fatalf("%s should not be GitHub", u)
		}
	}
}

func TestCandidates(t *testing.T) {
	raw := "https://github.com/a/b"
	ms := []string{"https://m1/", "https://m2"}
	auto := Candidates(raw, "auto", ms)
	if len(auto) != 3 || auto[0].URL != raw || auto[0].Mirror ||
		auto[1].URL != "https://m1/https://github.com/a/b" || !auto[1].Mirror ||
		auto[2].URL != "https://m2/https://github.com/a/b" {
		t.Fatalf("auto = %+v", auto)
	}
	direct := Candidates(raw, "direct", ms)
	if len(direct) != 1 || direct[0].URL != raw || direct[0].Mirror {
		t.Fatalf("direct = %+v", direct)
	}
	mirrorOnly := Candidates(raw, "mirror", ms)
	if len(mirrorOnly) != 2 || !mirrorOnly[0].Mirror || !mirrorOnly[1].Mirror {
		t.Fatalf("mirror = %+v", mirrorOnly)
	}
	other := Candidates("https://example.com/file", "mirror", ms)
	if len(other) != 1 || other[0].URL != "https://example.com/file" {
		t.Fatalf("non-github = %+v", other)
	}
}

func TestFetchBytesMirrorMode(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()
	body, used, err := FetchBytes(context.Background(), srv.Client(),
		"https://github.com/a/b/file.txt", "mirror", 1024,
		Options{Mirrors: []string{srv.URL + "/"}})
	if err != nil || string(body) != "hello" {
		t.Fatalf("body=%q used=%q err=%v", body, used, err)
	}
	if gotPath != "/https://github.com/a/b/file.txt" || used != srv.URL+"/https://github.com/a/b/file.txt" {
		t.Fatalf("path=%q used=%q", gotPath, used)
	}
}

func TestFetchBytesAutoFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/direct502" {
			w.WriteHeader(502)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	// Force the direct candidate to fail quickly with a 502 through the mirror
	// hook, proving non-200 moves on to the next origin.
	direct := srv.URL + "/direct502"
	_, used, err := FetchBytes(context.Background(), srv.Client(), direct, "auto", 1024,
		Options{Mirrors: []string{srv.URL + "/ok/"}, IsGitHub: func(string) bool { return true }})
	if err != nil || !strings.Contains(used, "/ok/") {
		t.Fatalf("used=%q err=%v", used, err)
	}
}

func TestFetchFileAndLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "blob")
	n, _, err := FetchFile(context.Background(), srv.Client(), srv.URL+"/x", "auto", dst, 100, Options{MirrorTimeout: time.Second})
	if err != nil || n != 10 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	st, _ := os.Stat(dst)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v", st.Mode().Perm())
	}
	if _, _, err := FetchFile(context.Background(), srv.Client(), srv.URL+"/x", "auto", dst, 5, Options{}); err == nil {
		t.Fatal("oversized file accepted")
	}
}
