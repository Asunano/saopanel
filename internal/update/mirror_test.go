package update

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMirrorModeNormalizesAndDefaults(t *testing.T) {
	svc := New(Options{
		Settings: Settings{Enabled: true, URL: "https://example.com/versions.json"},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if got := svc.Settings().MirrorMode; got != "auto" {
		t.Fatalf("default settings mirror = %q", got)
	}
	if got := svc.Status().MirrorMode; got != "auto" {
		t.Fatalf("default status mirror = %q", got)
	}
	svc.ApplySettings(Settings{Enabled: true, URL: "https://example.com/versions.json", MirrorMode: " DIRECT "})
	if got := svc.Settings().MirrorMode; got != "direct" {
		t.Fatalf("normalized settings mirror = %q", got)
	}
	if got := svc.Status().MirrorMode; got != "direct" {
		t.Fatalf("status mirror = %q", got)
	}
	svc.ApplySettings(Settings{Enabled: true, URL: "https://example.com/versions.json", MirrorMode: "bogus"})
	if got := svc.Settings().MirrorMode; got != "auto" {
		t.Fatalf("invalid mirror fallback = %q", got)
	}
}

func TestFetchFallsBackToMirrorForGitHub(t *testing.T) {
	var urls []string
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		urls = append(urls, req.URL.String())
		if req.Header.Get("Accept") != "application/json" ||
			!strings.HasPrefix(req.Header.Get("User-Agent"), "saopanel-update/") {
			return nil, errors.New("missing update headers")
		}
		if req.URL.Host == "github.com" {
			return nil, errors.New("direct blocked")
		}
		if req.URL.Host == "mirror-axis.drxian.qzz.io" {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}
		return nil, errors.New("unexpected host " + req.URL.Host)
	})}
	svc := New(Options{
		Client:         client,
		CurrentVersion: "0.1.0",
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	raw := "https://github.com/Asunano/saopanel/releases/latest/download/versions.json?arch=amd64"
	body, err := svc.fetch(context.Background(), Settings{MirrorMode: "auto"}, raw)
	if err != nil || string(body) != "ok" {
		t.Fatalf("fetch = %q, %v", body, err)
	}
	if len(urls) != 2 {
		t.Fatalf("attempted urls = %v", urls)
	}
	want := "https://mirror-axis.drxian.qzz.io/" + raw
	if urls[0] != raw || urls[1] != want {
		t.Fatalf("attempted urls = %v, want second %q", urls, want)
	}
}

func TestFetchDoesNotMirrorNonGitHubURL(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "feed.example.test" {
			return nil, errors.New("unexpected host " + req.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     make(http.Header),
			Request:    req,
		}, nil
	})}
	svc := New(Options{Client: client, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	body, err := svc.fetch(context.Background(), Settings{MirrorMode: "mirror"}, "https://feed.example.test/versions.json")
	if err != nil || string(body) != "ok" || calls != 1 {
		t.Fatalf("body=%q calls=%d err=%v", body, calls, err)
	}
}
