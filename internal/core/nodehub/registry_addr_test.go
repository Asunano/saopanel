package nodehub

// The agent API address arrives in a Hello, so it is only ever trusted after
// NormalizeAPIAddr has narrowed it to a loopback http origin or an https origin
// for the P8-5 mTLS path.

import "testing"

func TestNormalizeAPIAddr(t *testing.T) {
	valid := map[string]string{
		"http://127.0.0.1:7443":        "http://127.0.0.1:7443",
		"http://127.0.0.1:7443/":       "http://127.0.0.1:7443",
		"http://localhost:7443":        "http://localhost:7443",
		"http://[::1]:7443":            "http://[::1]:7443",
		"  http://127.0.0.1:8080  ":    "http://127.0.0.1:8080",
		"https://127.0.0.1:7443":       "https://127.0.0.1:7443",
		"https://10.0.0.5:7443":        "https://10.0.0.5:7443",
		"https://node.example:7443":    "https://node.example:7443",
		"  https://node.example:7443/": "https://node.example:7443",
	}
	for in, want := range valid {
		got, ok := NormalizeAPIAddr(in)
		if !ok || got != want {
			t.Fatalf("NormalizeAPIAddr(%q) = %q/%v, want %q/true", in, got, ok, want)
		}
	}
	invalid := []string{
		"", "http://0.0.0.0:7443", "http://10.0.0.5:7443",
		"http://127.0.0.1:7443/v1", "https://10.0.0.5:7443/v1",
		"ftp://10.0.0.5:7443", "https://user:pass@10.0.0.5:7443",
		"http://127.0.0.1:7443?x=1", "http://127.0.0.1:7443#f",
		"http://user:pass@127.0.0.1:7443", "127.0.0.1:7443",
	}
	for _, in := range invalid {
		if got, ok := NormalizeAPIAddr(in); ok {
			t.Fatalf("NormalizeAPIAddr(%q) accepted as %q", in, got)
		}
	}
}
